//go:build e2e

package harness

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	storageSFTP "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/sftp"
	"github.com/pkg/sftp"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"golang.org/x/crypto/ssh"
)

const sftpImage = "lscr.io/linuxserver/openssh-server:latest@sha256:ae9a29b4d2cc60991396f770ada9b63bff70dbbdc270975db8abf0d319109dcf"

const (
	sftpUser          = "e2e_sftp"
	sftpPassword      = "e2e_sftp_password"
	sftpBasePath      = "/config/backups"
	sftpReadyAttempts = 10
	sftpReadyDelay    = 500 * time.Millisecond
)

// SFTPStorage holds one disposable OpenSSH container and its client credentials.
type SFTPStorage struct {
	Container  testcontainers.Container
	Host       string
	Port       int
	User       string
	Password   string
	PrivateKey string
	PublicKey  string
	HostKey    string
	KnownHosts string
	BasePath   string
	TempDir    string
}

// SFTPBucket is one directory tree in the disposable SFTP server.
type SFTPBucket struct {
	storage *SFTPStorage
	Name    string
}

func startSFTPStorage(ctx context.Context) (*SFTPStorage, error) {
	privateKey, publicKey, err := generateSFTPKey()
	if err != nil {
		return nil, err
	}

	request := testcontainers.ContainerRequest{
		Image:              sftpImage,
		ExposedPorts:       []string{"2222/tcp"},
		HostConfigModifier: loopbackHostConfig("2222/tcp"),
		Env: map[string]string{
			"PUID":            "1000",
			"PGID":            "1000",
			"TZ":              "UTC",
			"USER_NAME":       sftpUser,
			"PUBLIC_KEY":      strings.TrimSpace(string(publicKey)),
			"PASSWORD_ACCESS": "true",
			"USER_PASSWORD":   sftpPassword,
			"SUDO_ACCESS":     "false",
		},
		WaitingFor: wait.ForLog("sshd is listening on port 2222").
			WithStartupTimeout(2 * time.Minute),
	}

	sshServer, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: request,
		Started:          true,
	})
	if err != nil {
		return nil, err
	}

	host, err := sshServer.Host(ctx)
	if err != nil {
		_ = sshServer.Terminate(ctx)
		return nil, err
	}
	mappedPort, err := sshServer.MappedPort(ctx, "2222/tcp")
	if err != nil {
		_ = sshServer.Terminate(ctx)
		return nil, err
	}
	port, err := strconv.Atoi(mappedPort.Port())
	if err != nil {
		_ = sshServer.Terminate(ctx)
		return nil, fmt.Errorf("parse SFTP mapped port: %w", err)
	}

	hostKey, err := readSFTPHostKey(ctx, sshServer)
	if err != nil {
		_ = sshServer.Terminate(ctx)
		return nil, err
	}

	tempDir, err := os.MkdirTemp("", "postgres-backups-sftp-*")
	if err != nil {
		_ = sshServer.Terminate(ctx)
		return nil, fmt.Errorf("create SFTP temp directory: %w", err)
	}

	knownHosts := path.Join(tempDir, "known_hosts")
	knownHostsLine := fmt.Sprintf("[%s]:%d %s\n", host, port, hostKey)
	if err := os.WriteFile(knownHosts, []byte(knownHostsLine), 0o600); err != nil {
		_ = sshServer.Terminate(ctx)
		_ = os.RemoveAll(tempDir)
		return nil, fmt.Errorf("write SFTP known_hosts: %w", err)
	}

	storage := &SFTPStorage{
		Container:  sshServer,
		Host:       host,
		Port:       port,
		User:       sftpUser,
		Password:   sftpPassword,
		PrivateKey: string(privateKey),
		PublicKey:  strings.TrimSpace(string(publicKey)),
		HostKey:    hostKey,
		KnownHosts: knownHosts,
		BasePath:   sftpBasePath,
		TempDir:    tempDir,
	}
	if err := storage.ensureBasePath(ctx); err != nil {
		storage.Close(ctx)
		return nil, err
	}

	return storage, nil
}

