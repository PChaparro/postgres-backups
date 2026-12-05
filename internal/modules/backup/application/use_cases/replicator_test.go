package use_cases

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
	backupErrors "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/errors"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
)

const testRunID = "20261205T030000Z-a1b2c3d4"

// fakeStore is an in-memory ObjectStore that records writes.
type fakeStore struct {
	mutex       sync.Mutex
	objects     map[string][]byte
	putOrder    []string
	failPut     bool
	maxPageSize int
}

func newFakeStore() *fakeStore {
	return &fakeStore{objects: make(map[string][]byte)}
}

func (store *fakeStore) Put(ctx context.Context, request sharedDefinitions.PutRequest) (sharedDefinitions.PutResult, error) {
	if err := ctx.Err(); err != nil {
		return sharedDefinitions.PutResult{}, err
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	if store.failPut {
		return sharedDefinitions.PutResult{}, errors.New("injected put failure")
	}
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return sharedDefinitions.PutResult{}, err
	}
	store.objects[request.Key] = body
	store.putOrder = append(store.putOrder, request.Key)
	return sharedDefinitions.PutResult{Size: int64(len(body))}, nil
}

func (store *fakeStore) Get(ctx context.Context, request sharedDefinitions.GetRequest) (sharedDefinitions.GetResult, error) {
	if err := ctx.Err(); err != nil {
		return sharedDefinitions.GetResult{}, err
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	body, exists := store.objects[request.Key]
	if !exists {
		return sharedDefinitions.GetResult{}, sharedErrors.ErrObjectNotFound
	}
	return sharedDefinitions.GetResult{
		Body: io.NopCloser(bytes.NewReader(body)),
		Size: int64(len(body)),
	}, nil
}

func (store *fakeStore) Stat(ctx context.Context, request sharedDefinitions.StatRequest) (sharedDefinitions.StatResult, error) {
	if err := ctx.Err(); err != nil {
		return sharedDefinitions.StatResult{}, err
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	body, exists := store.objects[request.Key]
	if !exists {
		return sharedDefinitions.StatResult{}, sharedErrors.ErrObjectNotFound
	}
	return sharedDefinitions.StatResult{Size: int64(len(body))}, nil
}

func (store *fakeStore) List(ctx context.Context, request sharedDefinitions.ListRequest) (sharedDefinitions.ListResult, error) {
	if err := ctx.Err(); err != nil {
		return sharedDefinitions.ListResult{}, err
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()

	startAfter := request.StartAfter
	if request.Token != "" {
		startAfter = request.Token
	}

	keys := make([]string, 0, len(store.objects))
	for key := range store.objects {
		if strings.HasPrefix(key, request.Prefix) && key > startAfter {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)

	limit := int(request.MaxKeys)
	if store.maxPageSize > 0 && (limit == 0 || store.maxPageSize < limit) {
		limit = store.maxPageSize
	}
	nextToken := ""
	if limit > 0 && len(keys) > limit {
		keys = keys[:limit]
		nextToken = keys[len(keys)-1]
	}

	objects := make([]sharedDefinitions.ListedObject, 0, len(keys))
	for _, key := range keys {
		objects = append(objects, sharedDefinitions.ListedObject{
			Key:  key,
			Size: int64(len(store.objects[key])),
		})
	}

	return sharedDefinitions.ListResult{Objects: objects, NextToken: nextToken}, nil
}

func (store *fakeStore) Delete(ctx context.Context, request sharedDefinitions.DeleteRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	store.mutex.Lock()
	defer store.mutex.Unlock()
	delete(store.objects, request.Key)
	return nil
}

// seedRunArgs holds the inputs for seedRun.
type seedRunArgs struct {
	Store        *fakeStore
	Prefix       string
	RunID        string
	WithManifest bool
}

// seedRun stores one canonical run in a store.
func seedRun(args seedRunArgs) domainManifest.ObjectKeys {
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: args.Prefix,
		RunID:  args.RunID,
	})
	args.Store.objects[keys.Database] = []byte("database-ciphertext")
	args.Store.objects[keys.Globals] = []byte("globals-ciphertext")
	if args.WithManifest {
		args.Store.objects[keys.Manifest] = []byte("manifest-ciphertext")
	}
	return keys
}

func TestReplicateRunCopiesMissingObjectsAndIsIdempotent(t *testing.T) {
	source := newFakeStore()
	target := newFakeStore()
	sourceKeys := seedRun(seedRunArgs{Store: source, Prefix: "prod", RunID: testRunID, WithManifest: true})

	result, err := ReplicateRun(t.Context(), ReplicateRunArgs{
		RunID:        testRunID,
		SourcePrefix: "prod",
		Source:       source,
		Targets: []ReplicaTarget{{
			Name:   "replica",
			Prefix: "backup",
			Store:  target,
		}},
		Concurrency: 2,
	})
	if err != nil {
		t.Fatalf("ReplicateRun() error = %v", err)
	}
	if len(result.Targets) != 1 {
		t.Fatalf("targets = %d, want 1", len(result.Targets))
	}
	if result.Targets[0].Status != backupDTO.ReplicaStatusRepaired {
		t.Fatalf("status = %q, want %q", result.Targets[0].Status, backupDTO.ReplicaStatusRepaired)
	}
	if len(result.Targets[0].ObjectsCopied) != 3 {
		t.Fatalf("objects copied = %d, want 3", len(result.Targets[0].ObjectsCopied))
	}
	if got := target.putOrder[len(target.putOrder)-1]; got != "backup/"+testRunID+"/manifest.json.age" {
		t.Fatalf("last copied key = %q, want the manifest", got)
	}
	if _, exists := target.objects[sourceKeys.Database]; exists {
		t.Fatal("replica must use its own prefix")
	}

	target.putOrder = nil
	second, err := ReplicateRun(t.Context(), ReplicateRunArgs{
		RunID:        testRunID,
		SourcePrefix: "prod",
		Source:       source,
		Targets: []ReplicaTarget{{
			Name:   "replica",
			Prefix: "backup",
			Store:  target,
		}},
	})
	if err != nil {
		t.Fatalf("second ReplicateRun() error = %v", err)
	}
	if second.Targets[0].Status != backupDTO.ReplicaStatusComplete {
		t.Fatalf("second status = %q, want %q", second.Targets[0].Status, backupDTO.ReplicaStatusComplete)
	}
	if len(target.putOrder) != 0 {
		t.Fatalf("idempotent run wrote %d objects, want 0", len(target.putOrder))
	}
}

func TestReplicateRunRepairsMissingObjectWithManifestPresent(t *testing.T) {
	source := newFakeStore()
	target := newFakeStore()
	sourceKeys := seedRun(seedRunArgs{Store: source, RunID: testRunID, WithManifest: true})
	targetKeys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{RunID: testRunID})
	target.objects[targetKeys.Database] = source.objects[sourceKeys.Database]
	target.objects[targetKeys.Manifest] = source.objects[sourceKeys.Manifest]

	result, err := ReplicateRun(t.Context(), ReplicateRunArgs{
		RunID:  testRunID,
		Source: source,
		Targets: []ReplicaTarget{{
			Name:  "replica",
			Store: target,
		}},
	})
	if err != nil {
		t.Fatalf("ReplicateRun() error = %v", err)
	}
	if result.Targets[0].Status != backupDTO.ReplicaStatusRepaired {
		t.Fatalf("status = %q, want %q", result.Targets[0].Status, backupDTO.ReplicaStatusRepaired)
	}
	if !slices.Equal(result.Targets[0].ObjectsCopied, []string{targetKeys.Globals}) {
		t.Fatalf("objects copied = %v, want only globals", result.Targets[0].ObjectsCopied)
	}
}

func TestReplicateRunRepairsSizeMismatch(t *testing.T) {
	source := newFakeStore()
	target := newFakeStore()
	sourceKeys := seedRun(seedRunArgs{Store: source, RunID: testRunID, WithManifest: true})
	targetKeys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{RunID: testRunID})
	target.objects[targetKeys.Database] = []byte("short")
	target.objects[targetKeys.Globals] = source.objects[sourceKeys.Globals]
	target.objects[targetKeys.Manifest] = source.objects[sourceKeys.Manifest]

	result, err := ReplicateRun(t.Context(), ReplicateRunArgs{
		RunID:  testRunID,
		Source: source,
		Targets: []ReplicaTarget{{
			Name:  "replica",
			Store: target,
		}},
	})
	if err != nil {
		t.Fatalf("ReplicateRun() error = %v", err)
	}
	if result.Targets[0].Status != backupDTO.ReplicaStatusRepaired {
		t.Fatalf("status = %q, want %q", result.Targets[0].Status, backupDTO.ReplicaStatusRepaired)
	}
	if !slices.Equal(result.Targets[0].ObjectsCopied, []string{targetKeys.Database}) {
		t.Fatalf("objects copied = %v, want only the database object", result.Targets[0].ObjectsCopied)
	}
}

