package use_cases

import (
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	retentionEntities "github.com/PChaparro/postgres-backups/internal/modules/retention/domain/entities"
	retentionErrors "github.com/PChaparro/postgres-backups/internal/modules/retention/domain/errors"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
)

const (
	testDatabaseSize = int64(11)
	testGlobalsSize  = int64(13)
	testManifestSize = int64(17)
)

// retentionStore is an in-memory ObjectStore for retention tests.
type retentionStore struct {
	name         string
	objects      map[string][]byte
	listErr      error
	deleteErrKey string
	maxPageSize  int
	listCalls    int
	deleteLog    *[]string
}

func newRetentionStore(name string) *retentionStore {
	return &retentionStore{
		name:    name,
		objects: make(map[string][]byte),
	}
}

func (store *retentionStore) Put(
	ctx context.Context,
	request sharedDefinitions.PutRequest,
) (sharedDefinitions.PutResult, error) {
	if err := ctx.Err(); err != nil {
		return sharedDefinitions.PutResult{}, err
	}
	body, err := io.ReadAll(request.Body)
	if err != nil {
		return sharedDefinitions.PutResult{}, err
	}
	store.objects[request.Key] = body

	return sharedDefinitions.PutResult{Size: int64(len(body))}, nil
}

func (store *retentionStore) Get(
	ctx context.Context,
	request sharedDefinitions.GetRequest,
) (sharedDefinitions.GetResult, error) {
	if err := ctx.Err(); err != nil {
		return sharedDefinitions.GetResult{}, err
	}
	body, exists := store.objects[request.Key]
	if !exists {
		return sharedDefinitions.GetResult{}, sharedErrors.ErrObjectNotFound
	}

	return sharedDefinitions.GetResult{
		Body: io.NopCloser(strings.NewReader(string(body))),
		Size: int64(len(body)),
	}, nil
}

func (store *retentionStore) Stat(
	ctx context.Context,
	request sharedDefinitions.StatRequest,
) (sharedDefinitions.StatResult, error) {
	if err := ctx.Err(); err != nil {
		return sharedDefinitions.StatResult{}, err
	}
	body, exists := store.objects[request.Key]
	if !exists {
		return sharedDefinitions.StatResult{}, sharedErrors.ErrObjectNotFound
	}

	return sharedDefinitions.StatResult{Size: int64(len(body))}, nil
}

func (store *retentionStore) List(
	ctx context.Context,
	request sharedDefinitions.ListRequest,
) (sharedDefinitions.ListResult, error) {
	if err := ctx.Err(); err != nil {
		return sharedDefinitions.ListResult{}, err
	}
	store.listCalls++
	if store.listErr != nil {
		return sharedDefinitions.ListResult{}, store.listErr
	}

	keys := make([]string, 0, len(store.objects))
	for key := range store.objects {
		after := request.StartAfter
		if request.Token != "" {
			after = request.Token
		}
		if strings.HasPrefix(key, request.Prefix) && key > after {
			keys = append(keys, key)
		}
	}
	slices.Sort(keys)

	limit := int(request.MaxKeys)
	if limit <= 0 {
		limit = 1000
	}
	if store.maxPageSize > 0 && store.maxPageSize < limit {
		limit = store.maxPageSize
	}
	page := keys
	if len(page) > limit {
		page = page[:limit]
	}

	objects := make([]sharedDefinitions.ListedObject, 0, len(page))
	for _, key := range page {
		objects = append(objects, sharedDefinitions.ListedObject{
			Key:  key,
			Size: int64(len(store.objects[key])),
		})
	}
	nextToken := ""
	if len(page) < len(keys) {
		nextToken = page[len(page)-1]
	}

	return sharedDefinitions.ListResult{Objects: objects, NextToken: nextToken}, nil
}

func (store *retentionStore) Delete(ctx context.Context, request sharedDefinitions.DeleteRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if store.deleteLog != nil {
		*store.deleteLog = append(*store.deleteLog, store.name+":"+request.Key)
	}
	if request.Key == store.deleteErrKey {
		return errors.New("injected delete failure")
	}
	delete(store.objects, request.Key)

	return nil
}

// seedCompleteRunArgs holds the inputs for seedCompleteRun.
type seedCompleteRunArgs struct {
	Store       *retentionStore
	Prefix      string
	RunID       string
	WithGlobals bool
}