// Close terminates the container and removes temporary files.
func (s *SFTPStorage) Close(ctx context.Context) {
	if s == nil {
		return
	}
	if s.Container != nil {
		_ = s.Container.Terminate(ctx)
	}
	if s.TempDir != "" {
		_ = os.RemoveAll(s.TempDir)
	}
}

// CreateBucket creates a randomly named remote directory.
func (s *SFTPStorage) CreateBucket(ctx context.Context) (string, error) {
	name := "e2e-" + randomHex()
	connection, err := s.dial(ctx)
	if err != nil {
		return "", err
	}
	defer connection.Close()

	if err := connection.client.MkdirAll(path.Join(s.BasePath, name)); err != nil {
		return "", fmt.Errorf("create SFTP directory %s: %w", name, err)
	}
	return name, nil
}

// Bucket returns a handle for one remote directory.
func (s *SFTPStorage) Bucket(name string) *SFTPBucket {
	return &SFTPBucket{storage: s, Name: name}
}

// CreateSymlinkArgs identifies one remote symlink and its target.
type CreateSymlinkArgs struct {
	Bucket string
	Target string
	Link   string
}

// CreateSymlink creates a symlink inside one bucket that points at target.
func (s *SFTPStorage) CreateSymlink(ctx context.Context, args CreateSymlinkArgs) error {
	connection, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer connection.Close()

	target := path.Join(s.BasePath, args.Bucket, args.Target)
	link := path.Join(s.BasePath, args.Bucket, args.Link)
	if err := connection.client.Symlink(target, link); err != nil {
		return fmt.Errorf("create SFTP symlink %s: %w", args.Link, err)
	}
	return nil
}

// Store returns the production SFTP adapter using host-key verification.
func (s *SFTPStorage) Store(ctx context.Context, bucket string) (*storageSFTP.Store, error) {
	return s.store(ctx, sftpStoreArgs{
		Bucket:  bucket,
		HostKey: s.HostKey,
	})
}

// KnownHostsStore returns the production SFTP adapter using known_hosts.
func (s *SFTPStorage) KnownHostsStore(ctx context.Context, bucket string) (*storageSFTP.Store, error) {
	return s.store(ctx, sftpStoreArgs{
		Bucket:     bucket,
		KnownHosts: s.KnownHosts,
	})
}

// PasswordStore returns the production SFTP adapter using password auth.
func (s *SFTPStorage) PasswordStore(ctx context.Context, bucket string) (*storageSFTP.Store, error) {
	return s.store(ctx, sftpStoreArgs{
		Bucket:   bucket,
		Password: s.Password,
		HostKey:  s.HostKey,
	})
}

// StoreWithHostKeyArgs identifies the bucket and host key for a store.
type StoreWithHostKeyArgs struct {
	Bucket  string
	HostKey string
}

// StoreWithHostKey returns the production SFTP adapter with a caller-provided host key.
func (s *SFTPStorage) StoreWithHostKey(ctx context.Context, args StoreWithHostKeyArgs) (*storageSFTP.Store, error) {
	return s.store(ctx, sftpStoreArgs{
		Bucket:  args.Bucket,
		HostKey: args.HostKey,
	})
}

// Target builds one storage target pointing at a remote directory.
func (s *SFTPStorage) Target(args TargetArgs) config.StorageTarget {
	return &config.SFTPTarget{
		TargetMeta: config.TargetMeta{
			TargetName:     args.Name,
			TargetRole:     args.Role,
			TargetProvider: config.StorageProviderSFTP,
			TargetPrefix:   args.Prefix,
		},
		Host:       s.Host,
		Port:       s.Port,
		User:       s.User,
		BasePath:   path.Join(s.BasePath, args.Bucket),
		PrivateKey: s.PrivateKey,
		HostKey:    s.HostKey,
	}
}

// KnownHostsTarget builds one storage target using known_hosts verification.
func (s *SFTPStorage) KnownHostsTarget(args TargetArgs) config.StorageTarget {
	return &config.SFTPTarget{
		TargetMeta: config.TargetMeta{
			TargetName:     args.Name,
			TargetRole:     args.Role,
			TargetProvider: config.StorageProviderSFTP,
			TargetPrefix:   args.Prefix,
		},
		Host:       s.Host,
		Port:       s.Port,
		User:       s.User,
		BasePath:   path.Join(s.BasePath, args.Bucket),
		PrivateKey: s.PrivateKey,
		KnownHosts: s.KnownHosts,
	}
}