func TestReplicateRunPaginatesSourceListing(t *testing.T) {
	source := newFakeStore()
	source.maxPageSize = 1
	target := newFakeStore()
	seedRun(seedRunArgs{Store: source, RunID: testRunID, WithManifest: true})

	result, err := ReplicateRun(t.Context(), ReplicateRunArgs{
		RunID:  testRunID,
		Source: source,
		Targets: []ReplicaTarget{{
			Name:  "replica",
			Store: target,
		}},
	})
	if err != nil {
		t.Fatalf("ReplicateRun() error = %v", err)
	}
	if result.Targets[0].Status != backupDTO.ReplicaStatusRepaired {
		t.Fatalf("status = %q, want %q", result.Targets[0].Status, backupDTO.ReplicaStatusRepaired)
	}
	if len(result.Targets[0].ObjectsCopied) != 3 {
		t.Fatalf("objects copied = %d, want 3", len(result.Targets[0].ObjectsCopied))
	}
}

func TestReplicateRunDryRunDoesNotWrite(t *testing.T) {
	source := newFakeStore()
	target := newFakeStore()
	seedRun(seedRunArgs{Store: source, RunID: testRunID, WithManifest: true})

	result, err := ReplicateRun(t.Context(), ReplicateRunArgs{
		RunID:  testRunID,
		Source: source,
		Targets: []ReplicaTarget{{
			Name:  "replica",
			Store: target,
		}},
		DryRun: true,
	})
	if err != nil {
		t.Fatalf("ReplicateRun() error = %v", err)
	}
	if result.Targets[0].Status != backupDTO.ReplicaStatusPlanned {
		t.Fatalf("status = %q, want %q", result.Targets[0].Status, backupDTO.ReplicaStatusPlanned)
	}
	if len(result.Targets[0].ObjectsPending) != 3 {
		t.Fatalf("objects pending = %d, want 3", len(result.Targets[0].ObjectsPending))
	}
	if len(target.putOrder) != 0 {
		t.Fatalf("dry run wrote %d objects, want 0", len(target.putOrder))
	}
}

