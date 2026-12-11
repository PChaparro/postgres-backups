// Package sftp implements object storage over SFTP.
package sftp

import (
	"container/heap"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"

	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/objectstorecommon"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/sensitivefile"
	"github.com/pkg/sftp"
	"golang.org/x/crypto/ssh"
	"golang.org/x/crypto/ssh/knownhosts"
)

const (
	maxListPageSize       = 10000
	maxListEntries        = 100000
	maxListDepth          = 32
	maxDirectoryEntries   = 10000
	tempFilePrefix        = ".postgres-backups-tmp-"
	defaultSFTPPort       = 22
	sftpConnectionTimeout = 30
)

var errorSanitizer = objectstorecommon.ErrorSanitizer{
	Provider: "sftp",
	Code:     sftpErrorCode,
}

// Config configures an SFTP object store.
type Config struct {
	Name                 string
	Host                 string
	Port                 int
	User                 string
	BasePath             string
	Password             string
	PrivateKey           string
	PrivateKeyFile       string
	PrivateKeyPassphrase string
	KnownHosts           string
	HostKey              string
}

// Store stores objects on an SFTP server.
type Store struct {
	client     *sftp.Client
	sshClient  *ssh.Client
	basePath   string
	done       chan struct{}
	closeOnce  sync.Once
	closeError error
}

// NewStore validates the configuration and opens an SFTP connection.
func NewStore(ctx context.Context, config Config) (*Store, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := validateConfig(config); err != nil {
		return nil, err
	}

	auth, err := authMethod(config)
	if err != nil {
		return nil, err
	}
	hostKey, err := buildHostKeyVerifier(config)
	if err != nil {
		return nil, err
	}

	port := config.Port
	if port == 0 {
		port = defaultSFTPPort
	}
	address := net.JoinHostPort(strings.TrimSpace(config.Host), strconv.Itoa(port))

	clientConfig := &ssh.ClientConfig{
		User:              strings.TrimSpace(config.User),
		Auth:              []ssh.AuthMethod{auth},
		HostKeyCallback:   hostKey.callback,
		HostKeyAlgorithms: hostKey.algorithms,
	}

	connection, err := (&net.Dialer{}).DialContext(ctx, "tcp", address)
	if err != nil {
		return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "connect",
			Subject:   "server",
			Err:       err,
		})
	}
	if err := connection.SetDeadline(time.Now().Add(sftpConnectionTimeout * time.Second)); err != nil {
		_ = connection.Close()

		return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "connect",
			Subject:   "server",
			Err:       err,
		})
	}

	handshakeDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			_ = connection.Close()
		case <-handshakeDone:
		}
	}()

	sshConnection, channels, requests, err := ssh.NewClientConn(connection, address, clientConfig)
	close(handshakeDone)
	if err != nil {
		_ = connection.Close()

		return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "handshake",
			Subject:   "server",
			Err:       err,
		})
	}
	if err := connection.SetDeadline(time.Time{}); err != nil {
		_ = sshConnection.Close()

		return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "connect",
			Subject:   "server",
			Err:       err,
		})
	}

	sshClient := ssh.NewClient(sshConnection, channels, requests)
	initDone := make(chan struct{})
	defer close(initDone)
	go func() {
		select {
		case <-ctx.Done():
			_ = sshClient.Close()
		case <-initDone:
		}
	}()

	sftpClient, err := sftp.NewClient(sshClient)
	if err != nil {
		_ = sshClient.Close()

		return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "connect",
			Subject:   "server",
			Err:       err,
		})
	}

	lookupPath := strings.TrimSpace(config.BasePath)
	if lookupPath == "" {
		lookupPath = "."
	}
	basePath, err := sftpClient.RealPath(lookupPath)
	if err != nil {
		_ = sftpClient.Close()
		_ = sshClient.Close()

		return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "resolve base path",
			Subject:   "server",
			Err:       err,
		})
	}
	basePath = path.Clean(basePath)
	info, err := sftpClient.Lstat(basePath)
	if err != nil {
		_ = sftpClient.Close()
		_ = sshClient.Close()

		return nil, errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
			Operation: "resolve base path",
			Subject:   "server",
			Err:       err,
		})
	}
	if !info.IsDir() {
		_ = sftpClient.Close()
		_ = sshClient.Close()

		return nil, fmt.Errorf("sftp: base path is not a directory")
	}

	store := &Store{
		client:    sftpClient,
		sshClient: sshClient,
		basePath:  basePath,
		done:      make(chan struct{}),
	}
	go store.watchContext(ctx)

	return store, nil
}

