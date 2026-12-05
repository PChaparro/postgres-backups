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

// ObjectStore stores encrypted backup objects.
type ObjectStore interface {
	// Put uploads one object.
	Put(ctx context.Context, request PutRequest) (PutResult, error)

	// Delete removes one object.
	Delete(ctx context.Context, request DeleteRequest) error
}