func TestReplicateRunIsolatesTargetFailure(t *testing.T) {
	source := newFakeStore()
	healthy := newFakeStore()
	broken := newFakeStore()
	broken.failPut = true
	seedRun(seedRunArgs{Store: source, RunID: testRunID, WithManifest: true})

	result, err := ReplicateRun(t.Context(), ReplicateRunArgs{
		RunID:  testRunID,
		Source: source,
		Targets: []ReplicaTarget{
			{Name: "broken", Store: broken},
			{Name: "healthy", Store: healthy},
		},
	})
	if err != nil {
		t.Fatalf("ReplicateRun() error = %v", err)
	}
	if result.Targets[0].Status != backupDTO.ReplicaStatusFailed {
		t.Fatalf("broken status = %q, want %q", result.Targets[0].Status, backupDTO.ReplicaStatusFailed)
	}
	if result.Targets[0].Error == "" {
		t.Fatal("broken target must report an error")
	}
	if result.Targets[1].Status != backupDTO.ReplicaStatusRepaired {
		t.Fatalf("healthy status = %q, want %q", result.Targets[1].Status, backupDTO.ReplicaStatusRepaired)
	}
	if !result.HasFailures() {
		t.Fatal("HasFailures() = false, want true")
	}
}

func TestReplicateRunRequiresSourceManifest(t *testing.T) {
	source := newFakeStore()
	seedRun(seedRunArgs{Store: source, RunID: testRunID})

	_, err := ReplicateRun(t.Context(), ReplicateRunArgs{
		RunID:  testRunID,
		Source: source,
		Targets: []ReplicaTarget{{
			Name:  "replica",
			Store: newFakeStore(),
		}},
	})
	if !errors.Is(err, backupErrors.ErrInvalidBackup) {
		t.Fatalf("ReplicateRun() error = %v, want ErrInvalidBackup", err)
	}
}

func TestReplicateRunRequiresSourceDatabase(t *testing.T) {
	source := newFakeStore()
	target := newFakeStore()
	sourceKeys := seedRun(seedRunArgs{Store: source, RunID: testRunID, WithManifest: true})
	delete(source.objects, sourceKeys.Database)

	_, err := ReplicateRun(t.Context(), ReplicateRunArgs{
		RunID:  testRunID,
		Source: source,
		Targets: []ReplicaTarget{{
			Name:  "replica",
			Store: target,
		}},
	})
	if !errors.Is(err, backupErrors.ErrInvalidBackup) {
		t.Fatalf("ReplicateRun() error = %v, want ErrInvalidBackup", err)
	}
	if len(target.putOrder) != 0 {
		t.Fatalf("incomplete source wrote %d objects, want 0", len(target.putOrder))
	}
}

func TestDiscoverRunsFiltersWindowAndLimit(t *testing.T) {
	store := newFakeStore()
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	seedRun(seedRunArgs{Store: store, Prefix: "prod", RunID: "20261120T030000Z-aaaaaaaa", WithManifest: true})
	seedRun(seedRunArgs{Store: store, Prefix: "prod", RunID: "20261204T030000Z-bbbbbbbb", WithManifest: true})
	seedRun(seedRunArgs{Store: store, Prefix: "prod", RunID: "20261205T030000Z-cccccccc", WithManifest: true})

	runs, err := discoverRuns(discoverRunsArgs{
		Context: t.Context(),
		Store:   store,
		Prefix:  "prod",
		Since:   7 * 24 * time.Hour,
		Limit:   10,
		Now:     now,
	})
	if err != nil {
		t.Fatalf("discoverRuns() error = %v", err)
	}
	if len(runs) != 2 {
		t.Fatalf("runs = %d, want 2", len(runs))
	}
	if runs[0].RunID != "20261205T030000Z-cccccccc" {
		t.Fatalf("newest run = %q", runs[0].RunID)
	}

	limited, err := discoverRuns(discoverRunsArgs{
		Context: t.Context(),
		Store:   store,
		Prefix:  "prod",
		Since:   7 * 24 * time.Hour,
		Limit:   1,
		Now:     now,
	})
	if err != nil {
		t.Fatalf("discoverRuns(limit) error = %v", err)
	}
	if len(limited) != 1 || limited[0].RunID != runs[0].RunID {
		t.Fatalf("limited runs = %v, want only the newest", limited)
	}
}
