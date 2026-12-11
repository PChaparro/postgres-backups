//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	storageSFTP "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/sftp"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
	"golang.org/x/crypto/ssh"
)

func TestSFTPObjectStoreContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	bucketName, err := testEnvironment.SFTP.CreateBucket(ctx)
	harness.RequireNoError(t, err)
	store, err := testEnvironment.SFTP.Store(ctx, bucketName)
	harness.RequireNoError(t, err)
	t.Cleanup(func() {
		_ = store.Close()
	})

	t.Run("put get and stat", func(t *testing.T) {
		data := []byte("contract\x00payload\xff")
		put, err := store.Put(ctx, definitions.PutRequest{
			Key:  "contract/object.bin",
			Body: bytes.NewReader(data),
		})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, put.Size, int64(len(data)))

		get, err := store.Get(ctx, definitions.GetRequest{Key: "contract/object.bin"})
		harness.RequireNoError(t, err)
		downloaded, err := io.ReadAll(get.Body)
		harness.RequireNoError(t, err)
		harness.RequireNoError(t, get.Body.Close())
		if !bytes.Equal(downloaded, data) {
			t.Fatalf("downloaded bytes = %v, want %v", downloaded, data)
		}
		harness.RequireValue(t, get.Size, int64(len(data)))

		stat, err := store.Stat(ctx, definitions.StatRequest{Key: "contract/object.bin"})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, stat.Size, int64(len(data)))
	})

	t.Run("missing object", func(t *testing.T) {
		_, err := store.Get(ctx, definitions.GetRequest{Key: "contract/missing"})
		if !errors.Is(err, sharedErrors.ErrObjectNotFound) {
			t.Fatalf("get missing object error = %v, want ErrObjectNotFound", err)
		}

		_, err = store.Stat(ctx, definitions.StatRequest{Key: "contract/missing"})
		if !errors.Is(err, sharedErrors.ErrObjectNotFound) {
			t.Fatalf("stat missing object error = %v, want ErrObjectNotFound", err)
		}
	})

	t.Run("delete is idempotent", func(t *testing.T) {
		const key = "contract/delete-idempotent.txt"
		_, err := store.Put(ctx, definitions.PutRequest{
			Key:  key,
			Body: bytes.NewReader([]byte("delete idempotent payload")),
		})
		harness.RequireNoError(t, err)
		harness.RequireNoError(t, store.Delete(ctx, definitions.DeleteRequest{Key: key}))
		harness.RequireNoError(t, store.Delete(ctx, definitions.DeleteRequest{Key: key}))
		harness.RequireNoError(t, store.Delete(ctx, definitions.DeleteRequest{Key: "contract/never-existed"}))
		_, err = store.Stat(ctx, definitions.StatRequest{Key: key})
		if !errors.Is(err, sharedErrors.ErrObjectNotFound) {
			t.Fatalf("stat deleted object error = %v, want ErrObjectNotFound", err)
		}
	})

	t.Run("overwrite replaces content", func(t *testing.T) {
		first := []byte("first version")
		second := []byte("a longer second version with different bytes")
		_, err := store.Put(ctx, definitions.PutRequest{
			Key:  "contract/overwrite.txt",
			Body: bytes.NewReader(first),
		})
		harness.RequireNoError(t, err)
		put, err := store.Put(ctx, definitions.PutRequest{
			Key:  "contract/overwrite.txt",
			Body: bytes.NewReader(second),
		})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, put.Size, int64(len(second)))

		get, err := store.Get(ctx, definitions.GetRequest{Key: "contract/overwrite.txt"})
		harness.RequireNoError(t, err)
		downloaded, err := io.ReadAll(get.Body)
		harness.RequireNoError(t, err)
		harness.RequireNoError(t, get.Body.Close())
		if !bytes.Equal(downloaded, second) {
			t.Fatalf("overwritten bytes = %q, want %q", downloaded, second)
		}

		stat, err := store.Stat(ctx, definitions.StatRequest{Key: "contract/overwrite.txt"})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, stat.Size, int64(len(second)))
	})

	t.Run("list pagination and start after", func(t *testing.T) {
		for index := 1; index <= 5; index++ {
			key := fmt.Sprintf("list/%d", index)
			_, err := store.Put(ctx, definitions.PutRequest{
				Key:  key,
				Body: bytes.NewReader([]byte(key)),
			})
			harness.RequireNoError(t, err)
		}
		_, err := store.Put(ctx, definitions.PutRequest{
			Key:  "other/1",
			Body: bytes.NewReader([]byte("other/1")),
		})
		harness.RequireNoError(t, err)

		first, err := store.List(ctx, definitions.ListRequest{
			Prefix:  "list/",
			MaxKeys: 2,
		})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, len(first.Objects), 2)
		if first.NextToken == "" {
			t.Fatal("first list page did not return a continuation token")
		}

		second, err := store.List(ctx, definitions.ListRequest{
			Prefix:  "list/",
			Token:   first.NextToken,
			MaxKeys: 2,
		})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, len(second.Objects), 2)
		if second.NextToken == "" {
			t.Fatal("second list page did not return a continuation token")
		}

		third, err := store.List(ctx, definitions.ListRequest{
			Prefix:  "list/",
			Token:   second.NextToken,
			MaxKeys: 2,
		})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, len(third.Objects), 1)
		harness.RequireValue(t, third.NextToken, "")

		all := append(append(first.Objects, second.Objects...), third.Objects...)
		keys := make([]string, 0, len(all))
		seen := make(map[string]struct{}, len(all))
		for _, object := range all {
			if _, exists := seen[object.Key]; exists {
				t.Fatalf("listed key %q more than once", object.Key)
			}
			seen[object.Key] = struct{}{}
			keys = append(keys, object.Key)
		}
		want := []string{"list/1", "list/2", "list/3", "list/4", "list/5"}
		if !slices.Equal(keys, want) {
			t.Fatalf("listed keys = %v, want %v", keys, want)
		}

		after, err := store.List(ctx, definitions.ListRequest{
			Prefix:     "list/",
			StartAfter: "list/2",
			MaxKeys:    10,
		})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, after.NextToken, "")
		afterKeys := make([]string, 0, len(after.Objects))
		for _, object := range after.Objects {
			afterKeys = append(afterKeys, object.Key)
		}
		wantAfter := []string{"list/3", "list/4", "list/5"}
		if !slices.Equal(afterKeys, wantAfter) {
			t.Fatalf("listed keys after start = %v, want %v", afterKeys, wantAfter)
		}

		other, err := store.List(ctx, definitions.ListRequest{Prefix: "other/"})
		harness.RequireNoError(t, err)
		if len(other.Objects) != 1 || other.Objects[0].Key != "other/1" {
			t.Fatalf("prefix list = %v, want [other/1]", other.Objects)
		}
	})

	t.Run("list uses literal prefix and global order", func(t *testing.T) {
		keys := []string{
			"literal/a.txt",
			"literal/a/0",
			"literal/a/1",
			"literal/ab.txt",
			"literal/b.txt",
		}
		for _, key := range keys {
			_, err := store.Put(ctx, definitions.PutRequest{
				Key:  key,
				Body: bytes.NewReader([]byte(key)),
			})
			harness.RequireNoError(t, err)
		}

		var listed []string
		token := ""
		for {
			page, err := store.List(ctx, definitions.ListRequest{
				Prefix:  "literal/a",
				Token:   token,
				MaxKeys: 2,
			})
			harness.RequireNoError(t, err)
			for _, object := range page.Objects {
				listed = append(listed, object.Key)
			}
			if page.NextToken == "" {
				break
			}
			token = page.NextToken
		}

		want := []string{"literal/a.txt", "literal/a/0", "literal/a/1", "literal/ab.txt"}
		if !slices.Equal(listed, want) {
			t.Fatalf("listed keys = %v, want %v", listed, want)
		}
	})

	t.Run("nil body is rejected", func(t *testing.T) {
		const key = "contract/nil-body.txt"
		if _, err := store.Put(ctx, definitions.PutRequest{Key: key}); err == nil {
			t.Fatal("Put accepted a nil body")
		}
		if _, err := store.Stat(ctx, definitions.StatRequest{Key: key}); !errors.Is(err, sharedErrors.ErrObjectNotFound) {
			t.Fatalf("stat after rejected nil body error = %v, want ErrObjectNotFound", err)
		}
	})

	t.Run("parent directory symlink is rejected", func(t *testing.T) {
		const realKey = "parent-symlink/real/object.txt"
		const linkKey = "parent-symlink/alias"
		_, err := store.Put(ctx, definitions.PutRequest{
			Key:  realKey,
			Body: bytes.NewReader([]byte("parent symlink payload")),
		})
		harness.RequireNoError(t, err)
		harness.RequireNoError(t, testEnvironment.SFTP.CreateSymlink(ctx, harness.CreateSymlinkArgs{
			Bucket: bucketName,
			Target: "parent-symlink/real",
			Link:   linkKey,
		}))

		if _, err := store.Get(ctx, definitions.GetRequest{Key: linkKey + "/object.txt"}); err == nil {
			t.Fatal("Get followed a parent directory symlink")
		} else if errors.Is(err, sharedErrors.ErrObjectNotFound) {
			t.Fatalf("Get reported the parent symlink as missing instead of rejecting it: %v", err)
		}

		if _, err := store.Put(ctx, definitions.PutRequest{
			Key:  linkKey + "/new.txt",
			Body: bytes.NewReader([]byte("new")),
		}); err == nil {
			t.Fatal("Put wrote through a parent directory symlink")
		}
		if _, err := store.Stat(ctx, definitions.StatRequest{Key: "parent-symlink/real/new.txt"}); !errors.Is(err, sharedErrors.ErrObjectNotFound) {
			t.Fatalf("stat after rejected parent symlink write error = %v, want ErrObjectNotFound", err)
		}
		if err := store.Delete(ctx, definitions.DeleteRequest{Key: linkKey + "/object.txt"}); err == nil {
			t.Fatal("Delete followed a parent directory symlink")
		}

		listed, err := store.List(ctx, definitions.ListRequest{Prefix: "parent-symlink/"})
		harness.RequireNoError(t, err)
		keys := make([]string, 0, len(listed.Objects))
		for _, object := range listed.Objects {
			keys = append(keys, object.Key)
		}
		if !slices.Equal(keys, []string{realKey}) {
			t.Fatalf("listed keys = %v, want [%s]", keys, realKey)
		}
	})

	t.Run("known hosts authentication", func(t *testing.T) {
		bucketName, err := testEnvironment.SFTP.CreateBucket(ctx)
		harness.RequireNoError(t, err)
		store, err := testEnvironment.SFTP.KnownHostsStore(ctx, bucketName)
		harness.RequireNoError(t, err)
		t.Cleanup(func() {
			_ = store.Close()
		})

		exerciseSFTPStore(t, ctx, store)
	})

	t.Run("password authentication", func(t *testing.T) {
		bucketName, err := testEnvironment.SFTP.CreateBucket(ctx)
		harness.RequireNoError(t, err)
		store, err := testEnvironment.SFTP.PasswordStore(ctx, bucketName)
		harness.RequireNoError(t, err)
		t.Cleanup(func() {
			_ = store.Close()
		})

		exerciseSFTPStore(t, ctx, store)
	})

	t.Run("wrong host key is rejected before authentication", func(t *testing.T) {
		bucketName, err := testEnvironment.SFTP.CreateBucket(ctx)
		harness.RequireNoError(t, err)

		wrongHostKey := mismatchedHostKey(t)
		rejected, err := testEnvironment.SFTP.StoreWithHostKey(ctx, harness.StoreWithHostKeyArgs{
			Bucket:  bucketName,
			HostKey: wrongHostKey,
		})
		if err == nil {
			_ = rejected.Close()
			t.Fatal("SFTP store accepted a host key that does not match the server")
		}
		if !errorChainContains(errorChainContainsArgs{
			Err:  err,
			Want: "host key",
		}) {
			t.Fatalf("wrong host key error = %v, want a host key verification failure", err)
		}
		if !errorChainContains(errorChainContainsArgs{
			Err:  err,
			Want: "handshake",
		}) {
			t.Fatalf("wrong host key error = %v, want a failure during the SSH handshake", err)
		}

		store, err := testEnvironment.SFTP.Store(ctx, bucketName)
		harness.RequireNoError(t, err)
		t.Cleanup(func() {
			_ = store.Close()
		})
		_, err = store.Put(ctx, definitions.PutRequest{
			Key:  "hostkey/object.txt",
			Body: bytes.NewReader([]byte("hostkey payload")),
		})
		harness.RequireNoError(t, err)
	})

	t.Run("symlink is not a backup object", func(t *testing.T) {
		bucketName, err := testEnvironment.SFTP.CreateBucket(ctx)
		harness.RequireNoError(t, err)
		store, err := testEnvironment.SFTP.Store(ctx, bucketName)
		harness.RequireNoError(t, err)
		t.Cleanup(func() {
			_ = store.Close()
		})

		data := []byte("symlink target payload")
		_, err = store.Put(ctx, definitions.PutRequest{
			Key:  "symlink/target.txt",
			Body: bytes.NewReader(data),
		})
		harness.RequireNoError(t, err)
		harness.RequireNoError(t, testEnvironment.SFTP.CreateSymlink(ctx, harness.CreateSymlinkArgs{
			Bucket: bucketName,
			Target: "symlink/target.txt",
			Link:   "symlink/alias.txt",
		}))

		_, err = store.Get(ctx, definitions.GetRequest{Key: "symlink/alias.txt"})
		if err == nil {
			t.Fatal("Get followed the symlink")
		}
		if errors.Is(err, sharedErrors.ErrObjectNotFound) {
			t.Fatalf("Get reported the symlink as missing instead of rejecting it: %v", err)
		}

		_, err = store.Stat(ctx, definitions.StatRequest{Key: "symlink/alias.txt"})
		if err == nil {
			t.Fatal("Stat reported the symlink as a regular object")
		}
		if errors.Is(err, sharedErrors.ErrObjectNotFound) {
			t.Fatalf("Stat reported the symlink as missing instead of rejecting it: %v", err)
		}

		listed, err := store.List(ctx, definitions.ListRequest{Prefix: "symlink/"})
		harness.RequireNoError(t, err)
		keys := make([]string, 0, len(listed.Objects))
		for _, object := range listed.Objects {
			keys = append(keys, object.Key)
		}
		if !slices.Equal(keys, []string{"symlink/target.txt"}) {
			t.Fatalf("listed keys = %v, want [symlink/target.txt]", keys)
		}

		if err := store.Delete(ctx, definitions.DeleteRequest{Key: "symlink/alias.txt"}); err == nil {
			t.Fatal("Delete treated the symlink as a regular backup object")
		}

		get, err := store.Get(ctx, definitions.GetRequest{Key: "symlink/target.txt"})
		harness.RequireNoError(t, err)
		downloaded, err := io.ReadAll(get.Body)
		harness.RequireNoError(t, err)
		harness.RequireNoError(t, get.Body.Close())
		if !bytes.Equal(downloaded, data) {
			t.Fatalf("symlink target bytes = %q, want %q", downloaded, data)
		}
	})

	t.Run("canceled context fails promptly", func(t *testing.T) {
		bucketName, err := testEnvironment.SFTP.CreateBucket(ctx)
		harness.RequireNoError(t, err)
		store, err := testEnvironment.SFTP.Store(ctx, bucketName)
		harness.RequireNoError(t, err)
		t.Cleanup(func() {
			_ = store.Close()
		})

		canceled, cancel := context.WithCancel(ctx)
		cancel()

		if _, err := store.Put(canceled, definitions.PutRequest{
			Key:  "cancel/put.txt",
			Body: bytes.NewReader([]byte("data")),
		}); !errors.Is(err, context.Canceled) {
			t.Fatalf("put with canceled context error = %v, want context.Canceled", err)
		}
		if _, err := store.Get(canceled, definitions.GetRequest{Key: "cancel/put.txt"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("get with canceled context error = %v, want context.Canceled", err)
		}
		if _, err := store.Stat(canceled, definitions.StatRequest{Key: "cancel/put.txt"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("stat with canceled context error = %v, want context.Canceled", err)
		}
		if result, err := store.List(canceled, definitions.ListRequest{Prefix: "cancel/"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("list with canceled context error = %v, want context.Canceled", err)
		} else if len(result.Objects) != 0 {
			t.Fatalf("list with canceled context returned %d objects, want 0", len(result.Objects))
		}
		if err := store.Delete(canceled, definitions.DeleteRequest{Key: "cancel/put.txt"}); !errors.Is(err, context.Canceled) {
			t.Fatalf("delete with canceled context error = %v, want context.Canceled", err)
		}
	})

	t.Run("list with a canceled context on a large tree", func(t *testing.T) {
		bucketName, err := testEnvironment.SFTP.CreateBucket(ctx)
		harness.RequireNoError(t, err)
		store, err := testEnvironment.SFTP.Store(ctx, bucketName)
		harness.RequireNoError(t, err)
		t.Cleanup(func() {
			_ = store.Close()
		})

		const objectCount = 150
		for index := 0; index < objectCount; index++ {
			key := fmt.Sprintf("bulk/%03d", index)
			_, err := store.Put(ctx, definitions.PutRequest{
				Key:  key,
				Body: bytes.NewReader([]byte(key)),
			})
			harness.RequireNoError(t, err)
		}

		listed, err := store.List(ctx, definitions.ListRequest{Prefix: "bulk/"})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, len(listed.Objects), objectCount)
		harness.RequireValue(t, listed.NextToken, "")
		seen := make(map[string]struct{}, len(listed.Objects))
		for _, object := range listed.Objects {
			if _, exists := seen[object.Key]; exists {
				t.Fatalf("listed key %q more than once", object.Key)
			}
			seen[object.Key] = struct{}{}
		}

		canceled, cancel := context.WithCancel(ctx)
		cancel()
		result, err := store.List(canceled, definitions.ListRequest{Prefix: "bulk/"})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("list with canceled context error = %v, want context.Canceled", err)
		}
		if len(result.Objects) != 0 {
			t.Fatalf("list with canceled context returned %d objects, want 0", len(result.Objects))
		}
	})
}

