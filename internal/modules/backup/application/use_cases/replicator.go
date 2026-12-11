package use_cases

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"

	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
	backupErrors "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/errors"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
)

const (
	listPageSize              = 1000
	defaultReplicaConcurrency = 4
	maxReplicaConcurrency     = 64
)

// ReplicaTarget is one configured replica store.
type ReplicaTarget struct {
	// Name identifies the target in diagnostics.
	Name string

	// Prefix is the target's object namespace.
	Prefix string

	// Store receives the copied objects.
	Store sharedDefinitions.ObjectStore
}

// ReplicateRunArgs describes one run repair.
type ReplicateRunArgs struct {
	// RunID identifies the committed run.
	RunID string

	// SourcePrefix is the primary target's object namespace.
	SourcePrefix string

	// Source is the committed primary store.
	Source sharedDefinitions.ObjectStore

	// Targets are the replica stores to repair.
	Targets []ReplicaTarget

	// DryRun reports the copy plan without writing.
	DryRun bool

	// Concurrency bounds simultaneous object copies per target.
	Concurrency int
}

// ReplicateRun copies a committed run from the primary to every replica
// target. A target failure does not stop the remaining targets.
func ReplicateRun(
	ctx context.Context,
	args ReplicateRunArgs,
) (backupDTO.ReplicateRunResult, error) {
	if err := runid.Validate(args.RunID); err != nil {
		return backupDTO.ReplicateRunResult{}, fmt.Errorf("%w: %w", backupErrors.ErrInvalidBackup, err)
	}
	if args.Source == nil {
		return backupDTO.ReplicateRunResult{}, fmt.Errorf("%w: primary store is required", backupErrors.ErrInvalidBackup)
	}
	if args.Concurrency <= 0 {
		args.Concurrency = defaultReplicaConcurrency
	}
	args.Concurrency = min(args.Concurrency, maxReplicaConcurrency)

	sourceKeys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: args.SourcePrefix,
		RunID:  args.RunID,
	})
	objects, err := listRunObjects(listRunObjectsArgs{
		Context: ctx,
		Store:   args.Source,
		Base:    sourceKeys.Base,
	})
	if err != nil {
		return backupDTO.ReplicateRunResult{}, fmt.Errorf(
			"%w: listing primary run %s: %w",
			backupErrors.ErrInvalidBackup,
			args.RunID,
			err,
		)
	}
	if err := validateRunKeys(validateRunKeysArgs{
		RunID:   args.RunID,
		Objects: objects,
		Keys:    sourceKeys,
	}); err != nil {
		return backupDTO.ReplicateRunResult{}, err
	}

	if _, err := sourceObject(sourceObjectArgs{
		Objects: objects,
		Key:     sourceKeys.Database,
	}); err != nil {
		return backupDTO.ReplicateRunResult{}, fmt.Errorf(
			"%w: primary run %s is incomplete: %w",
			backupErrors.ErrInvalidBackup,
			args.RunID,
			err,
		)
	}
	if _, err := sourceObject(sourceObjectArgs{
		Objects: objects,
		Key:     sourceKeys.Manifest,
	}); err != nil {
		return backupDTO.ReplicateRunResult{}, fmt.Errorf(
			"%w: primary run %s is incomplete: %w",
			backupErrors.ErrInvalidBackup,
			args.RunID,
			err,
		)
	}

	result := backupDTO.ReplicateRunResult{
		RunID:   args.RunID,
		DryRun:  args.DryRun,
		Targets: make([]backupDTO.ReplicaTargetResult, 0, len(args.Targets)),
	}
	for _, target := range args.Targets {
		result.Targets = append(result.Targets, replicateTarget(replicateTargetArgs{
			Context:     ctx,
			RunID:       args.RunID,
			Source:      args.Source,
			SourceBase:  sourceKeys.Base,
			ManifestKey: sourceKeys.Manifest,
			Objects:     objects,
			Target:      target,
			DryRun:      args.DryRun,
			Concurrency: args.Concurrency,
		}))
	}

	return result, nil
}

// listRunObjectsArgs holds the inputs for listRunObjects.
type listRunObjectsArgs struct {
	Context context.Context
	Store   sharedDefinitions.ObjectStore
	Base    string
}

// listRunObjects returns every object under one run prefix.
func listRunObjects(args listRunObjectsArgs) ([]sharedDefinitions.ListedObject, error) {
	prefix := args.Base + "/"
	objects := make([]sharedDefinitions.ListedObject, 0, 4)
	token := ""

	for {
		page, err := args.Store.List(args.Context, sharedDefinitions.ListRequest{
			Prefix:  prefix,
			Token:   token,
			MaxKeys: listPageSize,
		})
		if err != nil {
			return nil, err
		}
		for _, object := range page.Objects {
			if !strings.HasPrefix(object.Key, prefix) {
				return nil, fmt.Errorf("store returned key %q outside prefix %q", object.Key, prefix)
			}
			objects = append(objects, object)
		}
		if page.NextToken == "" {
			return objects, nil
		}
		if page.NextToken == token {
			return nil, fmt.Errorf("store returned a repeated listing token")
		}
		token = page.NextToken
	}
}

