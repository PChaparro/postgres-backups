// Package use_cases implements retention orchestration.
package use_cases

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"

	retentionEntities "github.com/PChaparro/postgres-backups/internal/modules/retention/domain/entities"
	retentionErrors "github.com/PChaparro/postgres-backups/internal/modules/retention/domain/errors"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
)

const listPageSize = 1000

const (
	// RunStatusDeleted means the run was deleted from every target.
	RunStatusDeleted = "deleted"

	// RunStatusPlanned means a dry run identified the run for deletion.
	RunStatusPlanned = "planned"

	// RunStatusKept means the run was not deleted.
	RunStatusKept = "kept"

	// RunStatusFailed means deletion failed on one target.
	RunStatusFailed = "failed"
)

const (
	// ReasonIncomplete means the run is missing required objects in a target.
	ReasonIncomplete = "incomplete"

	// ReasonMinimum means the run is protected by the minimum count.
	ReasonMinimum = "minimum"

	// ReasonNewer means the run is newer than the retention cutoff.
	ReasonNewer = "newer"
)

// Target describes one storage destination used by retention.
type Target struct {
	// Name identifies the target in diagnostics.
	Name string

	// Prefix is the target object namespace.
	Prefix string

	// Store provides object listing and deletion.
	Store sharedDefinitions.ObjectStore
}

// NewApplyRetentionUseCaseArgs holds the boundaries for ApplyRetentionUseCase.
type NewApplyRetentionUseCaseArgs struct {
	// Primary is the authoritative backup target.
	Primary Target

	// Replicas are the configured replica targets.
	Replicas []Target

	// Policy controls age, minimum count, and dry-run behavior.
	Policy retentionEntities.Policy
}

// ApplyRetentionUseCase deletes expired runs that are complete in every target.
type ApplyRetentionUseCase struct {
	primary  Target
	replicas []Target
	policy   retentionEntities.Policy
	now      func() time.Time
}

// NewApplyRetentionUseCase builds a retention use case.
func NewApplyRetentionUseCase(args NewApplyRetentionUseCaseArgs) *ApplyRetentionUseCase {
	return &ApplyRetentionUseCase{
		primary:  args.Primary,
		replicas: args.Replicas,
		policy:   args.Policy,
		now:      time.Now,
	}
}

// RunResult reports the outcome of one run considered by retention.
type RunResult struct {
	RunID   string `json:"run_id"`
	Status  string `json:"status"`
	Reason  string `json:"reason,omitempty"`
	Target  string `json:"target,omitempty"`
	Objects int    `json:"objects"`
	Bytes   int64  `json:"bytes"`
	Error   string `json:"error,omitempty"`
}

// Result summarizes one retention pass.
type Result struct {
	Enabled bool        `json:"enabled"`
	DryRun  bool        `json:"dry_run"`
	Kept    int         `json:"kept"`
	Runs    []RunResult `json:"runs"`
}

// HasFailures reports whether any run failed to delete.
func (result Result) HasFailures() bool {
	for _, run := range result.Runs {
		if run.Status == RunStatusFailed {
			return true
		}
	}

	return false
}

