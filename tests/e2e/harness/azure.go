//go:build e2e

package harness

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/Azure/azure-sdk-for-go/sdk/azcore"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/blockblob"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/container"
	"github.com/Azure/azure-sdk-for-go/sdk/storage/azblob/sas"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	storageAzure "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/azure"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/ptr"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const azureImage = "mcr.microsoft.com/azure-storage/azurite:3.38.0@sha256:c26024d62bf4a5b88a40968afd217234c00e1fc9a4790dc6105d1ca7979f6eec"

const azureAccountName = "e2eazure"

var azureAccountKey = base64.StdEncoding.EncodeToString(bytes.Repeat([]byte{0x5a}, 64))

// AzureStorage holds one disposable Azurite container and its client.
type AzureStorage struct {
	Container   testcontainers.Container
	Endpoint    string
	AccountName string
	AccountKey  string
	Client      *azblob.Client
	sasTokens   map[string]string
}

// AzureBucket is one container in the disposable Azurite instance.
type AzureBucket struct {
	client *container.Client
	Name   string
}

func startAzureStorage(ctx context.Context) (*AzureStorage, error) {
	hostPort, err := reserveLoopbackPort()
	if err != nil {
		return nil, err
	}

	request := testcontainers.ContainerRequest{
		Image:        azureImage,
		ExposedPorts: []string{"10000/tcp"},
		HostConfigModifier: loopbackHostConfigAt(loopbackHostConfigAtArgs{
			Port:     "10000/tcp",
			HostPort: hostPort,
		}),
		Env: map[string]string{
			"AZURITE_ACCOUNTS": azureAccountName + ":" + azureAccountKey,
		},
		Cmd: []string{
			"azurite",
			"-l", "/data",
			"--blobHost", "0.0.0.0",
			"--queueHost", "0.0.0.0",
			"--tableHost", "0.0.0.0",
			"--skipApiVersionCheck",
		},
		WaitingFor: wait.ForListeningPort("10000/tcp").
			WithStartupTimeout(2 * time.Minute),
	}
	azurite, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: request,
		Started:          true,
	})
	if err != nil {
		return nil, err
	}

	host, err := azurite.Host(ctx)
	if err != nil {
		_ = azurite.Terminate(ctx)
		return nil, err
	}
	port, err := azurite.MappedPort(ctx, "10000/tcp")
	if err != nil {
		_ = azurite.Terminate(ctx)
		return nil, err
	}

	serviceURL := "http://" + net.JoinHostPort(host, port.Port()) + "/" + azureAccountName
	credential, err := azblob.NewSharedKeyCredential(azureAccountName, azureAccountKey)
	if err != nil {
		_ = azurite.Terminate(ctx)
		return nil, err
	}
	client, err := azblob.NewClientWithSharedKeyCredential(serviceURL, credential, nil)
	if err != nil {
		_ = azurite.Terminate(ctx)
		return nil, err
	}

	return &AzureStorage{
		Container:   azurite,
		Endpoint:    serviceURL,
		AccountName: azureAccountName,
		AccountKey:  azureAccountKey,
		Client:      client,
		sasTokens:   make(map[string]string),
	}, nil
}

// CreateBucket creates a randomly named container and a service SAS for it.
func (s *AzureStorage) CreateBucket(ctx context.Context) (string, error) {
	name := "e2e-" + randomHex()
	if _, err := s.Client.CreateContainer(ctx, name, nil); err != nil {
		return "", fmt.Errorf("create Azure container %s: %w", name, err)
	}

	credential, err := azblob.NewSharedKeyCredential(azureAccountName, azureAccountKey)
	if err != nil {
		return "", fmt.Errorf("create Azure shared key credential: %w", err)
	}
	permissions := sas.ContainerPermissions{
		Read:   true,
		Add:    true,
		Create: true,
		Write:  true,
		Delete: true,
		List:   true,
	}
	query, err := sas.BlobSignatureValues{
		Version:       "2026-02-06",
		Protocol:      sas.ProtocolHTTPSandHTTP,
		ContainerName: name,
		Permissions:   permissions.String(),
		ExpiryTime:    time.Now().Add(24 * time.Hour).UTC(),
	}.SignWithSharedKey(credential)
	if err != nil {
		return "", fmt.Errorf("create Azure SAS for %s: %w", name, err)
	}
	s.sasTokens[name] = query.Encode()

	return name, nil
}

// Bucket returns a handle for one container.
func (s *AzureStorage) Bucket(name string) *AzureBucket {
	return &AzureBucket{
		client: s.Client.ServiceClient().NewContainerClient(name),
		Name:   name,
	}
}

// Store returns the production Azure adapter using the shared key.
func (s *AzureStorage) Store(ctx context.Context, bucket string) (*storageAzure.Store, error) {
	return storageAzure.NewStore(ctx, storageAzure.Config{
		Name:         bucket,
		AccountName:  s.AccountName,
		Container:    bucket,
		BlobEndpoint: s.Endpoint,
		AccountKey:   s.AccountKey,
	})
}

