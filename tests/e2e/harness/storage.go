//go:build e2e

package harness

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	storageS3 "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/s3"
	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	smithyhttp "github.com/aws/smithy-go/transport/http"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const siloImage = "docker.io/pgsty/silo:RELEASE.2026-11-12T00-00-00Z@sha256:6f48a60830eb101e19f955124914554d73c4a4721396d3d13d61634e1396eadf"

// ErrNotFound reports a missing object.
var ErrNotFound = errors.New("object not found")

// Storage holds one disposable S3-compatible container and its client.
type Storage struct {
	Container testcontainers.Container
	Endpoint  string
	Region    string
	AccessKey string
	SecretKey string
	Client    *s3.Client
}

// Bucket is one bucket in the disposable storage container.
type Bucket struct {
	client *s3.Client
	Name   string
}

func startStorage(ctx context.Context) (*Storage, error) {
	request := testcontainers.ContainerRequest{
		Image:              siloImage,
		ExposedPorts:       []string{"9000/tcp"},
		HostConfigModifier: loopbackHostConfig("9000/tcp"),
		Env: map[string]string{
			"MINIO_ROOT_USER":     minioUser,
			"MINIO_ROOT_PASSWORD": minioPassword,
		},
		Cmd: []string{"server", "/data"},
		WaitingFor: wait.ForHTTP("/minio/health/live").
			WithPort("9000/tcp").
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
	port, err := container.MappedPort(ctx, "9000/tcp")
	if err != nil {
		_ = container.Terminate(ctx)
		return nil, err
	}

	endpoint := "http://" + net.JoinHostPort(host, port.Port())
	client := s3.NewFromConfig(aws.Config{
		Region:      "us-east-1",
		Credentials: credentials.NewStaticCredentialsProvider(minioUser, minioPassword, ""),
	}, func(options *s3.Options) {
		options.BaseEndpoint = aws.String(endpoint)
		options.UsePathStyle = true
	})

	return &Storage{
		Container: container,
		Endpoint:  endpoint,
		Region:    "us-east-1",
		AccessKey: minioUser,
		SecretKey: minioPassword,
		Client:    client,
	}, nil
}

// CreateBucket creates a randomly named bucket.
func (s *Storage) CreateBucket(ctx context.Context) (string, error) {
	name := "e2e-" + randomHex()
	_, err := s.Client.CreateBucket(ctx, &s3.CreateBucketInput{Bucket: aws.String(name)})
	if err != nil {
		return "", fmt.Errorf("create bucket %s: %w", name, err)
	}
	return name, nil
}

// Bucket returns a handle for one bucket.
func (s *Storage) Bucket(name string) *Bucket {
	return &Bucket{client: s.Client, Name: name}
}

// Store returns the production S3 adapter for one bucket.
func (s *Storage) Store(bucket string) (definitions.ObjectStore, error) {
	return storageS3.NewStore(storageS3.Config{
		Name:            bucket,
		Bucket:          bucket,
		Region:          s.Region,
		Endpoint:        s.Endpoint,
		ForcePathStyle:  true,
		AccessKeyID:     s.AccessKey,
		SecretAccessKey: s.SecretKey,
	})
}

// TargetArgs holds the inputs for Target.
type TargetArgs struct {
	Name     string
	Role     constants.StorageRole
	Bucket   string
	Prefix   string
	Endpoint string
}

// Target builds one storage target pointing at this container.
func (s *Storage) Target(args TargetArgs) config.StorageTarget {
	endpoint := args.Endpoint
	if endpoint == "" {
		endpoint = s.Endpoint
	}
	return &config.S3Target{
		TargetMeta: config.TargetMeta{
			TargetName:     args.Name,
			TargetRole:     args.Role,
			TargetProvider: config.StorageProviderS3,
			TargetPrefix:   args.Prefix,
		},
		Bucket:          args.Bucket,
		Region:          s.Region,
		EndpointURL:     endpoint,
		ForcePathStyle:  true,
		AccessKeyID:     s.AccessKey,
		SecretAccessKey: s.SecretKey,
	}
}

// TargetsJSON serializes storage targets for the CLI environment.
func (s *Storage) TargetsJSON(targets ...config.StorageTarget) (string, error) {
	return marshalTargets(targets...)
}

// marshalTargets serializes storage targets for the CLI environment.
func marshalTargets(targets ...config.StorageTarget) (string, error) {
	payload := config.StorageTargets{
		Version: config.StorageTargetsVersion,
		Targets: targets,
	}
	data, err := json.Marshal(payload)
	if err != nil {
		return "", err
	}
	return string(data), nil
}

// PutObjectArgs holds the inputs for PutObject.
type PutObjectArgs struct {
	Key         string
	Data        []byte
	ContentType string
	Metadata    map[string]string
}

// PutObject uploads bytes to this bucket.
func (b *Bucket) PutObject(ctx context.Context, args PutObjectArgs) error {
	_, err := b.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket:        aws.String(b.Name),
		Key:           aws.String(args.Key),
		Body:          bytes.NewReader(args.Data),
		ContentLength: aws.Int64(int64(len(args.Data))),
		ContentType:   aws.String(args.ContentType),
		Metadata:      args.Metadata,
	})
	return err
}

// GetObjectArgs holds the inputs for GetObject.
type GetObjectArgs struct {
	Key string
}

// GetObject downloads one object.
func (b *Bucket) GetObject(ctx context.Context, args GetObjectArgs) ([]byte, error) {
	output, err := b.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(b.Name),
		Key:    aws.String(args.Key),
	})
	if err != nil {
		if isNotFound(err) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer output.Body.Close()
	return io.ReadAll(output.Body)
}

// StatObjectArgs holds the inputs for StatObject.
type StatObjectArgs struct {
	Key string
}

// StatObject returns the stored size of one object.
func (b *Bucket) StatObject(ctx context.Context, args StatObjectArgs) (int64, error) {
	output, err := b.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(b.Name),
		Key:    aws.String(args.Key),
	})
	if err != nil {
		if isNotFound(err) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return aws.ToInt64(output.ContentLength), nil
}

// DeleteObjectArgs holds the inputs for DeleteObject.
type DeleteObjectArgs struct {
	Key string
}

// DeleteObject removes one object.
func (b *Bucket) DeleteObject(ctx context.Context, args DeleteObjectArgs) error {
	_, err := b.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(b.Name),
		Key:    aws.String(args.Key),
	})
	return err
}

// CorruptObject flips one ciphertext byte in place.
func (b *Bucket) CorruptObject(ctx context.Context, args ObjectArgs) error {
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
func (b *Bucket) TruncateObject(ctx context.Context, args ObjectArgs) error {
	data, err := b.GetObject(ctx, GetObjectArgs{Key: args.Key})
	if err != nil {
		return err
	}
	if len(data) < 2 {
		return errors.New("cannot truncate an object shorter than two bytes")
	}
	return b.PutObject(ctx, PutObjectArgs{Key: args.Key, Data: data[:len(data)/2]})
}

// ObjectArgs identifies one object.
type ObjectArgs struct {
	Key string
}

// ObjectExists reports whether an object exists.
func (b *Bucket) ObjectExists(ctx context.Context, args ObjectArgs) (bool, error) {
	_, err := b.StatObject(ctx, StatObjectArgs{Key: args.Key})
	if err == nil {
		return true, nil
	}
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return false, err
}

func isNotFound(err error) bool {
	var responseError *smithyhttp.ResponseError
	if errors.As(err, &responseError) {
		return responseError.HTTPStatusCode() == http.StatusNotFound
	}
	return false
}
