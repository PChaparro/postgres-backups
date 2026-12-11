// Package objectstorecommon provides provider-neutral helpers shared by the
// object storage adapters.
package objectstorecommon

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
)

const (
	// DefaultContentType is used when the caller does not provide one.
	DefaultContentType = "application/octet-stream"

	// DefaultPageSize is the page size used when the caller does not request
	// one.
	DefaultPageSize = 1000
)

// SanitizeErrorArgs holds the inputs for ErrorSanitizer.Sanitize.
type SanitizeErrorArgs struct {
	Operation string
	Subject   string
	Err       error
}

// ErrorSanitizer builds provider-specific, credential-safe error summaries.
type ErrorSanitizer struct {
	Provider string
	Code     func(error) string
	Status   func(error) int
}

// Sanitize keeps operation context while hiding provider request details that
// may contain URLs or credentials.
func (sanitizer ErrorSanitizer) Sanitize(args SanitizeErrorArgs) error {
	if args.Err == nil {
		return nil
	}

	summary := fmt.Sprintf("%s: %s %q failed", sanitizer.Provider, args.Operation, args.Subject)
	if sanitizer.Code != nil {
		if code := strings.TrimSpace(sanitizer.Code(args.Err)); code != "" {
			summary += ": " + code
		}
	}
	if sanitizer.Status != nil {
		if status := sanitizer.Status(args.Err); status > 0 {
			summary += fmt.Sprintf(" (HTTP %d)", status)
		}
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

// SanitizedBodyArgs holds the inputs for NewSanitizedBody.
type SanitizedBodyArgs struct {
	Body      io.ReadCloser
	Key       string
	Sanitizer ErrorSanitizer
}

// SanitizedBody sanitizes read and close errors from a downloaded object.
type SanitizedBody struct {
	body      io.ReadCloser
	key       string
	sanitizer ErrorSanitizer
}

// NewSanitizedBody wraps a downloaded object body with error sanitization.
func NewSanitizedBody(args SanitizedBodyArgs) *SanitizedBody {
	return &SanitizedBody{
		body:      args.Body,
		key:       args.Key,
		sanitizer: args.Sanitizer,
	}
}

// Read reads from the wrapped body and sanitizes non-EOF errors.
func (body *SanitizedBody) Read(data []byte) (int, error) {
	read, err := body.body.Read(data)
	if err != nil && !errors.Is(err, io.EOF) {
		return read, body.sanitizer.Sanitize(SanitizeErrorArgs{
			Operation: "download",
			Subject:   body.key,
			Err:       err,
		})
	}

	return read, err
}

// Close closes the wrapped body and sanitizes close errors.
func (body *SanitizedBody) Close() error {
	if err := body.body.Close(); err != nil {
		return body.sanitizer.Sanitize(SanitizeErrorArgs{
			Operation: "close",
			Subject:   body.key,
			Err:       err,
		})
	}

	return nil
}

// CountingReader counts bytes read from the wrapped reader and stops once the
// context is done, so buffered uploads honor cancellation.
type CountingReader struct {
	ctx    context.Context
	reader io.Reader
	count  int64
}

// NewCountingReader wraps a reader with context-aware byte counting.
func NewCountingReader(ctx context.Context, reader io.Reader) *CountingReader {
	return &CountingReader{ctx: ctx, reader: reader}
}

// Read reads from the wrapped reader and adds the result to the byte count.
func (reader *CountingReader) Read(buffer []byte) (int, error) {
	if err := reader.ctx.Err(); err != nil {
		return 0, err
	}

	read, err := reader.reader.Read(buffer)
	reader.count += int64(read)

	return read, err
}

// Count reports the total bytes read so far.
func (reader *CountingReader) Count() int64 {
	return reader.count
}