// Close closes the SFTP and SSH connections.
func (store *Store) Close() error {
	store.closeOnce.Do(func() {
		close(store.done)
		if store.client != nil {
			if err := store.client.Close(); err != nil {
				store.closeError = store.sanitize(sanitizeArgs{
					Operation: "close",
					Subject:   "connection",
					Err:       err,
				})
			}
		}
		if store.sshClient != nil {
			if err := store.sshClient.Close(); err != nil && store.closeError == nil {
				store.closeError = store.sanitize(sanitizeArgs{
					Operation: "close",
					Subject:   "connection",
					Err:       err,
				})
			}
		}
	})

	return store.closeError
}

// Put uploads one object using a temporary file and a sync before rename.
func (store *Store) Put(ctx context.Context, request sharedDefinitions.PutRequest) (sharedDefinitions.PutResult, error) {
	if err := store.checkContext(ctx); err != nil {
		return sharedDefinitions.PutResult{}, err
	}
	if request.Body == nil {
		return sharedDefinitions.PutResult{}, fmt.Errorf("sftp: upload %q failed: body is required", request.Key)
	}

	remotePath, err := store.remotePath(request.Key)
	if err != nil {
		return sharedDefinitions.PutResult{}, err
	}
	parent := path.Dir(remotePath)
	if err := store.ensureParent(ensureParentArgs{
		Context:    ctx,
		RemotePath: remotePath,
		Create:     true,
	}); err != nil {
		return sharedDefinitions.PutResult{}, store.sanitize(sanitizeArgs{
			Operation: "create directory",
			Subject:   request.Key,
			Err:       err,
		})
	}

	if info, statErr := store.client.Lstat(remotePath); statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
			return sharedDefinitions.PutResult{}, fmt.Errorf("sftp: upload %q failed: target is not a regular file", request.Key)
		}
	} else if !isNotFound(statErr) {
		return sharedDefinitions.PutResult{}, store.sanitize(sanitizeArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       statErr,
		})
	}

	suffix, err := randomSuffix()
	if err != nil {
		return sharedDefinitions.PutResult{}, fmt.Errorf("sftp: upload %q failed: cannot create temporary name", request.Key)
	}
	tempPath := path.Join(parent, tempFilePrefix+suffix)

	file, err := store.client.OpenFile(tempPath, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return sharedDefinitions.PutResult{}, store.sanitize(sanitizeArgs{
			Operation: "create temporary object",
			Subject:   request.Key,
			Err:       err,
		})
	}
	closed := false
	renamed := false
	defer func() {
		if !closed {
			_ = file.Close()
		}
		if !renamed {
			_ = store.client.Remove(tempPath)
		}
	}()

	counter := objectstorecommon.NewCountingReader(ctx, request.Body)
	if _, err := io.Copy(file, counter); err != nil {
		return sharedDefinitions.PutResult{}, store.sanitize(sanitizeArgs{
			Operation: "upload",
			Subject:   request.Key,
			Err:       err,
		})
	}
	if err := file.Sync(); err != nil {
		return sharedDefinitions.PutResult{}, store.sanitize(sanitizeArgs{
			Operation: "sync",
			Subject:   request.Key,
			Err:       err,
		})
	}
	if err := file.Close(); err != nil {
		return sharedDefinitions.PutResult{}, store.sanitize(sanitizeArgs{
			Operation: "close",
			Subject:   request.Key,
			Err:       err,
		})
	}
	closed = true

	if err := store.checkContext(ctx); err != nil {
		return sharedDefinitions.PutResult{}, err
	}
	if err := store.rename(renameArgs{
		TempPath:   tempPath,
		RemotePath: remotePath,
	}); err != nil {
		return sharedDefinitions.PutResult{}, store.sanitize(sanitizeArgs{
			Operation: "rename",
			Subject:   request.Key,
			Err:       err,
		})
	}
	renamed = true

	return sharedDefinitions.PutResult{Size: counter.Count()}, nil
}

