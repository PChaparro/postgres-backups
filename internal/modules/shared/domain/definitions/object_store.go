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

// StatRequest identifies one object to inspect.
type StatRequest struct {
	// Key is the complete object key.
	Key string
}

// StatResult reports one object's metadata.
type StatResult struct {
	// Size is the stored object size.
	Size int64
}

// ListRequest describes one page of a prefix listing.
type ListRequest struct {
	// Prefix limits the listing to keys with this prefix.
	Prefix string

	// StartAfter skips keys that are not lexicographically greater.
	StartAfter string

	// Token continues a previous listing when non-empty.
	Token string

	// MaxKeys bounds the page size; zero uses the store default.
	MaxKeys int32
}

// ListedObject describes one object returned by List.
type ListedObject struct {
	// Key is the complete object key.
	Key string

	// Size is the stored object size.
	Size int64
}

// ListResult reports one page of a prefix listing.
type ListResult struct {
	// Objects contains the keys in ascending lexicographic order.
	Objects []ListedObject

	// NextToken continues the listing when non-empty.
	NextToken string
}

// ObjectStore stores encrypted backup objects.
type ObjectStore interface {
	// Put uploads one object.
	Put(ctx context.Context, request PutRequest) (PutResult, error)

	// Get downloads one object.
	Get(ctx context.Context, request GetRequest) (GetResult, error)

	// Stat reports one object's metadata without downloading it.
	Stat(ctx context.Context, request StatRequest) (StatResult, error)

	// List returns one page of objects under a prefix.
	List(ctx context.Context, request ListRequest) (ListResult, error)

	// Delete removes one object.
	Delete(ctx context.Context, request DeleteRequest) error
}
