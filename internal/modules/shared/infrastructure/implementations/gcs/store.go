package gcs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"cloud.google.com/go/storage"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/objectstorecommon"
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
)

const (
	// storageAPIPath is the JSON API path used by the GCS client.
	storageAPIPath = "/storage/v1/"
)

// Store implements definitions.ObjectStore against one bucket.
type Store struct {
	client *storage.Client
	bucket string
}

var _ definitions.ObjectStore = (*Store)(nil)

var errorSanitizer = objectstorecommon.ErrorSanitizer{
	Provider: "gcs",
	Status:   gcsHTTPStatus,
}

// NewStore builds an object store for the configured bucket. It performs no
// network I/O when explicit credentials are used.
func NewStore(ctx context.Context, cfg Config) (*Store, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	client, err := storage.NewClient(ctx, clientOptions(cfg)...)
	if err != nil {
		return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "create client",
			Subject:   cfg.Bucket,
			Err:       err,
		})
	}

	return &Store{
		client: client,
		bucket: cfg.Bucket,
	}, nil
}

// clientOptions builds the GCS client options for the configured credential
// mode. The emulator host is honored by the SDK itself so tests can run
// without credentials.
func clientOptions(cfg Config) []option.ClientOption {
	options := []option.ClientOption{
		option.WithScopes(storage.ScopeReadWrite),
		storage.WithJSONReads(),
	}
	if os.Getenv("STORAGE_EMULATOR_HOST") != "" {
		return options
	}

	switch {
	case cfg.CredentialsFile != "":
		options = append(options, option.WithCredentialsFile(cfg.CredentialsFile))
	case cfg.CredentialsJSON != "":
		options = append(options, option.WithCredentialsJSON([]byte(cfg.CredentialsJSON)))
	case cfg.CredentialsADC:
		// No credential option: the SDK resolves Application Default
		// Credentials from the environment or the metadata service.
	}

	if cfg.Endpoint != "" {
		options = append(options, option.WithEndpoint(serviceEndpoint(cfg.Endpoint)))
	}

	return options
}

// serviceEndpoint converts an origin URL into the GCS JSON API endpoint.
func serviceEndpoint(origin string) string {
	return strings.TrimRight(origin, "/") + storageAPIPath
}

// Close releases the client's connections.
func (s *Store) Close() error {
	return s.client.Close()
}

// Put streams one object into the bucket and returns the number of bytes read
// from the request body.
func (s *Store) Put(ctx context.Context, request definitions.PutRequest) (definitions.PutResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.PutResult{}, err
	}
	if strings.TrimSpace(request.Key) == "" {
		return definitions.PutResult{}, errors.New("gcs: object key is required")
	}
	if request.Body == nil {
		return definitions.PutResult{}, errors.New("gcs: object body is required")
	}

	writer := s.client.Bucket(s.bucket).Object(request.Key).NewWriter(ctx)
	writer.ContentType = request.ContentType
	if writer.ContentType == "" {
		writer.ContentType = objectstorecommon.DefaultContentType
	}
	writer.Metadata = request.Metadata

	body := objectstorecommon.NewCountingReader(ctx, request.Body)
	if _, err := io.Copy(writer, body); err != nil {
		_ = writer.CloseWithError(err)
		return definitions.PutResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "upload",
			Subject:   request.Key,
			Err:       err,
		})
	}
	if err := writer.Close(); err != nil {
		return definitions.PutResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "upload",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return definitions.PutResult{Size: body.Count()}, nil
}

// Get downloads one object. A missing key is reported as
// sharedErrors.ErrObjectNotFound.
func (s *Store) Get(ctx context.Context, request definitions.GetRequest) (definitions.GetResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.GetResult{}, err
	}
	if strings.TrimSpace(request.Key) == "" {
		return definitions.GetResult{}, errors.New("gcs: object key is required")
	}

	reader, err := s.client.Bucket(s.bucket).Object(request.Key).NewReader(ctx)
	if err != nil {
		if isNotFound(err) {
			return definitions.GetResult{}, fmt.Errorf("gcs: get %q: %w", request.Key, sharedErrors.ErrObjectNotFound)
		}
		return definitions.GetResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "get",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return definitions.GetResult{
		Body: objectstorecommon.NewSanitizedBody(objectstorecommon.SanitizedBodyArgs{
			Body:      reader,
			Key:       request.Key,
			Sanitizer: errorSanitizer,
		}),
		Size: reader.Attrs.Size,
	}, nil
}

// Stat reports one object's size without downloading it. A missing key is
// reported as sharedErrors.ErrObjectNotFound.
func (s *Store) Stat(ctx context.Context, request definitions.StatRequest) (definitions.StatResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.StatResult{}, err
	}
	if strings.TrimSpace(request.Key) == "" {
		return definitions.StatResult{}, errors.New("gcs: object key is required")
	}

	attrs, err := s.client.Bucket(s.bucket).Object(request.Key).Attrs(ctx)
	if err != nil {
		if isNotFound(err) {
			return definitions.StatResult{}, fmt.Errorf("gcs: stat %q: %w", request.Key, sharedErrors.ErrObjectNotFound)
		}
		return definitions.StatResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return definitions.StatResult{Size: attrs.Size}, nil
}

// List returns one page of objects under a prefix.
func (s *Store) List(ctx context.Context, request definitions.ListRequest) (definitions.ListResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.ListResult{}, err
	}
	if request.MaxKeys < 0 {
		return definitions.ListResult{}, errors.New("gcs: max keys must not be negative")
	}

	query := &storage.Query{Prefix: request.Prefix}
	// StartOffset is inclusive. Send it only on the first page; the page token
	// already encodes the continuation position.
	if request.Token == "" && request.StartAfter != "" {
		query.StartOffset = request.StartAfter
	}

	pageSize := int(request.MaxKeys)
	if pageSize == 0 {
		pageSize = objectstorecommon.DefaultPageSize
	}
	pager := iterator.NewPager(s.client.Bucket(s.bucket).Objects(ctx, query), pageSize, request.Token)

	var attrs []*storage.ObjectAttrs
	nextToken, err := pager.NextPage(&attrs)
	if err != nil {
		return definitions.ListResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "list",
			Subject:   request.Prefix,
			Err:       err,
		})
	}

	objects := make([]definitions.ListedObject, 0, len(attrs))
	for _, attr := range attrs {
		if request.Token == "" && request.StartAfter != "" && attr.Name == request.StartAfter {
			continue
		}
		objects = append(objects, definitions.ListedObject{
			Key:  attr.Name,
			Size: attr.Size,
		})
	}

	return definitions.ListResult{
		Objects:   objects,
		NextToken: nextToken,
	}, nil
}

// Delete removes one object. A missing key is not reported as an error.
func (s *Store) Delete(ctx context.Context, request definitions.DeleteRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(request.Key) == "" {
		return errors.New("gcs: object key is required")
	}

	err := s.client.Bucket(s.bucket).Object(request.Key).Delete(ctx)
	if err != nil && !isNotFound(err) {
		return errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "delete",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return nil
}

// isNotFound reports whether err represents a missing GCS object.
func isNotFound(err error) bool {
	return errors.Is(err, storage.ErrObjectNotExist) || gcsHTTPStatus(err) == 404
}

// gcsHTTPStatus exposes the provider HTTP status when present.
func gcsHTTPStatus(err error) int {
	var apiError *googleapi.Error
	if !errors.As(err, &apiError) {
		return 0
	}

	return apiError.Code
}