// Get downloads one regular file.
func (store *Store) Get(ctx context.Context, request sharedDefinitions.GetRequest) (sharedDefinitions.GetResult, error) {
	if err := store.checkContext(ctx); err != nil {
		return sharedDefinitions.GetResult{}, err
	}

	remotePath, err := store.remotePath(request.Key)
	if err != nil {
		return sharedDefinitions.GetResult{}, err
	}
	if err := store.ensureParent(ensureParentArgs{
		Context:    ctx,
		RemotePath: remotePath,
	}); err != nil {
		if errors.Is(err, sharedErrors.ErrObjectNotFound) {
			return sharedDefinitions.GetResult{}, sharedErrors.ErrObjectNotFound
		}

		return sharedDefinitions.GetResult{}, store.sanitize(sanitizeArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}
	info, err := store.client.Lstat(remotePath)
	if err != nil {
		if isNotFound(err) {
			return sharedDefinitions.GetResult{}, sharedErrors.ErrObjectNotFound
		}

		return sharedDefinitions.GetResult{}, store.sanitize(sanitizeArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}
	if !info.Mode().IsRegular() {
		return sharedDefinitions.GetResult{}, fmt.Errorf("sftp: download %q failed: object is not a regular file", request.Key)
	}

	file, err := store.client.Open(remotePath)
	if err != nil {
		if isNotFound(err) {
			return sharedDefinitions.GetResult{}, sharedErrors.ErrObjectNotFound
		}

		return sharedDefinitions.GetResult{}, store.sanitize(sanitizeArgs{
			Operation: "open",
			Subject:   request.Key,
			Err:       err,
		})
	}
	openedInfo, err := file.Stat()
	if err != nil {
		_ = file.Close()

		return sharedDefinitions.GetResult{}, store.sanitize(sanitizeArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}
	if !openedInfo.Mode().IsRegular() {
		_ = file.Close()

		return sharedDefinitions.GetResult{}, fmt.Errorf("sftp: download %q failed: object is not a regular file", request.Key)
	}

	body := objectstorecommon.NewSanitizedBody(objectstorecommon.SanitizedBodyArgs{
		Body:      file,
		Key:       request.Key,
		Sanitizer: errorSanitizer,
	})

	return sharedDefinitions.GetResult{
		Body: &contextBody{ctx: ctx, body: body},
		Size: openedInfo.Size(),
	}, nil
}

// Stat reports the size of one regular file.
func (store *Store) Stat(ctx context.Context, request sharedDefinitions.StatRequest) (sharedDefinitions.StatResult, error) {
	if err := store.checkContext(ctx); err != nil {
		return sharedDefinitions.StatResult{}, err
	}

	remotePath, err := store.remotePath(request.Key)
	if err != nil {
		return sharedDefinitions.StatResult{}, err
	}
	if err := store.ensureParent(ensureParentArgs{
		Context:    ctx,
		RemotePath: remotePath,
	}); err != nil {
		if errors.Is(err, sharedErrors.ErrObjectNotFound) {
			return sharedDefinitions.StatResult{}, sharedErrors.ErrObjectNotFound
		}

		return sharedDefinitions.StatResult{}, store.sanitize(sanitizeArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}
	info, err := store.client.Lstat(remotePath)
	if err != nil {
		if isNotFound(err) {
			return sharedDefinitions.StatResult{}, sharedErrors.ErrObjectNotFound
		}

		return sharedDefinitions.StatResult{}, store.sanitize(sanitizeArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}
	if !info.Mode().IsRegular() {
		return sharedDefinitions.StatResult{}, fmt.Errorf("sftp: stat %q failed: object is not a regular file", request.Key)
	}

	return sharedDefinitions.StatResult{Size: info.Size()}, nil
}

// List returns one page of regular files whose keys start with the literal
// prefix, in global lexicographic order.
func (store *Store) List(ctx context.Context, request sharedDefinitions.ListRequest) (sharedDefinitions.ListResult, error) {
	if err := store.checkContext(ctx); err != nil {
		return sharedDefinitions.ListResult{}, err
	}

	maxKeys := int(request.MaxKeys)
	if maxKeys <= 0 {
		maxKeys = objectstorecommon.DefaultPageSize
	}
	if maxKeys > maxListPageSize {
		return sharedDefinitions.ListResult{}, fmt.Errorf("sftp: list failed: max keys exceeds %d", maxListPageSize)
	}
	if err := validateListPrefix(request.Prefix); err != nil {
		return sharedDefinitions.ListResult{}, fmt.Errorf("sftp: list failed: invalid prefix: %w", err)
	}

	startAfter := request.Token
	if startAfter == "" {
		startAfter = request.StartAfter
	}
	if startAfter != "" {
		if _, err := store.remotePath(startAfter); err != nil {
			return sharedDefinitions.ListResult{}, fmt.Errorf("sftp: list failed: invalid start after: %w", err)
		}
	}

	info, err := store.client.Lstat(store.basePath)
	if err != nil {
		if isNotFound(err) {
			return sharedDefinitions.ListResult{}, nil
		}

		return sharedDefinitions.ListResult{}, store.sanitize(sanitizeArgs{
			Operation: "list",
			Subject:   request.Prefix,
			Err:       err,
		})
	}
	if !info.IsDir() {
		return sharedDefinitions.ListResult{}, fmt.Errorf("sftp: list %q failed: base path is not a directory", request.Prefix)
	}

	collector := &listCollector{
		maxKeys:    maxKeys,
		prefix:     request.Prefix,
		startAfter: startAfter,
	}
	entries := &listEntryHeap{}
	budget := &listBudget{}
	if err := store.readListDir(listReadDirArgs{
		Context:    ctx,
		RemotePath: store.basePath,
		KeyPrefix:  "",
		Depth:      0,
		Budget:     budget,
		Entries:    entries,
	}); err != nil {
		return sharedDefinitions.ListResult{}, err
	}

	for entries.Len() > 0 {
		if err := store.checkContext(ctx); err != nil {
			return sharedDefinitions.ListResult{}, err
		}
		entry := heap.Pop(entries).(listEntry)
		if entry.Directory {
			if !listDirectoryMatchesPrefix(entry.Key, request.Prefix) {
				continue
			}
			if err := store.readListDir(listReadDirArgs{
				Context:    ctx,
				RemotePath: entry.RemotePath,
				KeyPrefix:  entry.Key,
				Depth:      entry.Depth + 1,
				Budget:     budget,
				Entries:    entries,
			}); err != nil {
				return sharedDefinitions.ListResult{}, err
			}
			continue
		}
		if collector.add(listCollectorAddArgs{
			Key:  entry.Key,
			Size: entry.Size,
		}) {
			break
		}
	}

	return collector.result(), nil
}

// Delete removes one regular file and cleans empty run directories.
func (store *Store) Delete(ctx context.Context, request sharedDefinitions.DeleteRequest) error {
	if err := store.checkContext(ctx); err != nil {
		return err
	}

	remotePath, err := store.remotePath(request.Key)
	if err != nil {
		return err
	}
	if err := store.ensureParent(ensureParentArgs{
		Context:    ctx,
		RemotePath: remotePath,
	}); err != nil {
		if errors.Is(err, sharedErrors.ErrObjectNotFound) {
			return nil
		}

		return store.sanitize(sanitizeArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}
	info, err := store.client.Lstat(remotePath)
	if err != nil {
		if isNotFound(err) {
			return nil
		}

		return store.sanitize(sanitizeArgs{
			Operation: "stat",
			Subject:   request.Key,
			Err:       err,
		})
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("sftp: delete %q failed: object is not a regular file", request.Key)
	}
	if err := store.client.Remove(remotePath); err != nil {
		if isNotFound(err) {
			return nil
		}

		return store.sanitize(sanitizeArgs{
			Operation: "delete",
			Subject:   request.Key,
			Err:       err,
		})
	}
	store.removeEmptyParents(remotePath)

	return nil
}

// listEntry is one file or directory discovered during listing.
type listEntry struct {
	Key        string
	RemotePath string
	Size       int64
	Directory  bool
	Depth      int
}

// listEntryHeap orders discovered entries by their full object key.
type listEntryHeap []listEntry

// Len implements heap.Interface.
func (entries listEntryHeap) Len() int { return len(entries) }

// Less implements heap.Interface.
func (entries listEntryHeap) Less(left, right int) bool {
	return entries[left].Key < entries[right].Key
}

// Swap implements heap.Interface.
func (entries listEntryHeap) Swap(left, right int) {
	entries[left], entries[right] = entries[right], entries[left]
}

// Push implements heap.Interface.
func (entries *listEntryHeap) Push(value any) {
	*entries = append(*entries, value.(listEntry))
}

// Pop implements heap.Interface.
func (entries *listEntryHeap) Pop() any {
	old := *entries
	last := len(old) - 1
	value := old[last]
	*entries = old[:last]

	return value
}

// listBudget tracks the global traversal budget for one list operation.
type listBudget struct {
	Entries int
}

// listReadDirArgs holds the inputs for readListDir.
type listReadDirArgs struct {
	Context    context.Context
	RemotePath string
	KeyPrefix  string
	Depth      int
	Budget     *listBudget
	Entries    *listEntryHeap
}

// readListDir reads one directory and pushes its entries into the heap.
func (store *Store) readListDir(args listReadDirArgs) error {
	if err := store.checkContext(args.Context); err != nil {
		return err
	}
	if args.Depth > maxListDepth {
		return fmt.Errorf("sftp: list failed: directory depth exceeds %d", maxListDepth)
	}

	entries, err := store.client.ReadDirContext(args.Context, args.RemotePath)
	if err != nil {
		if isNotFound(err) {
			return nil
		}

		return store.sanitize(sanitizeArgs{
			Operation: "list",
			Subject:   args.KeyPrefix,
			Err:       err,
		})
	}
	if len(entries) > maxDirectoryEntries {
		return fmt.Errorf("sftp: list %q failed: directory contains more than %d entries", args.KeyPrefix, maxDirectoryEntries)
	}

	for _, entry := range entries {
		if err := store.checkContext(args.Context); err != nil {
			return err
		}
		args.Budget.Entries++
		if args.Budget.Entries > maxListEntries {
			return fmt.Errorf("sftp: list failed: traversal exceeds %d entries", maxListEntries)
		}

		name := entry.Name()
		if name == "." || name == ".." || strings.HasPrefix(name, tempFilePrefix) {
			continue
		}
		mode := entry.Mode()
		if mode&os.ModeSymlink != 0 {
			continue
		}

		key := path.Join(args.KeyPrefix, name)
		switch {
		case mode.IsDir():
			heap.Push(args.Entries, listEntry{
				Key:        key,
				RemotePath: path.Join(args.RemotePath, name),
				Directory:  true,
				Depth:      args.Depth,
			})
		case mode.IsRegular():
			heap.Push(args.Entries, listEntry{
				Key:   key,
				Size:  entry.Size(),
				Depth: args.Depth,
			})
		}
	}

	return nil
}

// listDirectoryMatchesPrefix reports whether a directory can contain keys with
// the literal prefix.
func listDirectoryMatchesPrefix(directory, prefix string) bool {
	if prefix == "" {
		return true
	}

	return strings.HasPrefix(directory, prefix) || strings.HasPrefix(prefix, directory)
}

// validateListPrefix validates a literal object-key prefix.
func validateListPrefix(prefix string) error {
	if prefix == "" {
		return nil
	}
	if strings.ContainsRune(prefix, 0) || strings.ContainsRune(prefix, '\\') {
		return fmt.Errorf("prefix contains an invalid character")
	}
	if strings.HasPrefix(prefix, "/") {
		return fmt.Errorf("prefix must be relative")
	}

	trimmed := strings.TrimSuffix(prefix, "/")
	if trimmed == "" {
		return nil
	}
	for _, segment := range strings.Split(trimmed, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return fmt.Errorf("prefix contains an invalid path segment")
		}
	}

	return nil
}

// remotePath resolves an object key below the configured base path.
func (store *Store) remotePath(key string) (string, error) {
	if key == "" {
		return "", fmt.Errorf("sftp: object key is required")
	}
	if strings.ContainsRune(key, 0) || strings.ContainsRune(key, '\\') {
		return "", fmt.Errorf("sftp: object key %q contains an invalid character", key)
	}
	if strings.HasPrefix(key, "/") {
		return "", fmt.Errorf("sftp: object key %q must be relative", key)
	}
	for _, segment := range strings.Split(key, "/") {
		if segment == "" || segment == "." || segment == ".." {
			return "", fmt.Errorf("sftp: object key %q contains an invalid path segment", key)
		}
	}

	remotePath := path.Join(store.basePath, key)
	basePath := path.Clean(store.basePath)
	if store.basePath == "" {
		if remotePath == ".." || strings.HasPrefix(remotePath, "../") {
			return "", fmt.Errorf("sftp: object key %q escapes the base path", key)
		}
	} else if remotePath == basePath || !withinBase(basePath, remotePath) {
		return "", fmt.Errorf("sftp: object key %q escapes the base path", key)
	}

	return remotePath, nil
}

// withinBase reports whether candidate is the base directory or one of its
// descendants.
func withinBase(base, candidate string) bool {
	base = path.Clean(base)
	candidate = path.Clean(candidate)
	if base == "/" {
		return strings.HasPrefix(candidate, "/")
	}

	return candidate == base || strings.HasPrefix(candidate, base+"/")
}

// ensureParentArgs holds the inputs for ensureParent.
type ensureParentArgs struct {
	Context    context.Context
	RemotePath string
	Create     bool
}

// ensureParent verifies every parent component below the base path and
// optionally creates missing directories one at a time.
func (store *Store) ensureParent(args ensureParentArgs) error {
	if err := store.checkContext(args.Context); err != nil {
		return err
	}
	parent := path.Dir(args.RemotePath)
	if !withinBase(store.basePath, parent) {
		return fmt.Errorf("sftp: path escapes the base path")
	}

	relative := strings.TrimPrefix(parent, store.basePath)
	relative = strings.TrimPrefix(relative, "/")
	if relative == "" {
		return nil
	}

	current := store.basePath
	for _, segment := range strings.Split(relative, "/") {
		if segment == "" {
			continue
		}
		current = path.Join(current, segment)
		info, err := store.client.Lstat(current)
		if err != nil {
			if !isNotFound(err) {
				return err
			}
			if !args.Create {
				return sharedErrors.ErrObjectNotFound
			}
			if err := store.client.Mkdir(current); err != nil {
				return err
			}
			info, err = store.client.Lstat(current)
			if err != nil {
				return err
			}
		}
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("sftp: path contains a symbolic link")
		}
		if !info.IsDir() {
			return fmt.Errorf("sftp: path component is not a directory")
		}
	}

	return nil
}

// keyFromRemote converts a remote path back to an object key.
func (store *Store) keyFromRemote(remotePath string) (string, error) {
	remotePath = path.Clean(remotePath)
	basePath := path.Clean(store.basePath)
	if basePath == "." || basePath == "" {
		if remotePath == "." || remotePath == ".." || strings.HasPrefix(remotePath, "../") || strings.HasPrefix(remotePath, "/") {
			return "", fmt.Errorf("sftp: listed path is outside the base path")
		}

		return remotePath, nil
	}
	if basePath == "/" {
		if remotePath == "/" || !strings.HasPrefix(remotePath, "/") {
			return "", fmt.Errorf("sftp: listed path is outside the base path")
		}

		return strings.TrimPrefix(remotePath, "/"), nil
	}

	if remotePath == basePath || !strings.HasPrefix(remotePath, basePath+"/") {
		return "", fmt.Errorf("sftp: listed path is outside the base path")
	}

	return strings.TrimPrefix(remotePath, basePath+"/"), nil
}

// renameArgs holds the inputs for rename.
type renameArgs struct {
	TempPath   string
	RemotePath string
}

// rename moves a temporary file to its final path.
func (store *Store) rename(args renameArgs) error {
	err := store.client.PosixRename(args.TempPath, args.RemotePath)
	if err == nil {
		return nil
	}
	if !hasSFTPCode(hasSFTPCodeArgs{
		Err:  err,
		Code: uint32(sftp.ErrSSHFxOpUnsupported),
	}) {
		return err
	}

	info, statErr := store.client.Lstat(args.RemotePath)
	if statErr == nil {
		if info.Mode()&os.ModeSymlink != 0 || info.IsDir() {
			return fmt.Errorf("target is not a regular file")
		}

		return fmt.Errorf("server does not support atomic rename and target already exists")
	}
	if !isNotFound(statErr) {
		return statErr
	}

	return store.client.Rename(args.TempPath, args.RemotePath)
}

// removeEmptyParents removes empty directories up to but not including the base
// path.
func (store *Store) removeEmptyParents(remotePath string) {
	basePath := store.basePath
	if basePath == "" {
		basePath = "."
	}
	for directory := path.Dir(remotePath); directory != basePath && directory != "." && directory != "/"; directory = path.Dir(directory) {
		if err := store.client.RemoveDirectory(directory); err != nil {
			return
		}
	}
}

// checkContext returns the first context cancellation.
func (store *Store) checkContext(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}

	return nil
}

// sanitizeArgs holds the inputs for sanitize.
type sanitizeArgs struct {
	Operation string
	Subject   string
	Err       error
}

// sanitize wraps an operation error without exposing connection details.
func (store *Store) sanitize(args sanitizeArgs) error {
	return errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
		Operation: args.Operation,
		Subject:   args.Subject,
		Err:       args.Err,
	})
}

// watchContext closes the connection when the command context is canceled.
func (store *Store) watchContext(ctx context.Context) {
	select {
	case <-ctx.Done():
		_ = store.Close()
	case <-store.done:
	}
}

// contextBody stops reads after the command context is canceled.
type contextBody struct {
	ctx  context.Context
	body io.ReadCloser
}

// Read reads from the wrapped body unless the context is done.
func (body *contextBody) Read(data []byte) (int, error) {
	if err := body.ctx.Err(); err != nil {
		return 0, err
	}

	return body.body.Read(data)
}

// Close closes the wrapped body.
func (body *contextBody) Close() error {
	return body.body.Close()
}

// listCollector collects one page of keys in lexicographic order.
type listCollector struct {
	maxKeys    int
	prefix     string
	startAfter string
	objects    []sharedDefinitions.ListedObject
	full       bool
}

// listCollectorAddArgs holds the inputs for listCollector.add.
type listCollectorAddArgs struct {
	Key  string
	Size int64
}

// add records one object and reports whether a further object exists.
func (collector *listCollector) add(args listCollectorAddArgs) bool {
	if !strings.HasPrefix(args.Key, collector.prefix) {
		return false
	}
	if collector.startAfter != "" && args.Key <= collector.startAfter {
		return false
	}
	if len(collector.objects) >= collector.maxKeys {
		collector.full = true

		return true
	}
	collector.objects = append(collector.objects, sharedDefinitions.ListedObject{
		Key:  args.Key,
		Size: args.Size,
	})

	return false
}

// result returns the collected page and the next token when more objects exist.
func (collector *listCollector) result() sharedDefinitions.ListResult {
	result := sharedDefinitions.ListResult{Objects: collector.objects}
	if collector.full && len(collector.objects) > 0 {
		result.NextToken = collector.objects[len(collector.objects)-1].Key
	}

	return result
}

// validateConfig checks the minimum adapter configuration.
func validateConfig(config Config) error {
	if strings.TrimSpace(config.Host) == "" {
		return fmt.Errorf("sftp: host is required")
	}
	port := config.Port
	if port == 0 {
		port = defaultSFTPPort
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("sftp: port must be between 1 and 65535")
	}
	if strings.TrimSpace(config.User) == "" {
		return fmt.Errorf("sftp: user is required")
	}
	if _, err := normalizeBasePathE(config.BasePath); err != nil {
		return err
	}

	authModes := 0
	if config.Password != "" {
		authModes++
	}
	if config.PrivateKey != "" {
		authModes++
	}
	if config.PrivateKeyFile != "" {
		authModes++
	}
	if authModes != 1 {
		return fmt.Errorf("sftp: exactly one of password, private_key, or private_key_file is required")
	}
	if config.PrivateKeyPassphrase != "" && config.Password != "" {
		return fmt.Errorf("sftp: private_key_passphrase requires a private key")
	}

	hostKeyModes := 0
	if config.KnownHosts != "" {
		hostKeyModes++
	}
	if config.HostKey != "" {
		hostKeyModes++
	}
	if hostKeyModes != 1 {
		return fmt.Errorf("sftp: exactly one of known_hosts or host_key is required")
	}

	return nil
}

// normalizeBasePath returns a cleaned base path.
func normalizeBasePath(basePath string) string {
	cleaned, err := normalizeBasePathE(basePath)
	if err != nil {
		return ""
	}

	return cleaned
}

// normalizeBasePathE validates and cleans a base path.
func normalizeBasePathE(basePath string) (string, error) {
	basePath = strings.TrimSpace(basePath)
	if basePath == "" {
		return "", nil
	}
	if strings.ContainsRune(basePath, 0) || strings.ContainsRune(basePath, '\\') {
		return "", fmt.Errorf("sftp: base path contains an invalid character")
	}
	for _, segment := range strings.Split(basePath, "/") {
		if segment == ".." {
			return "", fmt.Errorf("sftp: base path must not contain parent-directory segments")
		}
	}
	cleaned := path.Clean(basePath)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("sftp: base path escapes the configured directory")
	}
	if cleaned == "." {
		return "", nil
	}

	return cleaned, nil
}