// SASStore returns the production Azure adapter using a service SAS.
func (s *AzureStorage) SASStore(ctx context.Context, bucket string) (*storageAzure.Store, error) {
	token, ok := s.sasTokens[bucket]
	if !ok {
		return nil, fmt.Errorf("no Azure SAS token for bucket %s", bucket)
	}

	return storageAzure.NewStore(ctx, storageAzure.Config{
		Name:         bucket,
		AccountName:  s.AccountName,
		Container:    bucket,
		BlobEndpoint: s.Endpoint,
		SASToken:     token,
	})
}

// Target builds one storage target pointing at this container.
func (s *AzureStorage) Target(args TargetArgs) config.StorageTarget {
	endpoint := args.Endpoint
	if endpoint == "" {
		endpoint = s.Endpoint
	}

	return &config.AzureTarget{
		TargetMeta: config.TargetMeta{
			TargetName:     args.Name,
			TargetRole:     args.Role,
			TargetProvider: config.StorageProviderAzure,
			TargetPrefix:   args.Prefix,
		},
		AccountName:  s.AccountName,
		Container:    args.Bucket,
		BlobEndpoint: endpoint,
		AccountKey:   s.AccountKey,
	}
}

// TargetsJSON serializes storage targets for the CLI environment.
func (s *AzureStorage) TargetsJSON(targets ...config.StorageTarget) (string, error) {
	return marshalTargets(targets...)
}

// TargetProvider reports the provider used by this backend.
func (s *AzureStorage) TargetProvider() config.StorageProvider {
	return config.StorageProviderAzure
}

// Env returns the environment required by the CLI to reach the emulator.
func (s *AzureStorage) Env() map[string]string {
	return nil
}

// PutObject uploads bytes to this container.
func (b *AzureBucket) PutObject(ctx context.Context, args PutObjectArgs) error {
	metadata := make(map[string]*string, len(args.Metadata))
	for key, value := range args.Metadata {
		metadata[key] = ptr.To(value)
	}

	options := &blockblob.UploadBufferOptions{
		Metadata: metadata,
	}
	if args.ContentType != "" {
		options.HTTPHeaders = &blob.HTTPHeaders{BlobContentType: ptr.To(args.ContentType)}
	}

	_, err := b.client.NewBlockBlobClient(args.Key).UploadBuffer(ctx, args.Data, options)
	return err
}

// GetObject downloads one object.
func (b *AzureBucket) GetObject(ctx context.Context, args GetObjectArgs) ([]byte, error) {
	response, err := b.client.NewBlockBlobClient(args.Key).DownloadStream(ctx, nil)
	if err != nil {
		if isAzureNotFound(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer response.Body.Close()

	return io.ReadAll(response.Body)
}

// ObjectMetadata returns the user metadata of one object. Azure metadata names
// are case-insensitive and the service may canonicalize them, so keys are
// normalized to lowercase.
func (b *AzureBucket) ObjectMetadata(ctx context.Context, args ObjectArgs) (map[string]string, error) {
	response, err := b.client.NewBlockBlobClient(args.Key).GetProperties(ctx, nil)
	if err != nil {
		if isAzureNotFound(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}

	metadata := make(map[string]string, len(response.Metadata))
	for key, value := range response.Metadata {
		if value != nil {
			metadata[strings.ToLower(key)] = *value
		}
	}

	return metadata, nil
}

// StatObject returns the stored size of one object.
func (b *AzureBucket) StatObject(ctx context.Context, args StatObjectArgs) (int64, error) {
	response, err := b.client.NewBlockBlobClient(args.Key).GetProperties(ctx, nil)
	if err != nil {
		if isAzureNotFound(err) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	if response.ContentLength == nil {
		return 0, nil
	}

	return *response.ContentLength, nil
}

// DeleteObject removes one object.
func (b *AzureBucket) DeleteObject(ctx context.Context, args DeleteObjectArgs) error {
	_, err := b.client.NewBlockBlobClient(args.Key).Delete(ctx, nil)
	if err != nil && !isAzureNotFound(err) {
		return err
	}

	return nil
}

// CorruptObject flips one ciphertext byte in place.
func (b *AzureBucket) CorruptObject(ctx context.Context, args ObjectArgs) error {
	data, err := b.GetObject(ctx, GetObjectArgs{Key: args.Key})
	if err != nil {
		return err
	}
	if len(data) == 0 {
		return errors.New("cannot corrupt an empty object")
	}
	data[len(data)/2] ^= 0xff
	return b.PutObject(ctx, PutObjectArgs{Key: args.Key, Data: data})
}

// TruncateObject replaces one object with its first half.
func (b *AzureBucket) TruncateObject(ctx context.Context, args ObjectArgs) error {
	data, err := b.GetObject(ctx, GetObjectArgs{Key: args.Key})
	if err != nil {
		return err
	}
	if len(data) < 2 {
		return errors.New("cannot truncate an object shorter than two bytes")
	}
	return b.PutObject(ctx, PutObjectArgs{Key: args.Key, Data: data[:len(data)/2]})
}

// ObjectExists reports whether an object exists.
func (b *AzureBucket) ObjectExists(ctx context.Context, args ObjectArgs) (bool, error) {
	_, err := b.StatObject(ctx, StatObjectArgs{Key: args.Key})
	if err == nil {
		return true, nil
	}
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return false, err
}

func isAzureNotFound(err error) bool {
	var responseError *azcore.ResponseError
	return errors.As(err, &responseError) && responseError.StatusCode == http.StatusNotFound
}
