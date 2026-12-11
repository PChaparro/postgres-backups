// Package s3 implements object storage against S3-compatible services.
package s3

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/objectstorecommon"
)

// abortTimeout bounds multipart cleanup after the operation context ends.
const abortTimeout = 30 * time.Second

// Store implements definitions.ObjectStore against one bucket.
type Store struct {
	client   *awss3.Client
	uploader *transfermanager.Client
	bucket   string
}

var _ definitions.ObjectStore = (*Store)(nil)

var errorSanitizer = objectstorecommon.ErrorSanitizer{
	Provider: "s3",
	Code:     s3ErrorCode,
	Status:   s3HTTPStatus,
}

// NewStore builds an object store for the configured bucket. It performs no
// network I/O.
func NewStore(cfg Config) (*Store, error) {
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	client := awss3.NewFromConfig(aws.Config{
		Region:      cfg.Region,
		Credentials: aws.NewCredentialsCache(credentials.NewStaticCredentialsProvider(cfg.AccessKeyID, cfg.SecretAccessKey, "")),
	}, func(options *awss3.Options) {
		if cfg.Endpoint != "" {
			options.BaseEndpoint = aws.String(cfg.Endpoint)
		}
		options.UsePathStyle = cfg.ForcePathStyle
	})

	uploader := transfermanager.New(client, func(options *transfermanager.Options) {
		// AbortMultipartUpload must run after the caller's context ends so a
		// canceled upload does not leave orphaned parts behind.
		options.FailTimeout = abortTimeout
	})

	return &Store{
		client:   client,
		uploader: uploader,
		bucket:   cfg.Bucket,
	}, nil
}

// Put streams one object into the bucket and returns the number of bytes read
// from the request body. The transfer manager uploads in a single request for
// small bodies and aborts the multipart upload on failure for large ones. If
// the abort request itself fails, incomplete parts remain and must be reclaimed
// by a bucket lifecycle rule.
func (s *Store) Put(ctx context.Context, request definitions.PutRequest) (definitions.PutResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.PutResult{}, err
	}
	if strings.TrimSpace(request.Key) == "" {
		return definitions.PutResult{}, errors.New("s3: object key is required")
	}
	if request.Body == nil {
		return definitions.PutResult{}, errors.New("s3: object body is required")
	}

	body := objectstorecommon.NewCountingReader(ctx, request.Body)
	contentType := request.ContentType
	if contentType == "" {
		contentType = objectstorecommon.DefaultContentType
	}
	input := &transfermanager.UploadObjectInput{
		Bucket:      aws.String(s.bucket),
		Key:         aws.String(request.Key),
		Body:        body,
		Metadata:    request.Metadata,
		ContentType: aws.String(contentType),
	}

	output, err := s.uploader.UploadObject(ctx, input)
	if err != nil {
		return definitions.PutResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "upload",
			Subject:   request.Key,
			Err:       err,
		})
	}

	// ContentLength reports the object size measured by the transfer manager,
	// which remains correct when a multipart upload retries part reads.
	size := body.Count()
	if output.ContentLength != nil {
		size = *output.ContentLength
	}

	return definitions.PutResult{Size: size}, nil
}

// Get downloads one object. A missing key is reported as
// sharedErrors.ErrObjectNotFound.
func (s *Store) Get(ctx context.Context, request definitions.GetRequest) (definitions.GetResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.GetResult{}, err
	}
	if strings.TrimSpace(request.Key) == "" {
		return definitions.GetResult{}, errors.New("s3: object key is required")
	}

	output, err := s.client.GetObject(ctx, &awss3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(request.Key),
	})
	if err != nil {
		if isNotFound(err) {
			return definitions.GetResult{}, fmt.Errorf("s3: get %q: %w", request.Key, sharedErrors.ErrObjectNotFound)
		}
		return definitions.GetResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "get",
			Subject:   request.Key,
			Err:       err,
		})
	}

	size := int64(-1)
	if output.ContentLength != nil {
		size = *output.ContentLength
	}

	return definitions.GetResult{
		Body: objectstorecommon.NewSanitizedBody(objectstorecommon.SanitizedBodyArgs{
			Body:      output.Body,
			Key:       request.Key,
			Sanitizer: errorSanitizer,
		}),
		Size: size,
	}, nil
}