// authMethod builds the configured SSH authentication method.
func authMethod(config Config) (ssh.AuthMethod, error) {
	if config.Password != "" {
		return ssh.Password(config.Password), nil
	}

	key := []byte(config.PrivateKey)
	if config.PrivateKeyFile != "" {
		data, err := readSensitiveFile(config.PrivateKeyFile)
		if err != nil {
			return nil, fmt.Errorf("sftp: private_key_file is not usable")
		}
		key = data
	}

	var (
		signer ssh.Signer
		err    error
	)
	if config.PrivateKeyPassphrase != "" {
		signer, err = ssh.ParsePrivateKeyWithPassphrase(key, []byte(config.PrivateKeyPassphrase))
	} else {
		signer, err = ssh.ParsePrivateKey(key)
	}
	if err != nil {
		return nil, fmt.Errorf("sftp: private key is invalid")
	}

	return ssh.PublicKeys(signer), nil
}

// hostKeyVerifier holds the configured host key callback and the algorithms
// that can satisfy it.
type hostKeyVerifier struct {
	callback   ssh.HostKeyCallback
	algorithms []string
}

// buildHostKeyVerifier builds the configured host key verifier and the
// host-key algorithms that the pinned trust material can satisfy.
func buildHostKeyVerifier(config Config) (verifier hostKeyVerifier, err error) {
	if config.HostKey != "" {
		key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(config.HostKey))
		if err != nil {
			return hostKeyVerifier{}, fmt.Errorf("sftp: host_key must be a valid SSH public key")
		}
		if _, ok := key.(*ssh.Certificate); ok {
			return hostKeyVerifier{}, fmt.Errorf("sftp: host_key must be a host public key, not a certificate")
		}

		return hostKeyVerifier{
			callback:   ssh.FixedHostKey(key),
			algorithms: hostKeyAlgorithms(key),
		}, nil
	}

	data, err := readSensitiveFile(config.KnownHosts)
	if err != nil {
		return hostKeyVerifier{}, fmt.Errorf("sftp: known_hosts is not usable")
	}
	if err := rejectCertAuthority(data); err != nil {
		return hostKeyVerifier{}, err
	}
	algorithms, err := knownHostKeyAlgorithms(data)
	if err != nil {
		return hostKeyVerifier{}, err
	}

	tempFile, err := os.CreateTemp("", "postgres-backups-known-hosts-*")
	if err != nil {
		return hostKeyVerifier{}, fmt.Errorf("sftp: cannot prepare known_hosts")
	}
	tempPath := tempFile.Name()
	defer func() {
		if removeErr := os.Remove(tempPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("sftp: cannot remove known_hosts temporary file"))
		}
	}()

	if _, err := tempFile.Write(data); err != nil {
		if closeErr := tempFile.Close(); closeErr != nil {
			return hostKeyVerifier{}, errors.Join(
				fmt.Errorf("sftp: cannot prepare known_hosts"),
				fmt.Errorf("sftp: cannot close known_hosts temporary file"),
			)
		}
		return hostKeyVerifier{}, fmt.Errorf("sftp: cannot prepare known_hosts")
	}
	if err := tempFile.Close(); err != nil {
		return hostKeyVerifier{}, fmt.Errorf("sftp: cannot prepare known_hosts")
	}

	callback, err := knownhosts.New(tempPath)
	if err != nil {
		return hostKeyVerifier{}, fmt.Errorf("sftp: known_hosts is invalid")
	}

	return hostKeyVerifier{callback: callback, algorithms: algorithms}, nil
}