// Execute deletes expired, complete runs and reports every decision.
func (useCase *ApplyRetentionUseCase) Execute(ctx context.Context) (Result, error) {
	result := Result{
		Enabled: useCase.policy.Enabled,
		DryRun:  useCase.policy.DryRun,
	}
	if !useCase.policy.Enabled {
		return result, nil
	}
	if err := useCase.policy.Validate(); err != nil {
		return result, fmt.Errorf("%w: %w", retentionErrors.ErrRetention, err)
	}

	primary, err := listInventory(ctx, useCase.primary)
	if err != nil {
		return result, fmt.Errorf(
			"%w: listing primary %q: %w",
			retentionErrors.ErrRetention,
			useCase.primary.Name,
			err,
		)
	}

	replicas := make([]targetInventory, 0, len(useCase.replicas))
	for _, replica := range useCase.replicas {
		inventory, err := listInventory(ctx, replica)
		if err != nil {
			return result, fmt.Errorf(
				"%w: listing replica %q: %w",
				retentionErrors.ErrRetention,
				replica.Name,
				err,
			)
		}
		replicas = append(replicas, inventory)
	}

	runIDs := make([]string, 0, len(primary.Runs))
	for runID, run := range primary.Runs {
		if hasManifest(run) {
			runIDs = append(runIDs, runID)
		}
	}
	slices.Sort(runIDs)

	completeRuns := make([]runRecord, 0, len(runIDs))
	for _, runID := range runIDs {
		run := primary.Runs[runID]
		if !isRunComplete(isRunCompleteArgs{
			RunID:    runID,
			Primary:  primary,
			Replicas: replicas,
		}) {
			result.Runs = append(result.Runs, keptResult(keptResultArgs{RunID: runID, Reason: ReasonIncomplete}))
			continue
		}
		completeRuns = append(completeRuns, run)
	}

	slices.SortFunc(completeRuns, func(left, right runRecord) int {
		return strings.Compare(right.RunID, left.RunID)
	})

	cutoff := useCase.policy.Cutoff(useCase.now())
	order := make([]targetInventory, 0, len(replicas)+1)
	order = append(order, replicas...)
	order = append(order, primary)

	for rank, run := range completeRuns {
		if rank < useCase.policy.MinCount {
			result.Runs = append(result.Runs, keptResult(keptResultArgs{RunID: run.RunID, Reason: ReasonMinimum}))
			continue
		}

		createdAt, err := runid.Timestamp(run.RunID)
		if err != nil {
			return result, fmt.Errorf(
				"%w: parsing run %q: %w",
				retentionErrors.ErrRetention,
				run.RunID,
				err,
			)
		}
		if !createdAt.Before(cutoff) {
			result.Runs = append(result.Runs, keptResult(keptResultArgs{RunID: run.RunID, Reason: ReasonNewer}))
			continue
		}

		result.Runs = append(result.Runs, useCase.deleteRun(deleteRunArgs{
			Context: ctx,
			Run:     run,
			Targets: order,
		}))
	}

	for _, run := range result.Runs {
		if run.Status == RunStatusKept {
			result.Kept++
		}
	}

	return result, nil
}

// keptResultArgs holds the inputs for keptResult.
type keptResultArgs struct {
	RunID  string
	Reason string
}

// keptResult builds a non-deletion result.
func keptResult(args keptResultArgs) RunResult {
	return RunResult{
		RunID:  args.RunID,
		Status: RunStatusKept,
		Reason: args.Reason,
	}
}

// runRecord holds the canonical object sizes for one run in one target.
type runRecord struct {
	RunID   string
	Objects map[string]int64
}

// targetInventory holds the canonical runs found in one target.
type targetInventory struct {
	Target Target
	Runs   map[string]runRecord
}

// listInventory lists every canonical object in one target.
func listInventory(
	ctx context.Context,
	target Target,
) (targetInventory, error) {
	prefix := targetPrefix(target.Prefix)
	inventory := targetInventory{
		Target: target,
		Runs:   make(map[string]runRecord),
	}
	token := ""

	for {
		page, err := target.Store.List(ctx, sharedDefinitions.ListRequest{
			Prefix:  prefix,
			Token:   token,
			MaxKeys: listPageSize,
		})
		if err != nil {
			return targetInventory{}, err
		}
		for _, object := range page.Objects {
			runID, kind, ok := parseObjectKey(parseObjectKeyArgs{
				Key:    object.Key,
				Prefix: prefix,
			})
			if !ok {
				continue
			}
			run, exists := inventory.Runs[runID]
			if !exists {
				run = runRecord{
					RunID:   runID,
					Objects: make(map[string]int64),
				}
			}
			run.Objects[kind] = object.Size
			inventory.Runs[runID] = run
		}
		if page.NextToken == "" {
			return inventory, nil
		}
		if page.NextToken == token {
			return targetInventory{}, fmt.Errorf("store returned a repeated listing token")
		}
		token = page.NextToken
	}
}

// parseObjectKeyArgs holds the inputs for parseObjectKey.
type parseObjectKeyArgs struct {
	Key    string
	Prefix string
}

// parseObjectKey extracts a run ID and object kind from a canonical key.
func parseObjectKey(args parseObjectKeyArgs) (string, string, bool) {
	rest, found := strings.CutPrefix(args.Key, args.Prefix)
	if !found {
		return "", "", false
	}
	parts := strings.Split(rest, "/")
	if len(parts) != 2 {
		return "", "", false
	}
	runID := parts[0]
	if err := runid.Validate(runID); err != nil {
		return "", "", false
	}

	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: strings.Trim(args.Prefix, "/"),
		RunID:  runID,
	})
	var kind string
	switch args.Key {
	case keys.Database:
		kind = domainManifest.ObjectKindDatabase
	case keys.Globals:
		kind = domainManifest.ObjectKindGlobals
	case keys.Manifest:
		kind = domainManifest.ObjectKindManifest
	default:
		return "", "", false
	}

	return runID, kind, true
}

