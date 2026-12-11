// Package azure implements object storage against Azure Blob Storage.
package azure

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/azidentity"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/objectstorecommon"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/endpoint"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/ptr"
)

const (
	// hnsFolderMetadata marks a zero-length blob that represents a directory
	// in a hierarchical namespace account.
	hnsFolderMetadata = "hdi_isfolder"
)

// Config holds the inputs for one Azure Blob Storage store.
type Config struct {
	Name              string
	AccountName       string
	Container         string
	BlobEndpoint      string
	AccountKey        string
	SASToken          string
	DefaultCredential bool
}

// validate checks the adapter configuration without performing network I/O.
func (cfg Config) validate() error {
	if strings.TrimSpace(cfg.AccountName) == "" {
		return errors.New("azure: account name is required")
	}
	if strings.TrimSpace(cfg.Container) == "" {
		return errors.New("azure: container is required")
	}
	if err := endpoint.ValidateServiceURL(cfg.BlobEndpoint); err != nil {
		return fmt.Errorf("azure: blob endpoint %w", err)
	}

	modes := 0
	if strings.TrimSpace(cfg.AccountKey) != "" {
		modes++
	}
	if strings.TrimSpace(cfg.SASToken) != "" {
		modes++
	}
	if cfg.DefaultCredential {
		modes++
	}
	if modes != 1 {
		return errors.New("azure: exactly one credential mode is required")
	}

	return nil
}

// serviceURL returns the configured Blob service URL or the public Azure
// endpoint for the account.
func (cfg Config) serviceURL() string {
	if raw := strings.TrimSpace(cfg.BlobEndpoint); raw != "" {
		return strings.TrimRight(raw, "/")
	}

	return "https://" + strings.TrimSpace(cfg.AccountName) + ".blob.core.windows.net"
}

// Store implements definitions.ObjectStore against one Azure container.
type Store struct {
	client    *azblob.Client
	container string
}

var _ definitions.ObjectStore = (*Store)(nil)

var errorSanitizer = objectstorecommon.ErrorSanitizer{
	Provider: "azure",
	Status:   azureHTTPStatus,
}

// NewStore builds an object store for the configured container. Explicit
// credentials are validated locally and cause no network I/O.
func NewStore(ctx context.Context, cfg Config) (*Store, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := cfg.validate(); err != nil {
		return nil, err
	}

	serviceURL := cfg.serviceURL()
	var (
		client *azblob.Client
		err    error
	)

	switch {
	case strings.TrimSpace(cfg.AccountKey) != "":
		credential, credentialErr := azblob.NewSharedKeyCredential(
			strings.TrimSpace(cfg.AccountName),
			strings.TrimSpace(cfg.AccountKey),
		)
		if credentialErr != nil {
			return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
				Operation: "create shared key credential",
				Subject:   cfg.Container,
				Err:       credentialErr,
			})
		}
		client, err = azblob.NewClientWithSharedKeyCredential(serviceURL, credential, nil)
	case strings.TrimSpace(cfg.SASToken) != "":
		sasToken := strings.TrimPrefix(strings.TrimSpace(cfg.SASToken), "?")
		client, err = azblob.NewClientWithNoCredential(serviceURL+"?"+sasToken, nil)
	default:
		credential, credentialErr := azidentity.NewDefaultAzureCredential(nil)
		if credentialErr != nil {
			return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
				Operation: "create default credential",
				Subject:   cfg.Container,
				Err:       credentialErr,
			})
		}
		client, err = azblob.NewClient(serviceURL, credential, nil)
	}
	if err != nil {
		return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "create client",
			Subject:   cfg.Container,
			Err:       err,
		})
	}

	return &Store{
		client:    client,
		container: strings.TrimSpace(cfg.Container),
	}, nil
}