// seedCompleteRun stores one complete canonical run.
func seedCompleteRun(args seedCompleteRunArgs) domainManifest.ObjectKeys {
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: args.Prefix,
		RunID:  args.RunID,
	})
	args.Store.objects[keys.Database] = make([]byte, testDatabaseSize)
	if args.WithGlobals {
		args.Store.objects[keys.Globals] = make([]byte, testGlobalsSize)
	}
	args.Store.objects[keys.Manifest] = make([]byte, testManifestSize)

	return keys
}

// useCaseForTest builds a retention use case with a fixed clock.
func useCaseForTest(
	t *testing.T,
	primary Target,
	replicas []Target,
	policy retentionEntities.Policy,
	now time.Time,
) *ApplyRetentionUseCase {
	t.Helper()

	useCase := NewApplyRetentionUseCase(NewApplyRetentionUseCaseArgs{
		Primary:  primary,
		Replicas: replicas,
		Policy:   policy,
	})
	useCase.now = func() time.Time { return now }

	return useCase
}

func TestApplyRetentionDeletesExpiredCompleteRuns(t *testing.T) {
	const (
		oldRun  = "20251201T000000Z-aaaaaaaa"
		newRun1 = "20260110T000000Z-bbbbbbbb"
		newRun2 = "20260112T000000Z-cccccccc"
	)
	now := time.Date(2026, time.January, 15, 0, 0, 0, 0, time.UTC)
	primary := newRetentionStore("primary")
	replicaA := newRetentionStore("replica-a")
	replicaB := newRetentionStore("replica-b")
	deleteLog := make([]string, 0)
	for _, store := range []*retentionStore{primary, replicaA, replicaB} {
		store.maxPageSize = 1
		store.deleteLog = &deleteLog
	}

	targets := []*retentionStore{primary, replicaA, replicaB}
	for _, store := range targets {
		seedCompleteRun(seedCompleteRunArgs{Store: store, Prefix: "prod", RunID: oldRun, WithGlobals: true})
		seedCompleteRun(seedCompleteRunArgs{Store: store, Prefix: "prod", RunID: newRun1})
		seedCompleteRun(seedCompleteRunArgs{Store: store, Prefix: "prod", RunID: newRun2})
	}
	primary.objects["prod/not-a-run/file"] = []byte("ignore")
	primary.objects["prod/"+oldRun+"/unexpected.txt"] = []byte("ignore")

	useCase := useCaseForTest(t,
		Target{Name: "primary", Prefix: "prod", Store: primary},
		[]Target{
			{Name: "replica-a", Prefix: "prod", Store: replicaA},
			{Name: "replica-b", Prefix: "prod", Store: replicaB},
		},
		retentionEntities.Policy{Enabled: true, Days: 30, MinCount: 2},
		now,
	)
	result, err := useCase.Execute(t.Context())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	oldResult := findRunResult(t, result, oldRun)
	if oldResult.Status != RunStatusDeleted {
		t.Fatalf("old run status = %q, want %q", oldResult.Status, RunStatusDeleted)
	}
	if oldResult.Objects != 9 || oldResult.Bytes != 3*(testDatabaseSize+testGlobalsSize+testManifestSize) {
		t.Fatalf("old run objects/bytes = %d/%d", oldResult.Objects, oldResult.Bytes)
	}
	if result.Kept != 2 {
		t.Fatalf("kept = %d, want 2", result.Kept)
	}
	for _, runID := range []string{newRun1, newRun2} {
		if got := findRunResult(t, result, runID); got.Status != RunStatusKept {
			t.Fatalf("run %s status = %q, want %q", runID, got.Status, RunStatusKept)
		}
	}

	oldKeys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{Prefix: "prod", RunID: oldRun})
	for _, store := range targets {
		for _, key := range []string{oldKeys.Database, oldKeys.Globals, oldKeys.Manifest} {
			if _, exists := store.objects[key]; exists {
				t.Fatalf("%s still contains %s", store.name, key)
			}
		}
	}
	if _, exists := primary.objects["prod/not-a-run/file"]; !exists {
		t.Fatal("unknown key was deleted")
	}
	if _, exists := primary.objects["prod/"+oldRun+"/unexpected.txt"]; !exists {
		t.Fatal("unknown run key was deleted")
	}

	wantDeleteOrder := make([]string, 0, 9)
	for _, store := range []*retentionStore{replicaA, replicaB, primary} {
		for _, kind := range []string{oldKeys.Database, oldKeys.Globals, oldKeys.Manifest} {
			wantDeleteOrder = append(wantDeleteOrder, store.name+":"+kind)
		}
	}
	if !slices.Equal(deleteLog, wantDeleteOrder) {
		t.Fatalf("delete order = %v, want %v", deleteLog, wantDeleteOrder)
	}
}

