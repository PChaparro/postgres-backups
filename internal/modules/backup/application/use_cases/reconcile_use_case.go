package use_cases

import (
	"context"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"

	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
	backupErrors "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/errors"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
)

// ReconcileUseCase repairs recent runs that are incomplete in any replica.
type ReconcileUseCase struct {
	source       sharedDefinitions.ObjectStore
	sourcePrefix string
	replicas     []ReplicaTarget
	now          func() time.Time
}

// NewReconcileUseCaseArgs holds the boundaries for ReconcileUseCase.
type NewReconcileUseCaseArgs struct {
	// Source is the committed primary store.
	Source sharedDefinitions.ObjectStore

	// SourcePrefix is the primary target's object namespace.
	SourcePrefix string

	// Replicas are the selected replica targets.
	Replicas []ReplicaTarget
}

// NewReconcileUseCase builds a reconciliation use case.
func NewReconcileUseCase(args NewReconcileUseCaseArgs) *ReconcileUseCase {
	return &ReconcileUseCase{
		source:       args.Source,
		sourcePrefix: args.SourcePrefix,
		replicas:     args.Replicas,
		now:          time.Now,
	}
}

// Execute repairs up to limit runs committed within the since window.
func (useCase *ReconcileUseCase) Execute(
	ctx context.Context,
	request backupDTO.ReconcileRequest,
) (backupDTO.ReconcileResult, error) {
	runs, err := discoverRuns(discoverRunsArgs{
		Context: ctx,
		Store:   useCase.source,
		Prefix:  useCase.sourcePrefix,
		Since:   request.Since,
		Limit:   request.Limit,
		Now:     useCase.now(),
	})
	if err != nil {
		return backupDTO.ReconcileResult{}, fmt.Errorf(
			"%w: listing primary manifests: %w",
			backupErrors.ErrInvalidBackup,
			err,
		)
	}

	result := backupDTO.ReconcileResult{
		Since: request.Since.String(),
		Limit: request.Limit,
		Runs:  make([]backupDTO.ReconcileRunResult, 0, len(runs)),
	}
	for _, run := range runs {
		if err := ctx.Err(); err != nil {
			return result, err
		}

		repair, repairErr := ReplicateRun(ctx, ReplicateRunArgs{
			RunID:        run.RunID,
			SourcePrefix: useCase.sourcePrefix,
			Source:       useCase.source,
			Targets:      useCase.replicas,
			DryRun:       request.DryRun,
			Concurrency:  request.Concurrency,
		})
		runResult := backupDTO.ReconcileRunResult{
			RunID:       run.RunID,
			ManifestKey: run.ManifestKey,
			Targets:     repair.Targets,
		}
		if repairErr != nil {
			runResult.Error = repairErr.Error()
		}
		result.Runs = append(result.Runs, runResult)
	}

	return result, nil
}

// runRef identifies one committed run discovered in the primary.
type runRef struct {
	RunID       string
	ManifestKey string
}

// discoverRunsArgs holds the inputs for discoverRuns.
type discoverRunsArgs struct {
	Context context.Context
	Store   sharedDefinitions.ObjectStore
	Prefix  string
	Since   time.Duration
	Limit   int
	Now     time.Time
}

// discoverRuns returns the newest manifest keys committed within the window,
// capped at limit.
func discoverRuns(args discoverRunsArgs) ([]runRef, error) {
	scanPrefix := strings.Trim(strings.TrimSpace(args.Prefix), "/")
	if scanPrefix != "" {
		scanPrefix += "/"
	}
	startAfter := scanPrefix + args.Now.UTC().Add(-args.Since).Format("20060102T150405Z")

	seen := make(map[string]struct{})
	runs := make([]runRef, 0, args.Limit)
	token := ""
	firstPage := true

	for {
		request := sharedDefinitions.ListRequest{
			Prefix:  scanPrefix,
			Token:   token,
			MaxKeys: listPageSize,
		}
		if firstPage {
			request.StartAfter = startAfter
		}
		page, err := args.Store.List(args.Context, request)
		if err != nil {
			return nil, err
		}
		for _, object := range page.Objects {
			run, ok := parseRunObject(parseRunObjectArgs{
				Key:    object.Key,
				Prefix: args.Prefix,
			})
			if !ok {
				continue
			}
			if _, exists := seen[run.RunID]; exists {
				continue
			}
			seen[run.RunID] = struct{}{}
			runs = append(runs, run)
		}
		if page.NextToken == "" {
			break
		}
		if page.NextToken == token {
			return nil, fmt.Errorf("store returned a repeated listing token")
		}
		token = page.NextToken
		firstPage = false
	}

	slices.SortFunc(runs, func(left, right runRef) int {
		return strings.Compare(right.RunID, left.RunID)
	})
	if args.Limit > 0 && len(runs) > args.Limit {
		runs = runs[:args.Limit]
	}

	return runs, nil
}

// parseRunObjectArgs holds the inputs for parseRunObject.
type parseRunObjectArgs struct {
	Key    string
	Prefix string
}

// parseRunObject extracts a run ID from a manifest key, rejecting keys that do
// not match the canonical layout.
func parseRunObject(args parseRunObjectArgs) (runRef, bool) {
	if !strings.HasSuffix(args.Key, "/manifest.json.age") {
		return runRef{}, false
	}
	base := strings.TrimSuffix(args.Key, "/manifest.json.age")
	runID := path.Base(base)
	if err := runid.Validate(runID); err != nil {
		return runRef{}, false
	}

	expected := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: args.Prefix,
		RunID:  runID,
	})
	if args.Key != expected.Manifest {
		return runRef{}, false
	}

	return runRef{RunID: runID, ManifestKey: args.Key}, true
}