// Put streams one object into the container and returns the number of bytes
// read from the request body.
func (s *Store) Put(ctx context.Context, request definitions.PutRequest) (definitions.PutResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.PutResult{}, err
	}
	if strings.TrimSpace(request.Key) == "" {
		return definitions.PutResult{}, errors.New("azure: object key is required")
	}
	if request.Body == nil {
		return definitions.PutResult{}, errors.New("azure: object body is required")
	}

	contentType := request.ContentType
	if contentType == "" {
		contentType = objectstorecommon.DefaultContentType
	}

	metadata := make(map[string]*string, len(request.Metadata))
	for key, value := range request.Metadata {
		metadata[key] = ptr.To(value)
	}

	body := objectstorecommon.NewCountingReader(ctx, request.Body)
	_, err := s.client.
		ServiceClient().
		NewContainerClient(s.container).
		NewBlockBlobClient(request.Key).
		UploadStream(ctx, body, &blockblob.UploadStreamOptions{
			HTTPHeaders: &blob.HTTPHeaders{BlobContentType: ptr.To(contentType)},
			Metadata:    metadata,
		})
	if err != nil {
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
		return definitions.GetResult{}, errors.New("azure: object key is required")
	}

	response, err := s.client.
		ServiceClient().
		NewContainerClient(s.container).
		NewBlockBlobClient(request.Key).
		DownloadStream(ctx, nil)
	if err != nil {
		if isNotFound(err) {
			return definitions.GetResult{}, fmt.Errorf("azure: get %q: %w", request.Key, sharedErrors.ErrObjectNotFound)
		}
		return definitions.GetResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "get",
			Subject:   request.Key,
			Err:       err,
		})
	}

	size := int64(0)
	if response.ContentLength != nil {
		size = *response.ContentLength
	}

	return definitions.GetResult{
		Body: objectstorecommon.NewSanitizedBody(objectstorecommon.SanitizedBodyArgs{
			Body:      response.Body,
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
		return definitions.StatResult{}, errors.New("azure: object key is required")
	}

	response, err := s.client.
		ServiceClient().
		NewContainerClient(s.container).
		NewBlockBlobClient(request.Key).
		GetProperties(ctx, nil)
	if err != nil {
		if isNotFound(err) {
			return definitions.StatResult{}, fmt.Errorf("azure: stat %q: %w", request.Key, sharedErrors.ErrObjectNotFound)
		}
		return definitions.StatResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}

	size := int64(0)
	if response.ContentLength != nil {
		size = *response.ContentLength
	}

	return definitions.StatResult{Size: size}, nil
}

// List returns one page of objects under a prefix.
func (s *Store) List(ctx context.Context, request definitions.ListRequest) (definitions.ListResult, error) {
	if err := ctx.Err(); err != nil {
		return definitions.ListResult{}, err
	}
	if request.MaxKeys < 0 {
		return definitions.ListResult{}, errors.New("azure: max keys must not be negative")
	}

	options := &container.ListBlobsFlatOptions{
		Include: container.ListBlobsInclude{Metadata: true},
	}
	if request.Prefix != "" {
		options.Prefix = ptr.To(request.Prefix)
	}
	if request.Token != "" {
		options.Marker = ptr.To(request.Token)
	} else if request.StartAfter != "" {
		// StartFrom is inclusive, so the exact key is skipped below.
		options.StartFrom = ptr.To(request.StartAfter)
	}
	if request.MaxKeys > 0 {
		options.MaxResults = ptr.To(request.MaxKeys)
	} else {
		options.MaxResults = ptr.To(int32(objectstorecommon.DefaultPageSize))
	}

	page, err := s.client.
		ServiceClient().
		NewContainerClient(s.container).
		NewListBlobsFlatPager(options).
		NextPage(ctx)
	if err != nil {
		return definitions.ListResult{}, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "list",
			Subject:   request.Prefix,
			Err:       err,
		})
	}

	objects := make([]definitions.ListedObject, 0)
	if page.Segment != nil {
		for _, item := range page.Segment.BlobItems {
			if isHierarchicalNamespaceDirectory(item) {
				continue
			}
			if item.Name == nil {
				continue
			}
			if request.Token == "" && request.StartAfter != "" && *item.Name <= request.StartAfter {
				continue
			}

			size := int64(0)
			if item.Properties != nil && item.Properties.ContentLength != nil {
				size = *item.Properties.ContentLength
			}
			objects = append(objects, definitions.ListedObject{
				Key:  *item.Name,
				Size: size,
			})
		}
	}

	nextToken := ""
	if page.NextMarker != nil {
		nextToken = *page.NextMarker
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
		return errors.New("azure: object key is required")
	}

	_, err := s.client.
		ServiceClient().
		NewContainerClient(s.container).
		NewBlockBlobClient(request.Key).
		Delete(ctx, nil)
	if err != nil && !isNotFound(err) {
		return errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "delete",
			Subject:   request.Key,
			Err:       err,
		})
	}

	return nil
}

// isHierarchicalNamespaceDirectory reports whether a listed item represents a
// directory in a hierarchical namespace account.
func isHierarchicalNamespaceDirectory(item *container.BlobItem) bool {
	if item == nil {
		return false
	}
	for key, value := range item.Metadata {
		if strings.EqualFold(key, hnsFolderMetadata) && value != nil && strings.EqualFold(*value, "true") {
			return true
		}
	}
	if item.Properties != nil && item.Properties.ResourceType != nil {
		return strings.EqualFold(*item.Properties.ResourceType, "directory")
	}

	return false
}

// isNotFound reports whether err represents a missing Azure blob.
func isNotFound(err error) bool {
	return azureHTTPStatus(err) == http.StatusNotFound
}

// azureHTTPStatus exposes the provider HTTP status when present.
func azureHTTPStatus(err error) int {
	var responseError *azcore.ResponseError
	if !errors.As(err, &responseError) {
		return 0
	}

	return responseError.StatusCode
}
