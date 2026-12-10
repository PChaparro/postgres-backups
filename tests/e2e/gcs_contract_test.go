//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

func TestGCSObjectStoreContract(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	bucketName, err := testEnvironment.GCS.CreateBucket(ctx)
	harness.RequireNoError(t, err)
	store, err := testEnvironment.GCS.Store(ctx, bucketName)
	harness.RequireNoError(t, err)
	t.Cleanup(func() {
		_ = store.Close()
	})

	t.Run("put get and stat", func(t *testing.T) {
		data := []byte("contract payload")
		put, err := store.Put(ctx, definitions.PutRequest{
			Key:         "contract/object.txt",
			Body:        bytes.NewReader(data),
			ContentType: "text/plain",
			Metadata: map[string]string{
				"run-id": "contract-run",
			},
		})
		harness.RequireNoError(t, err)
		harness.RequireValue(t, put.Size, int64(len(data)))

		attrs, err := testEnvironment.GCS.Client.Bucket(bucketName).Object("contract/object.txt").Attrs(ctx)
		harness.RequireNoError(t, err)
		harness.RequireValue(t, attrs.Metadata["run-id"], "contract-run")

		get, err := store.Get(ctx, definitions.GetRequest{Key: "contract/object.txt"})
		harness.RequireNoError(t, err)
		downloaded, err := io.ReadAll(get.Body)
		harness.RequireNoError(t, err)
		harness.RequireNoError(t, get.Body.Close())
		harness.RequireValue(t, string(downloaded), string(data))
		harness.RequireValue(t, get.Size, int64(len(data)))

		stat, err := store.Stat(ctx, definitions.StatRequest{Key: "contract/object.txt"})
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
		harness.RequireNoError(t, store.Delete(ctx, definitions.DeleteRequest{Key: "contract/object.txt"}))
		harness.RequireNoError(t, store.Delete(ctx, definitions.DeleteRequest{Key: "contract/object.txt"}))
		_, err := store.Stat(ctx, definitions.StatRequest{Key: "contract/object.txt"})
		if !errors.Is(err, sharedErrors.ErrObjectNotFound) {
			t.Fatalf("stat deleted object error = %v, want ErrObjectNotFound", err)
		}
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
		for _, object := range all {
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
		afterKeys := make([]string, 0, len(after.Objects))
		for _, object := range after.Objects {
			afterKeys = append(afterKeys, object.Key)
		}
		wantAfter := []string{"list/3", "list/4", "list/5"}
		if !slices.Equal(afterKeys, wantAfter) {
			t.Fatalf("listed keys after start = %v, want %v", afterKeys, wantAfter)
		}
	})
}