// PasswordTarget builds one storage target using password auth.
func (s *SFTPStorage) PasswordTarget(args TargetArgs) config.StorageTarget {
	return &config.SFTPTarget{
		TargetMeta: config.TargetMeta{
			TargetName:     args.Name,
			TargetRole:     args.Role,
			TargetProvider: config.StorageProviderSFTP,
			TargetPrefix:   args.Prefix,
		},
		Host:     s.Host,
		Port:     s.Port,
		User:     s.User,
		BasePath: path.Join(s.BasePath, args.Bucket),
		Password: s.Password,
		HostKey:  s.HostKey,
	}
}

// TargetsJSON serializes storage targets for the CLI environment.
func (s *SFTPStorage) TargetsJSON(targets ...config.StorageTarget) (string, error) {
	return marshalTargets(targets...)
}

// TargetProvider reports the provider used by this backend.
func (s *SFTPStorage) TargetProvider() config.StorageProvider {
	return config.StorageProviderSFTP
}

// Env returns the environment required by the CLI to reach the server.
func (s *SFTPStorage) Env() map[string]string {
	return nil
}

// PutObject uploads bytes to this directory.
func (b *SFTPBucket) PutObject(ctx context.Context, args PutObjectArgs) error {
	store, err := b.storage.Store(ctx, b.Name)
	if err != nil {
		return err
	}
	defer store.Close()

	_, err = store.Put(ctx, definitions.PutRequest{
		Key:         args.Key,
		Body:        bytes.NewReader(args.Data),
		ContentType: args.ContentType,
		Metadata:    args.Metadata,
	})
	return err
}

