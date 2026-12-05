package definitions

import (
	"context"
	"io"
)

// PutRequest describes one object upload.
type PutRequest struct {
	// Key is the complete object key.
	Key string

	// Body is the object content stream.
	Body io.Reader

	// ContentType is the object content type.
	ContentType string

	// Metadata contains non-secret object metadata.
	Metadata map[string]string
}

// PutResult reports the stored object size.
type PutResult struct {
	// Size is the number of bytes uploaded.
	Size int64
}

// DeleteRequest identifies one object to remove.
type DeleteRequest struct {
	// Key is the complete object key.
	Key string
}

// GetRequest identifies one object to download.
type GetRequest struct {
	// Key is the complete object key.
	Key string
}

// GetResult exposes one downloaded object.
type GetResult struct {
	// Body is the object content stream owned by the caller.
	Body io.ReadCloser

	// Size is the object size reported by the store, or -1 when unknown.
	Size int64
}

// ObjectStore stores encrypted backup objects.
type ObjectStore interface {
	// Put uploads one object.
	Put(ctx context.Context, request PutRequest) (PutResult, error)

	// Get downloads one object.
	Get(ctx context.Context, request GetRequest) (GetResult, error)

	// Delete removes one object.
	Delete(ctx context.Context, request DeleteRequest) error
}