// validateRunKeysArgs holds the inputs for validateRunKeys.
type validateRunKeysArgs struct {
	RunID   string
	Objects []sharedDefinitions.ListedObject
	Keys    domainManifest.ObjectKeys
}

// validateRunKeys rejects object keys that are not canonical for the run and
// repeated canonical keys. The optional globals object may be absent.
func validateRunKeys(args validateRunKeysArgs) error {
	canonical := map[string]struct{}{
		args.Keys.Database: {},
		args.Keys.Globals:  {},
		args.Keys.Manifest: {},
	}

	seen := make(map[string]struct{}, len(args.Objects))
	for _, object := range args.Objects {
		if _, ok := canonical[object.Key]; !ok {
			return fmt.Errorf(
				"%w: run %s contains unexpected object key %q",
				backupErrors.ErrInvalidBackup,
				args.RunID,
				object.Key,
			)
		}
		if _, duplicate := seen[object.Key]; duplicate {
			return fmt.Errorf(
				"%w: run %s lists object key %q more than once",
				backupErrors.ErrInvalidBackup,
				args.RunID,
				object.Key,
			)
		}
		seen[object.Key] = struct{}{}
	}

	return nil
}

// replicateTargetArgs holds the inputs for replicateTarget.
type replicateTargetArgs struct {
	Context     context.Context
	RunID       string
	Source      sharedDefinitions.ObjectStore
	SourceBase  string
	ManifestKey string
	Objects     []sharedDefinitions.ListedObject
	Target      ReplicaTarget
	DryRun      bool
	Concurrency int
}

// replicateTarget repairs one replica target and reports its outcome.
func replicateTarget(args replicateTargetArgs) backupDTO.ReplicaTargetResult {
	result := backupDTO.ReplicaTargetResult{
		Target:         args.Target.Name,
		Status:         backupDTO.ReplicaStatusComplete,
		ObjectsCopied:  make([]string, 0),
		ObjectsPending: make([]string, 0),
	}

	targetKeys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: args.Target.Prefix,
		RunID:  args.RunID,
	})
	targetBase := targetKeys.Base

	dataPending, manifestPending, err := planTargetCopies(planTargetCopiesArgs{
		Context:     args.Context,
		Store:       args.Target.Store,
		SourceBase:  args.SourceBase,
		TargetBase:  targetBase,
		ManifestKey: args.ManifestKey,
		Objects:     args.Objects,
	})
	if err != nil {
		result.Status = backupDTO.ReplicaStatusFailed
		result.Error = err.Error()
		return result
	}

	if len(dataPending) == 0 && !manifestPending {
		return result
	}
	if args.DryRun {
		result.Status = backupDTO.ReplicaStatusPlanned
		for _, object := range dataPending {
			result.ObjectsPending = append(result.ObjectsPending, object.targetKey)
		}
		if manifestPending {
			result.ObjectsPending = append(result.ObjectsPending, targetKeys.Manifest)
		}
		return result
	}

	copied, bytesCopied, copyErr := copyObjects(copyObjectsArgs{
		Context:     args.Context,
		Source:      args.Source,
		Target:      args.Target.Store,
		RunID:       args.RunID,
		Objects:     dataPending,
		Concurrency: args.Concurrency,
	})
	result.ObjectsCopied = append(result.ObjectsCopied, copied...)
	result.BytesCopied += bytesCopied
	if copyErr != nil {
		result.Status = backupDTO.ReplicaStatusFailed
		result.Error = copyErr.Error()
		return result
	}

	if manifestPending {
		source, err := sourceObject(sourceObjectArgs{
			Objects: args.Objects,
			Key:     args.ManifestKey,
		})
		if err != nil {
			result.Status = backupDTO.ReplicaStatusFailed
			result.Error = err.Error()
			return result
		}
		planned := plannedObject{
			sourceKey: args.ManifestKey,
			targetKey: targetKeys.Manifest,
			size:      source.Size,
		}
		copiedManifest, manifestBytes, err := copyObjects(copyObjectsArgs{
			Context:     args.Context,
			Source:      args.Source,
			Target:      args.Target.Store,
			RunID:       args.RunID,
			Objects:     []plannedObject{planned},
			Concurrency: 1,
		})
		result.ObjectsCopied = append(result.ObjectsCopied, copiedManifest...)
		result.BytesCopied += manifestBytes
		if err != nil {
			result.Status = backupDTO.ReplicaStatusFailed
			result.Error = err.Error()
			return result
		}
	}

	result.Status = backupDTO.ReplicaStatusRepaired
	return result
}

// sourceObjectArgs holds the inputs for sourceObject.
type sourceObjectArgs struct {
	Objects []sharedDefinitions.ListedObject
	Key     string
}

// sourceObject finds one listed source object.
func sourceObject(args sourceObjectArgs) (sharedDefinitions.ListedObject, error) {
	for _, object := range args.Objects {
		if object.Key == args.Key {
			return object, nil
		}
	}

	return sharedDefinitions.ListedObject{}, fmt.Errorf("source object %q is missing", args.Key)
}