// Stat reports one object's size without downloading it. A missing key is
// reported as sharedErrors.ErrObjectNotFound.
func (s *Store) Stat(ctx context.Context, request definitions.StatRequest) (definitions.StatResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.StatResult{}, err
	}
	if strings.TrimSpace(request.Key) == "" {
		return definitions.StatResult{}, errors.New("s3: object key is required")
	}

	output, err := s.client.HeadObject(ctx, &awss3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(request.Key),
	})
	if err != nil {
		if isNotFound(err) {
			return definitions.StatResult{}, fmt.Errorf("s3: stat %q: %w", request.Key, sharedErrors.ErrObjectNotFound)
		}
		return definitions.StatResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return definitions.StatResult{Size: aws.ToInt64(output.ContentLength)}, nil
}

// List returns one page of objects under a prefix.
func (s *Store) List(ctx context.Context, request definitions.ListRequest) (definitions.ListResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.ListResult{}, err
	}
	if request.MaxKeys < 0 {
		return definitions.ListResult{}, errors.New("s3: max keys must not be negative")
	}

	input := &awss3.ListObjectsV2Input{
		Bucket: aws.String(s.bucket),
		Prefix: aws.String(request.Prefix),
	}
	if request.MaxKeys > 0 {
		input.MaxKeys = aws.Int32(request.MaxKeys)
	}
	if request.StartAfter != "" {
		input.StartAfter = aws.String(request.StartAfter)
	}
	if request.Token != "" {
		input.ContinuationToken = aws.String(request.Token)
	}

	output, err := s.client.ListObjectsV2(ctx, input)
	if err != nil {
		return definitions.ListResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "list",
			Subject:   request.Prefix,
			Err:       err,
		})
	}

	objects := make([]definitions.ListedObject, 0, len(output.Contents))
	for _, object := range output.Contents {
		objects = append(objects, definitions.ListedObject{
			Key:  aws.ToString(object.Key),
			Size: aws.ToInt64(object.Size),
		})
	}

	nextToken := ""
	if aws.ToBool(output.IsTruncated) {
		nextToken = aws.ToString(output.NextContinuationToken)
	}

	return definitions.ListResult{
		Objects:   objects,
		NextToken: nextToken,
	}, nil
}

// Delete removes one object. S3 deletes are idempotent, so a missing key is not
// reported as an error.
func (s *Store) Delete(ctx context.Context, request definitions.DeleteRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if strings.TrimSpace(request.Key) == "" {
		return errors.New("s3: object key is required")
	}

	_, err := s.client.DeleteObject(ctx, &awss3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(request.Key),
	})
	if err != nil {
		return errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "delete",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return nil
}

// s3APIError exposes the provider error code when present.
type s3APIError interface {
	error
	ErrorCode() string
}

// s3StatusError exposes the provider HTTP status when present.
type s3StatusError interface {
	error
	HTTPStatusCode() int
}

// isNotFound reports whether err represents a missing S3 object.
func isNotFound(err error) bool {
	switch s3ErrorCode(err) {
	case "NoSuchKey", "NotFound":
		return true
	}

	return s3HTTPStatus(err) == 404
}

// s3ErrorCode exposes the provider error code when present.
func s3ErrorCode(err error) string {
	apiError, ok := errors.AsType[s3APIError](err)
	if !ok {
		return ""
	}

	return apiError.ErrorCode()
}

// s3HTTPStatus exposes the provider HTTP status when present.
func s3HTTPStatus(err error) int {
	statusError, ok := errors.AsType[s3StatusError](err)
	if !ok {
		return 0
	}

	return statusError.HTTPStatusCode()
}
