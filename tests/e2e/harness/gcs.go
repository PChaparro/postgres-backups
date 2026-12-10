//go:build e2e

package harness

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"time"

	"cloud.google.com/go/storage"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	storageGCS "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/gcs"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"google.golang.org/api/option"
)

const gcsImage = "docker.io/fsouza/fake-gcs-server:1.53.0@sha256:3749ea585c88b3314f3df3ea0943ded87a954e9ee51072e65ead096b47a9377b"

const gcsProject = "e2e-project"

// GCSStorage holds one disposable fake GCS container and its client.
type GCSStorage struct {
	Container            testcontainers.Container
	Endpoint             string
	Client               *storage.Client
	previousEmulatorHost string
	hadEmulatorHost      bool
}

// GCSBucket is one bucket in the disposable GCS container.
type GCSBucket struct {
	client *storage.Client
	Name   string
}

func startGCSStorage(ctx context.Context) (*GCSStorage, error) {
	hostPort, err := reserveLoopbackPort()
	if err != nil {
		return nil, err
	}
	endpoint := "http://" + net.JoinHostPort("127.0.0.1", hostPort)

	request := testcontainers.ContainerRequest{
		Image:        gcsImage,
		ExposedPorts: []string{"4443/tcp"},
		HostConfigModifier: loopbackHostConfigAt(loopbackHostConfigAtArgs{
			Port:     "4443/tcp",
			HostPort: hostPort,
		}),
		Cmd: []string{
			"-scheme", "http",
			"-port", "4443",
			"-backend", "memory",
			"-external-url", endpoint,
		},
		WaitingFor: wait.ForListeningPort("4443/tcp").
			WithStartupTimeout(2 * time.Minute),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: request,
		Started:          true,
	})
	if err != nil {
		return nil, err
	}

	host, err := container.Host(ctx)
	if err != nil {
		_ = container.Terminate(ctx)
		return nil, err
	}
	port, err := container.MappedPort(ctx, "4443/tcp")
	if err != nil {
		_ = container.Terminate(ctx)
		return nil, err
	}

	endpoint = "http://" + net.JoinHostPort(host, port.Port())
	client, err := storage.NewClient(ctx,
		option.WithEndpoint(endpoint+"/storage/v1/"),
		option.WithoutAuthentication(),
		storage.WithJSONReads(),
	)
	if err != nil {
		_ = container.Terminate(ctx)
		return nil, err
	}

	previousEmulatorHost, hadEmulatorHost := os.LookupEnv("STORAGE_EMULATOR_HOST")
	if err := os.Setenv("STORAGE_EMULATOR_HOST", endpoint); err != nil {
		_ = client.Close()
		_ = container.Terminate(ctx)
		return nil, err
	}

	return &GCSStorage{
		Container:            container,
		Endpoint:             endpoint,
		Client:               client,
		previousEmulatorHost: previousEmulatorHost,
		hadEmulatorHost:      hadEmulatorHost,
	}, nil
}

// Close restores the previous emulator environment and releases the client.
func (s *GCSStorage) Close() error {
	if s == nil {
		return nil
	}
	if s.hadEmulatorHost {
		_ = os.Setenv("STORAGE_EMULATOR_HOST", s.previousEmulatorHost)
	} else {
		_ = os.Unsetenv("STORAGE_EMULATOR_HOST")
	}
	if s.Client != nil {
		return s.Client.Close()
	}
	return nil
}

// CreateBucket creates a randomly named bucket.
func (s *GCSStorage) CreateBucket(ctx context.Context) (string, error) {
	name := "e2e-" + randomHex()
	if err := s.Client.Bucket(name).Create(ctx, gcsProject, nil); err != nil {
		return "", fmt.Errorf("create GCS bucket %s: %w", name, err)
	}
	return name, nil
}

// Bucket returns a handle for one bucket.
func (s *GCSStorage) Bucket(name string) *GCSBucket {
	return &GCSBucket{client: s.Client, Name: name}
}