// hostKeyAlgorithms maps a pinned public key to the host-key algorithms that
// can present it during negotiation.
func hostKeyAlgorithms(key ssh.PublicKey) []string {
	if key == nil {
		return nil
	}
	if key.Type() == ssh.KeyAlgoRSA {
		return []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA}
	}

	return []string{key.Type()}
}

// knownHostKeyAlgorithms returns the deduplicated host-key algorithms present
// in known_hosts trust material.
func knownHostKeyAlgorithms(data []byte) ([]string, error) {
	var algorithms []string
	seen := make(map[string]struct{})
	rest := data
	for len(rest) > 0 {
		_, _, key, _, next, err := ssh.ParseKnownHosts(rest)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, fmt.Errorf("sftp: known_hosts is invalid")
		}
		for _, algorithm := range hostKeyAlgorithms(key) {
			if _, ok := seen[algorithm]; ok {
				continue
			}
			seen[algorithm] = struct{}{}
			algorithms = append(algorithms, algorithm)
		}
		rest = next
	}
	if len(algorithms) == 0 {
		return nil, fmt.Errorf("sftp: known_hosts does not contain any host keys")
	}

	return algorithms, nil
}

// readSensitiveFile reads a secret or trust file once and checks the same
// handle before returning its bytes.
func readSensitiveFile(path string) ([]byte, error) {
	result, err := sensitivefile.Read(sensitivefile.ReadArgs{
		Path:    path,
		Setting: "sensitive file",
		MaxSize: sensitivefile.DefaultMaxSize,
	})
	if err != nil {
		return nil, err
	}

	return result.Data, nil
}