// GetObject downloads one object.
func (b *SFTPBucket) GetObject(ctx context.Context, args GetObjectArgs) ([]byte, error) {
	store, err := b.storage.Store(ctx, b.Name)
	if err != nil {
		return nil, err
	}
	defer store.Close()

	result, err := store.Get(ctx, definitions.GetRequest{Key: args.Key})
	if err != nil {
		if errors.Is(err, sharedErrors.ErrObjectNotFound) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	defer result.Body.Close()

	return io.ReadAll(result.Body)
}

// StatObject returns the stored size of one object.
func (b *SFTPBucket) StatObject(ctx context.Context, args StatObjectArgs) (int64, error) {
	store, err := b.storage.Store(ctx, b.Name)
	if err != nil {
		return 0, err
	}
	defer store.Close()

	result, err := store.Stat(ctx, definitions.StatRequest{Key: args.Key})
	if err != nil {
		if errors.Is(err, sharedErrors.ErrObjectNotFound) {
			return 0, ErrNotFound
		}
		return 0, err
	}
	return result.Size, nil
}

// DeleteObject removes one object.
func (b *SFTPBucket) DeleteObject(ctx context.Context, args DeleteObjectArgs) error {
	store, err := b.storage.Store(ctx, b.Name)
	if err != nil {
		return err
	}
	defer store.Close()

	return store.Delete(ctx, definitions.DeleteRequest{Key: args.Key})
}

// CorruptObject flips one ciphertext byte in place.
func (b *SFTPBucket) CorruptObject(ctx context.Context, args ObjectArgs) error {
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
func (b *SFTPBucket) TruncateObject(ctx context.Context, args ObjectArgs) error {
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
func (b *SFTPBucket) ObjectExists(ctx context.Context, args ObjectArgs) (bool, error) {
	_, err := b.StatObject(ctx, StatObjectArgs{Key: args.Key})
	if err == nil {
		return true, nil
	}
	if errors.Is(err, ErrNotFound) {
		return false, nil
	}
	return false, err
}

func (s *SFTPStorage) store(ctx context.Context, args sftpStoreArgs) (*storageSFTP.Store, error) {
	privateKey := s.PrivateKey
	if args.Password != "" {
		privateKey = ""
	}
	return storageSFTP.NewStore(ctx, storageSFTP.Config{
		Name:       args.Bucket,
		Host:       s.Host,
		Port:       s.Port,
		User:       s.User,
		BasePath:   path.Join(s.BasePath, args.Bucket),
		Password:   args.Password,
		PrivateKey: privateKey,
		KnownHosts: args.KnownHosts,
		HostKey:    args.HostKey,
	})
}

type sftpStoreArgs struct {
	Bucket     string
	Password   string
	KnownHosts string
	HostKey    string
}

type sftpConnection struct {
	client *sftp.Client
	ssh    *ssh.Client
}

func (c *sftpConnection) Close() {
	if c.client != nil {
		_ = c.client.Close()
	}
	if c.ssh != nil {
		_ = c.ssh.Close()
	}
}

func (s *SFTPStorage) ensureBasePath(ctx context.Context) error {
	var lastErr error
	for attempt := 0; attempt < sftpReadyAttempts; attempt++ {
		if attempt > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(sftpReadyDelay):
			}
		}
		lastErr = s.ensureBasePathOnce(ctx)
		if lastErr == nil {
			return nil
		}
	}

	return fmt.Errorf("create SFTP base path: %w", lastErr)
}

func (s *SFTPStorage) ensureBasePathOnce(ctx context.Context) error {
	connection, err := s.dial(ctx)
	if err != nil {
		return err
	}
	defer connection.Close()

	return connection.client.MkdirAll(s.BasePath)
}

func (s *SFTPStorage) dial(ctx context.Context) (*sftpConnection, error) {
	signer, err := ssh.ParsePrivateKey([]byte(s.PrivateKey))
	if err != nil {
		return nil, fmt.Errorf("parse SFTP private key: %w", err)
	}
	hostKey, _, _, _, err := ssh.ParseAuthorizedKey([]byte(s.HostKey))
	if err != nil {
		return nil, fmt.Errorf("parse SFTP host key: %w", err)
	}

	address := net.JoinHostPort(s.Host, strconv.Itoa(s.Port))
	dialer := net.Dialer{Timeout: 10 * time.Second}
	rawConnection, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, err
	}
	_ = rawConnection.SetDeadline(time.Now().Add(30 * time.Second))

	clientConnection, channels, requests, err := ssh.NewClientConn(rawConnection, address, &ssh.ClientConfig{
		User:              s.User,
		Auth:              []ssh.AuthMethod{ssh.PublicKeys(signer)},
		HostKeyCallback:   ssh.FixedHostKey(hostKey),
		HostKeyAlgorithms: []string{ssh.KeyAlgoED25519},
		Timeout:           10 * time.Second,
	})
	if err != nil {
		_ = rawConnection.Close()
		return nil, err
	}
	_ = rawConnection.SetDeadline(time.Time{})

	sshClient := ssh.NewClient(clientConnection, channels, requests)
	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		_ = sshClient.Close()
		return nil, err
	}
	return &sftpConnection{client: sftpClient, ssh: sshClient}, nil
}

func generateSFTPKey() ([]byte, []byte, error) {
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, nil, fmt.Errorf("generate SFTP key: %w", err)
	}
	block, err := ssh.MarshalPrivateKey(privateKey, "")
	if err != nil {
		return nil, nil, fmt.Errorf("marshal SFTP private key: %w", err)
	}
	sshPublicKey, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		return nil, nil, fmt.Errorf("build SFTP public key: %w", err)
	}
	return pem.EncodeToMemory(block), ssh.MarshalAuthorizedKey(sshPublicKey), nil
}

func readSFTPHostKey(ctx context.Context, container testcontainers.Container) (string, error) {
	const hostKeyPath = "/config/ssh_host_keys/ssh_host_ed25519_key.pub"

	reader, err := container.CopyFileFromContainer(ctx, hostKeyPath)
	if err == nil {
		defer reader.Close()
		data, readErr := io.ReadAll(reader)
		if readErr == nil {
			return strings.TrimSpace(string(data)), nil
		}
	}

	_, output, execErr := container.Exec(ctx, []string{"cat", hostKeyPath})
	if execErr != nil {
		return "", fmt.Errorf("read SFTP host key: %w", execErr)
	}
	data, readErr := io.ReadAll(output)
	if readErr != nil {
		return "", fmt.Errorf("read SFTP host key output: %w", readErr)
	}
	return strings.TrimSpace(string(data)), nil
}