func TestApplyRetentionKeepsIncompleteReplica(t *testing.T) {
	const (
		oldRun = "20251201T000000Z-aaaaaaaa"
		newRun = "20260110T000000Z-bbbbbbbb"
	)
	now := time.Date(2026, time.January, 15, 0, 0, 0, 0, time.UTC)
	primary := newRetentionStore("primary")
	replica := newRetentionStore("replica")
	deleteLog := make([]string, 0)
	primary.deleteLog = &deleteLog
	replica.deleteLog = &deleteLog
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: newRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: newRun})

	oldKeys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{Prefix: "prod", RunID: oldRun})
	replica.objects[oldKeys.Database] = make([]byte, testDatabaseSize-1)

	useCase := useCaseForTest(t,
		Target{Name: "primary", Prefix: "prod", Store: primary},
		[]Target{{Name: "replica", Prefix: "prod", Store: replica}},
		retentionEntities.Policy{Enabled: true, Days: 30, MinCount: 1},
		now,
	)
	result, err := useCase.Execute(t.Context())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	oldResult := findRunResult(t, result, oldRun)
	if oldResult.Status != RunStatusKept || oldResult.Reason != ReasonIncomplete {
		t.Fatalf("old result = %+v, want kept/incomplete", oldResult)
	}
	if len(deleteLog) != 0 {
		t.Fatalf("deleted %v, want no deletions", deleteLog)
	}
	if _, exists := primary.objects[oldKeys.Database]; !exists {
		t.Fatal("primary object was deleted")
	}
}

func TestApplyRetentionKeepsRunWithExtraReplicaObject(t *testing.T) {
	const (
		oldRun = "20251201T000000Z-aaaaaaaa"
		newRun = "20260110T000000Z-bbbbbbbb"
	)
	now := time.Date(2026, time.January, 15, 0, 0, 0, 0, time.UTC)
	primary := newRetentionStore("primary")
	replica := newRetentionStore("replica")
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: newRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: newRun})

	oldKeys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{Prefix: "prod", RunID: oldRun})
	replica.objects[oldKeys.Globals] = make([]byte, testGlobalsSize)

	useCase := useCaseForTest(t,
		Target{Name: "primary", Prefix: "prod", Store: primary},
		[]Target{{Name: "replica", Prefix: "prod", Store: replica}},
		retentionEntities.Policy{Enabled: true, Days: 30, MinCount: 1},
		now,
	)
	result, err := useCase.Execute(t.Context())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	oldResult := findRunResult(t, result, oldRun)
	if oldResult.Status != RunStatusKept || oldResult.Reason != ReasonIncomplete {
		t.Fatalf("old result = %+v, want kept/incomplete", oldResult)
	}
	if _, exists := primary.objects[oldKeys.Database]; !exists {
		t.Fatal("primary object was deleted")
	}
	if _, exists := replica.objects[oldKeys.Globals]; !exists {
		t.Fatal("replica extra object was deleted")
	}
}

func TestApplyRetentionDryRunDoesNotDelete(t *testing.T) {
	const (
		oldRun = "20251201T000000Z-aaaaaaaa"
		newRun = "20260110T000000Z-bbbbbbbb"
	)
	now := time.Date(2026, time.January, 15, 0, 0, 0, 0, time.UTC)
	primary := newRetentionStore("primary")
	replica := newRetentionStore("replica")
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: newRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: newRun})

	useCase := useCaseForTest(t,
		Target{Name: "primary", Prefix: "prod", Store: primary},
		[]Target{{Name: "replica", Prefix: "prod", Store: replica}},
		retentionEntities.Policy{Enabled: true, Days: 30, MinCount: 1, DryRun: true},
		now,
	)
	result, err := useCase.Execute(t.Context())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	oldResult := findRunResult(t, result, oldRun)
	if oldResult.Status != RunStatusPlanned {
		t.Fatalf("old status = %q, want %q", oldResult.Status, RunStatusPlanned)
	}
	if !result.DryRun {
		t.Fatal("DryRun = false, want true")
	}
	if len(primary.objects) != 4 {
		t.Fatalf("primary objects = %d, want 4", len(primary.objects))
	}
	if len(replica.objects) != 4 {
		t.Fatalf("replica objects = %d, want 4", len(replica.objects))
	}
}