// Store returns the production GCS adapter for one bucket.
func (s *GCSStorage) Store(ctx context.Context, bucket string) (*storageGCS.Store, error) {
	return storageGCS.NewStore(ctx, storageGCS.Config{
		Name:           bucket,
		Bucket:         bucket,
		Endpoint:       s.Endpoint,
		CredentialsADC: true,
	})
}

// Target builds one storage target pointing at this container.
func (s *GCSStorage) Target(args TargetArgs) config.StorageTarget {
	endpoint := args.Endpoint
	if endpoint == "" {
		endpoint = s.Endpoint
	}
	return &config.GCSTarget{
		TargetMeta: config.TargetMeta{
			TargetName:     args.Name,
			TargetRole:     args.Role,
			TargetProvider: config.StorageProviderGCS,
			TargetPrefix:   args.Prefix,
		},
		Bucket:         args.Bucket,
		EndpointURL:    endpoint,
		CredentialsADC: true,
	}
}

// TargetsJSON serializes storage targets for the CLI environment.
func (s *GCSStorage) TargetsJSON(targets ...config.StorageTarget) (string, error) {
	return marshalTargets(targets...)
}

// TargetProvider reports the provider used by this backend.
func (s *GCSStorage) TargetProvider() config.StorageProvider {
	return config.StorageProviderGCS
}

// Env returns the environment required by the CLI to reach the emulator.
func (s *GCSStorage) Env() map[string]string {
	return map[string]string{
		"STORAGE_EMULATOR_HOST": s.Endpoint,
	}
}

// PutObject uploads bytes to this bucket.
func (b *GCSBucket) PutObject(ctx context.Context, args PutObjectArgs) error {
	writer := b.client.Bucket(b.Name).Object(args.Key).NewWriter(ctx)
	writer.ContentType = args.ContentType
	writer.Metadata = args.Metadata
	if _, err := writer.Write(args.Data); err != nil {
		_ = writer.CloseWithError(err)
		return err
	}
	return writer.Close()
}

// GetObject downloads one object.
func (b *GCSBucket) GetObject(ctx context.Context, args GetObjectArgs) ([]byte, error) {
	reader, err := b.client.Bucket(b.Name).Object(args.Key).NewReader(ctx)
	if err != nil {
		if errors.Is(err, storage.ErrObjectNotExist) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer reader.Close()
	return io.ReadAll(reader)
}

// StatObject returns the stored size of one object.
func (b *GCSBucket) StatObject(ctx context.Context, args StatObjectArgs) (int64, error) {
	attrs, err := b.client.Bucket(b.Name).Object(args.Key).Attrs(ctx)
	if err != nil {
		if errors.Is(err, storage.ErrObjectNotExist) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return attrs.Size, nil
}

// DeleteObject removes one object.
func (b *GCSBucket) DeleteObject(ctx context.Context, args DeleteObjectArgs) error {
	return b.client.Bucket(b.Name).Object(args.Key).Delete(ctx)
}

// CorruptObject flips one ciphertext byte in place.
func (b *GCSBucket) CorruptObject(ctx context.Context, args ObjectArgs) error {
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
func (b *GCSBucket) TruncateObject(ctx context.Context, args ObjectArgs) error {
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
func (b *GCSBucket) ObjectExists(ctx context.Context, args ObjectArgs) (bool, error) {
	_, err := b.StatObject(ctx, StatObjectArgs{Key: args.Key})
	if err == nil {
		return true, nil
	}
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return false, err
}

// reserveLoopbackPort reserves a free loopback port for the emulator's public
// URL. The listener is closed before the container starts.
func reserveLoopbackPort() (string, error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", err
	}
	defer listener.Close()

	address, ok := listener.Addr().(*net.TCPAddr)
	if !ok {
		return "", errors.New("GCS emulator address is not TCP")
	}

	return strconv.Itoa(address.Port), nil
}