// exerciseSFTPStore covers the full object lifecycle over one authenticated
// connection.
func exerciseSFTPStore(t *testing.T, ctx context.Context, store *storageSFTP.Store) {
	t.Helper()

	data := []byte("auth payload")
	_, err := store.Put(ctx, definitions.PutRequest{
		Key:  "auth/object.txt",
		Body: bytes.NewReader(data),
	})
	harness.RequireNoError(t, err)

	stat, err := store.Stat(ctx, definitions.StatRequest{Key: "auth/object.txt"})
	harness.RequireNoError(t, err)
	harness.RequireValue(t, stat.Size, int64(len(data)))

	_, err = store.Put(ctx, definitions.PutRequest{
		Key:  "auth/second.txt",
		Body: bytes.NewReader([]byte("second payload")),
	})
	harness.RequireNoError(t, err)

	listed, err := store.List(ctx, definitions.ListRequest{Prefix: "auth/"})
	harness.RequireNoError(t, err)
	keys := make([]string, 0, len(listed.Objects))
	for _, object := range listed.Objects {
		keys = append(keys, object.Key)
	}
	want := []string{"auth/object.txt", "auth/second.txt"}
	if !slices.Equal(keys, want) {
		t.Fatalf("listed keys = %v, want %v", keys, want)
	}

	get, err := store.Get(ctx, definitions.GetRequest{Key: "auth/object.txt"})
	harness.RequireNoError(t, err)
	downloaded, err := io.ReadAll(get.Body)
	harness.RequireNoError(t, err)
	harness.RequireNoError(t, get.Body.Close())
	if !bytes.Equal(downloaded, data) {
		t.Fatalf("downloaded bytes = %q, want %q", downloaded, data)
	}

	harness.RequireNoError(t, store.Delete(ctx, definitions.DeleteRequest{Key: "auth/object.txt"}))
	harness.RequireNoError(t, store.Delete(ctx, definitions.DeleteRequest{Key: "auth/object.txt"}))
	_, err = store.Stat(ctx, definitions.StatRequest{Key: "auth/object.txt"})
	if !errors.Is(err, sharedErrors.ErrObjectNotFound) {
		t.Fatalf("stat deleted object error = %v, want ErrObjectNotFound", err)
	}
}

// mismatchedHostKey returns a valid ed25519 public host key that is not served
// by the test SFTP server.
func mismatchedHostKey(t *testing.T) string {
	t.Helper()

	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	harness.RequireNoError(t, err)
	sshPublicKey, err := ssh.NewPublicKey(publicKey)
	harness.RequireNoError(t, err)
	return string(ssh.MarshalAuthorizedKey(sshPublicKey))
}

// errorChainContainsArgs identifies one wrapped error chain and the text to find.
type errorChainContainsArgs struct {
	Err  error
	Want string
}

// errorChainContains reports whether any wrapped error contains want.
func errorChainContains(args errorChainContainsArgs) bool {
	for current := args.Err; current != nil; current = errors.Unwrap(current) {
		if strings.Contains(strings.ToLower(current.Error()), args.Want) {
			return true
		}
	}
	return false
}