func TestApplyRetentionListingFailureDeletesNothing(t *testing.T) {
	const (
		oldRun = "20251201T000000Z-aaaaaaaa"
		newRun = "20260110T000000Z-bbbbbbbb"
	)
	now := time.Date(2026, time.January, 15, 0, 0, 0, 0, time.UTC)
	primary := newRetentionStore("primary")
	replica := newRetentionStore("replica")
	replica.listErr = errors.New("injected list failure")
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: newRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: newRun})

	useCase := useCaseForTest(t,
		Target{Name: "primary", Prefix: "prod", Store: primary},
		[]Target{{Name: "replica", Prefix: "prod", Store: replica}},
		retentionEntities.Policy{Enabled: true, Days: 30, MinCount: 1},
		now,
	)
	_, err := useCase.Execute(t.Context())
	if !errors.Is(err, retentionErrors.ErrRetention) {
		t.Fatalf("Execute() error = %v, want ErrRetention", err)
	}
	if len(primary.objects) != 4 {
		t.Fatalf("primary objects = %d, want 4", len(primary.objects))
	}
}

func TestApplyRetentionDeletionFailureLeavesPrimary(t *testing.T) {
	const (
		oldRun = "20251201T000000Z-aaaaaaaa"
		newRun = "20260110T000000Z-bbbbbbbb"
	)
	now := time.Date(2026, time.January, 15, 0, 0, 0, 0, time.UTC)
	primary := newRetentionStore("primary")
	replica := newRetentionStore("replica")
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: primary, Prefix: "prod", RunID: newRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: oldRun})
	seedCompleteRun(seedCompleteRunArgs{Store: replica, Prefix: "prod", RunID: newRun})

	oldKeys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{Prefix: "prod", RunID: oldRun})
	replica.deleteErrKey = oldKeys.Database

	useCase := useCaseForTest(t,
		Target{Name: "primary", Prefix: "prod", Store: primary},
		[]Target{{Name: "replica", Prefix: "prod", Store: replica}},
		retentionEntities.Policy{Enabled: true, Days: 30, MinCount: 1},
		now,
	)
	result, err := useCase.Execute(t.Context())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}

	oldResult := findRunResult(t, result, oldRun)
	if oldResult.Status != RunStatusFailed {
		t.Fatalf("old status = %q, want %q", oldResult.Status, RunStatusFailed)
	}
	if oldResult.Target != "replica" {
		t.Fatalf("failed target = %q, want replica", oldResult.Target)
	}
	if !result.HasFailures() {
		t.Fatal("HasFailures() = false, want true")
	}
	for _, key := range []string{oldKeys.Database, oldKeys.Manifest} {
		if _, exists := primary.objects[key]; !exists {
			t.Fatalf("primary key %s was deleted", key)
		}
	}
}

func TestApplyRetentionDisabledDoesNothing(t *testing.T) {
	primary := newRetentionStore("primary")
	replica := newRetentionStore("replica")
	useCase := useCaseForTest(t,
		Target{Name: "primary", Prefix: "prod", Store: primary},
		[]Target{{Name: "replica", Prefix: "prod", Store: replica}},
		retentionEntities.Policy{Enabled: false},
		time.Now(),
	)
	result, err := useCase.Execute(t.Context())
	if err != nil {
		t.Fatalf("Execute() error = %v", err)
	}
	if result.Enabled {
		t.Fatal("Enabled = true, want false")
	}
	if primary.listCalls != 0 || replica.listCalls != 0 {
		t.Fatal("disabled retention listed objects")
	}
}

func findRunResult(t *testing.T, result Result, runID string) RunResult {
	t.Helper()

	index := slices.IndexFunc(result.Runs, func(run RunResult) bool {
		return run.RunID == runID
	})
	if index < 0 {
		t.Fatalf("run %s not found in result", runID)
	}

	return result.Runs[index]
}
