// Package s3 implements object storage against S3-compatible services.
package s3

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/transfermanager"
	awss3 "github.com/aws/aws-sdk-go-v2/service/s3"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
)

// abortTimeout bounds multipart cleanup after the operation context ends.
const (
	// abortTimeout bounds multipart cleanup after the operation context ends.
	abortTimeout = 30 * time.Second

	// defaultContentType is used when the caller does not provide one.
	defaultContentType = "application/octet-stream"
)

// Store implements definitions.ObjectStore against one bucket.
type Store struct {
	client   *awss3.Client
	uploader *transfermanager.Client
	bucket   string
}

var _ definitions.ObjectStore = (*Store)(nil)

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

	body := &countingReader{ctx: ctx, reader: request.Body}
	contentType := request.ContentType
	if contentType == "" {
		contentType = defaultContentType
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
		return definitions.PutResult{}, fmt.Errorf("s3: upload %q: %w", request.Key, err)
	}

	// ContentLength reports the object size measured by the transfer manager,
	// which remains correct when a multipart upload retries part reads.
	size := body.count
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
		return definitions.GetResult{}, fmt.Errorf("s3: get %q: %w", request.Key, err)
	}

	size := int64(-1)
	if output.ContentLength != nil {
		size = *output.ContentLength
	}

	return definitions.GetResult{
		Body: output.Body,
		Size: size,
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
		return fmt.Errorf("s3: delete %q: %w", request.Key, err)
	}

	return nil
}

// isNotFound reports whether err represents a missing S3 object.
func isNotFound(err error) bool {
	var apiError interface {
		ErrorCode() string
	}
	if errors.As(err, &apiError) {
		switch apiError.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return true
		}
	}

	var statusError interface {
		HTTPStatusCode() int
	}

	return errors.As(err, &statusError) && statusError.HTTPStatusCode() == 404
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
