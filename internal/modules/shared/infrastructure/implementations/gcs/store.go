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
	"google.golang.org/api/googleapi"
	"google.golang.org/api/iterator"
	"google.golang.org/api/option"
)

const (
	// defaultContentType is used when the caller does not provide one.
	defaultContentType = "application/octet-stream"

	// defaultPageSize mirrors the default used by S3-compatible stores.
	defaultPageSize = 1000

	// storageAPIPath is the JSON API path used by the GCS client.
	storageAPIPath = "/storage/v1/"
)

// Store implements definitions.ObjectStore against one bucket.
type Store struct {
	client *storage.Client
	bucket string
}

var _ definitions.ObjectStore = (*Store)(nil)

// NewStore builds an object store for the configured bucket. It performs no
// network I/O when explicit credentials are used.
func NewStore(ctx context.Context, cfg Config) (*Store, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	client, err := storage.NewClient(ctx, clientOptions(cfg)...)
	if err != nil {
		return nil, sanitizeError(sanitizeErrorArgs{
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
		writer.ContentType = defaultContentType
	}
	writer.Metadata = request.Metadata

	body := &countingReader{ctx: ctx, reader: request.Body}
	if _, err := io.Copy(writer, body); err != nil {
		_ = writer.CloseWithError(err)
		return definitions.PutResult{}, sanitizeError(sanitizeErrorArgs{
			Operation: "upload",
			Subject:   request.Key,
			Err:       err,
		})
	}
	if err := writer.Close(); err != nil {
		return definitions.PutResult{}, sanitizeError(sanitizeErrorArgs{
			Operation: "upload",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return definitions.PutResult{Size: body.count}, nil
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
		return definitions.GetResult{}, sanitizeError(sanitizeErrorArgs{
			Operation: "get",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return definitions.GetResult{
		Body: &sanitizedBody{
			body: reader,
			key:  request.Key,
		},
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
		return definitions.StatResult{}, sanitizeError(sanitizeErrorArgs{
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
		pageSize = defaultPageSize
	}
	pager := iterator.NewPager(s.client.Bucket(s.bucket).Objects(ctx, query), pageSize, request.Token)

	var attrs []*storage.ObjectAttrs
	nextToken, err := pager.NextPage(&attrs)
	if err != nil {
		return definitions.ListResult{}, sanitizeError(sanitizeErrorArgs{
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
		return sanitizeError(sanitizeErrorArgs{
			Operation: "delete",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return nil
}

// isNotFound reports whether err represents a missing GCS object.
func isNotFound(err error) bool {
	if errors.Is(err, storage.ErrObjectNotExist) {
		return true
	}

	var apiError *googleapi.Error
	return errors.As(err, &apiError) && apiError.Code == 404
}

// sanitizeErrorArgs holds the inputs for sanitizeError.
type sanitizeErrorArgs struct {
	Operation string
	Subject   string
	Err       error
}

// sanitizeError keeps operation context while hiding the provider's raw request
// details, which may contain URLs or credentials.
func sanitizeError(args sanitizeErrorArgs) error {
	if args.Err == nil {
		return nil
	}

	summary := fmt.Sprintf("gcs: %s %q failed", args.Operation, args.Subject)
	var apiError *googleapi.Error
	if errors.As(args.Err, &apiError) && apiError.Code > 0 {
		summary += fmt.Sprintf(" (HTTP %d)", apiError.Code)
	}

	return &sanitizedError{message: summary, cause: args.Err}
}

// sanitizedError exposes a safe summary while preserving the original cause for
// errors.Is and errors.As.
type sanitizedError struct {
	message string
	cause   error
}

func (err *sanitizedError) Error() string {
	return err.message
}

func (err *sanitizedError) Unwrap() error {
	return err.cause
}

// sanitizedBody sanitizes read and close errors from a downloaded object.
type sanitizedBody struct {
	body io.ReadCloser
	key  string
}

func (body *sanitizedBody) Read(data []byte) (int, error) {
	read, err := body.body.Read(data)
	if err != nil && !errors.Is(err, io.EOF) {
		return read, sanitizeError(sanitizeErrorArgs{
			Operation: "download",
			Subject:   body.key,
			Err:       err,
		})
	}

	return read, err
}

func (body *sanitizedBody) Close() error {
	if err := body.body.Close(); err != nil {
		return sanitizeError(sanitizeErrorArgs{
			Operation: "close",
			Subject:   body.key,
			Err:       err,
		})
	}

	return nil
}

// countingReader counts bytes read from the wrapped reader and stops once the
// operation context is done, so buffered uploads honor cancellation.
type countingReader struct {
	ctx    context.Context
	reader io.Reader
	count  int64
}

// Read reads from the wrapped reader, adding the result to the byte count.
func (r *countingReader) Read(buffer []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}

	read, err := r.reader.Read(buffer)
	r.count += int64(read)

	return read, err
}