// rejectCertAuthority rejects implicit host certificate authorities.
func rejectCertAuthority(data []byte) error {
	rest := data
	for len(rest) > 0 {
		marker, _, _, _, next, err := ssh.ParseKnownHosts(rest)
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return fmt.Errorf("sftp: known_hosts is invalid")
		}
		if marker == "cert-authority" {
			return fmt.Errorf("sftp: known_hosts contains @cert-authority; pin the host key explicitly")
		}
		rest = next
	}

	return nil
}

// sftpErrorCode returns a safe SFTP status description.
func sftpErrorCode(err error) string {
	var status *sftp.StatusError
	if errors.As(err, &status) {
		return status.FxCode().Error()
	}
	if errors.Is(err, os.ErrNotExist) {
		return "no such file"
	}

	return ""
}

// hasSFTPCodeArgs holds the inputs for hasSFTPCode.
type hasSFTPCodeArgs struct {
	Err  error
	Code uint32
}

// hasSFTPCode reports whether err is an SFTP status error with code.
func hasSFTPCode(args hasSFTPCodeArgs) bool {
	var status *sftp.StatusError
	if !errors.As(args.Err, &status) {
		return false
	}

	return status.Code == args.Code
}

// isNotFound reports whether err means that a remote path is missing.
func isNotFound(err error) bool {
	return hasSFTPCode(hasSFTPCodeArgs{
		Err:  err,
		Code: uint32(sftp.ErrSSHFxNoSuchFile),
	}) || errors.Is(err, os.ErrNotExist)
}

// randomSuffix returns a random temporary file suffix.
func randomSuffix() (string, error) {
	var value [12]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}

	return hex.EncodeToString(value[:]), nil
}