// targetPrefix returns the exact listing prefix for one target.
func targetPrefix(prefix string) string {
	normalized := strings.Trim(strings.TrimSpace(prefix), "/")
	if normalized == "" {
		return ""
	}

	return normalized + "/"
}

// hasManifest reports whether a run has its commit marker.
func hasManifest(run runRecord) bool {
	_, exists := run.Objects[domainManifest.ObjectKindManifest]
	return exists
}

// isRunCompleteArgs holds the inputs for isRunComplete.
type isRunCompleteArgs struct {
	RunID    string
	Primary  targetInventory
	Replicas []targetInventory
}

// isRunComplete reports whether every primary object exists in every replica.
func isRunComplete(args isRunCompleteArgs) bool {
	primaryRun, exists := args.Primary.Runs[args.RunID]
	if !exists {
		return false
	}
	if _, exists := primaryRun.Objects[domainManifest.ObjectKindDatabase]; !exists {
		return false
	}
	if _, exists := primaryRun.Objects[domainManifest.ObjectKindManifest]; !exists {
		return false
	}

	for _, replica := range args.Replicas {
		replicaRun, exists := replica.Runs[args.RunID]
		if !exists {
			return false
		}
		if len(replicaRun.Objects) != len(primaryRun.Objects) {
			return false
		}
		for kind, size := range primaryRun.Objects {
			replicaSize, exists := replicaRun.Objects[kind]
			if !exists || replicaSize != size {
				return false
			}
		}
		for kind := range replicaRun.Objects {
			if _, exists := primaryRun.Objects[kind]; !exists {
				return false
			}
		}
	}

	return true
}

// deleteRunArgs holds the inputs for deleteRun.
type deleteRunArgs struct {
	Context context.Context
	Run     runRecord
	Targets []targetInventory
}

// deleteRun deletes one run from replicas first and the primary last.
func (useCase *ApplyRetentionUseCase) deleteRun(args deleteRunArgs) RunResult {
	status := RunStatusDeleted
	if useCase.policy.DryRun {
		status = RunStatusPlanned
	}
	result := RunResult{
		RunID:  args.Run.RunID,
		Status: status,
	}
	kinds := deletionKinds(args.Run)

	for _, target := range args.Targets {
		keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
			Prefix: target.Target.Prefix,
			RunID:  args.Run.RunID,
		})
		run, exists := target.Runs[args.Run.RunID]
		if !exists {
			result.Status = RunStatusFailed
			result.Target = target.Target.Name
			result.Error = fmt.Sprintf("run %q is missing from target", args.Run.RunID)
			return result
		}

		for _, kind := range kinds {
			size, exists := run.Objects[kind]
			if !exists {
				result.Status = RunStatusFailed
				result.Target = target.Target.Name
				result.Error = fmt.Sprintf("object %q is missing from target", kind)
				return result
			}
			if !useCase.policy.DryRun {
				if err := target.Target.Store.Delete(args.Context, sharedDefinitions.DeleteRequest{
					Key: objectKey(objectKeyArgs{Keys: keys, Kind: kind}),
				}); err != nil {
					result.Status = RunStatusFailed
					result.Target = target.Target.Name
					result.Error = err.Error()
					return result
				}
			}
			result.Objects++
			result.Bytes += size
		}
	}

	return result
}

// deletionKinds returns data objects first and the manifest last.
func deletionKinds(run runRecord) []string {
	kinds := make([]string, 0, 3)
	kinds = append(kinds, domainManifest.ObjectKindDatabase)
	if _, exists := run.Objects[domainManifest.ObjectKindGlobals]; exists {
		kinds = append(kinds, domainManifest.ObjectKindGlobals)
	}
	kinds = append(kinds, domainManifest.ObjectKindManifest)

	return kinds
}

// objectKeyArgs holds the inputs for objectKey.
type objectKeyArgs struct {
	Keys domainManifest.ObjectKeys
	Kind string
}

// objectKey maps an object kind to its canonical key.
func objectKey(args objectKeyArgs) string {
	switch args.Kind {
	case domainManifest.ObjectKindDatabase:
		return args.Keys.Database
	case domainManifest.ObjectKindGlobals:
		return args.Keys.Globals
	case domainManifest.ObjectKindManifest:
		return args.Keys.Manifest
	default:
		return ""
	}
}