// planTargetCopiesArgs holds the inputs for planTargetCopies.
type planTargetCopiesArgs struct {
	Context     context.Context
	Store       sharedDefinitions.ObjectStore
	SourceBase  string
	TargetBase  string
	ManifestKey string
	Objects     []sharedDefinitions.ListedObject
}

// plannedObject is one source object that a target does not hold.
type plannedObject struct {
	sourceKey string
	targetKey string
	size      int64
}

// planTargetCopies compares source objects against a target and returns the
// data objects that need copying plus whether the manifest is missing.
func planTargetCopies(
	args planTargetCopiesArgs,
) ([]plannedObject, bool, error) {
	prefix := args.SourceBase + "/"
	data := make([]plannedObject, 0, len(args.Objects))
	manifestPending := false

	for _, object := range args.Objects {
		suffix, found := strings.CutPrefix(object.Key, prefix)
		if !found {
			return nil, false, fmt.Errorf("source key %q does not belong to run prefix %q", object.Key, prefix)
		}
		isManifest := object.Key == args.ManifestKey
		stat, err := args.Store.Stat(args.Context, sharedDefinitions.StatRequest{
			Key: args.TargetBase + "/" + suffix,
		})
		if err != nil && !errors.Is(err, sharedErrors.ErrObjectNotFound) {
			return nil, false, fmt.Errorf("inspecting %q: %w", object.Key, err)
		}
		exists := err == nil
		if exists && stat.Size == object.Size {
			continue
		}
		if isManifest {
			manifestPending = true
			continue
		}
		data = append(data, plannedObject{
			sourceKey: object.Key,
			targetKey: args.TargetBase + "/" + suffix,
			size:      object.Size,
		})
	}

	return data, manifestPending, nil
}

// copyObjectsArgs holds the inputs for copyObjects.
type copyObjectsArgs struct {
	Context     context.Context
	Source      sharedDefinitions.ObjectStore
	Target      sharedDefinitions.ObjectStore
	RunID       string
	Objects     []plannedObject
	Concurrency int
}

// copyObjects copies objects with bounded concurrency. It returns the keys
// copied before any failure so partial repairs are still reported.
func copyObjects(
	args copyObjectsArgs,
) ([]string, int64, error) {
	if len(args.Objects) == 0 {
		return nil, 0, nil
	}

	concurrency := max(1, min(args.Concurrency, maxReplicaConcurrency))
	semaphore := make(chan struct{}, concurrency)
	var waitGroup sync.WaitGroup
	var mutex sync.Mutex
	var copied []string
	var bytesCopied int64
	var failures []error

	for _, object := range args.Objects {
		waitGroup.Go(func() {
			semaphore <- struct{}{}
			defer func() { <-semaphore }()

			size, err := copyObject(copyObjectArgs{
				Context:   args.Context,
				Source:    args.Source,
				Target:    args.Target,
				RunID:     args.RunID,
				SourceKey: object.sourceKey,
				TargetKey: object.targetKey,
				Size:      object.size,
			})

			mutex.Lock()
			defer mutex.Unlock()
			if err != nil {
				failures = append(failures, err)
				return
			}
			copied = append(copied, object.targetKey)
			bytesCopied += size
		})
	}
	waitGroup.Wait()

	return copied, bytesCopied, errors.Join(failures...)
}

// copyObjectArgs holds the inputs for copyObject.
type copyObjectArgs struct {
	Context   context.Context
	Source    sharedDefinitions.ObjectStore
	Target    sharedDefinitions.ObjectStore
	RunID     string
	SourceKey string
	TargetKey string
	Size      int64
}

// copyObject streams one object from the source to the target.
func copyObject(args copyObjectArgs) (int64, error) {
	download, err := args.Source.Get(args.Context, sharedDefinitions.GetRequest{Key: args.SourceKey})
	if err != nil {
		return 0, fmt.Errorf("reading %q: %w", args.SourceKey, err)
	}

	upload, putErr := args.Target.Put(args.Context, sharedDefinitions.PutRequest{
		Key:  args.TargetKey,
		Body: download.Body,
		Metadata: map[string]string{
			"run_id": args.RunID,
			"kind":   objectKind(args.SourceKey),
		},
	})
	closeErr := download.Body.Close()

	if putErr != nil {
		return 0, fmt.Errorf("writing %q: %w", args.TargetKey, putErr)
	}
	if closeErr != nil {
		return 0, fmt.Errorf("closing %q: %w", args.SourceKey, closeErr)
	}
	if args.Size >= 0 && upload.Size != args.Size {
		return 0, fmt.Errorf(
			"copied %q is %d bytes, want %d",
			args.TargetKey,
			upload.Size,
			args.Size,
		)
	}

	return upload.Size, nil
}

// objectKind derives the manifest object kind from an object key.
func objectKind(key string) string {
	return domainManifest.ObjectKindForKey(key)
}
