package cli

import (
	"context"

	backupUseCases "github.com/PChaparro/postgres-backups/internal/modules/backup/application/use_cases"
	retentionUseCases "github.com/PChaparro/postgres-backups/internal/modules/retention/application/use_cases"
	retentionEntities "github.com/PChaparro/postgres-backups/internal/modules/retention/domain/entities"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	"go.uber.org/zap"
)

// applyRetentionArgs holds the inputs for applyRetention.
type applyRetentionArgs struct {
	Context  context.Context
	Logger   *logging.Logger
	Command  string
	Policy   config.Retention
	Primary  retentionUseCases.Target
	Replicas []retentionUseCases.Target
}

// applyRetention runs best-effort retention and never changes the command
// outcome. Listing errors prevent deletion inside the use case.
func applyRetention(args applyRetentionArgs) {
	if !args.Policy.Enabled {
		return
	}

	useCase := retentionUseCases.NewApplyRetentionUseCase(retentionUseCases.NewApplyRetentionUseCaseArgs{
		Primary:  args.Primary,
		Replicas: args.Replicas,
		Policy: retentionEntities.Policy{
			Enabled:  args.Policy.Enabled,
			Days:     args.Policy.Days,
			MinCount: args.Policy.MinCount,
			DryRun:   args.Policy.DryRun,
		},
	})
	result, err := useCase.Execute(args.Context)
	if err != nil {
		args.Logger.Error(
			"retention failed",
			zap.String("command", args.Command),
			zap.String("outcome", "failed"),
			zap.String("error", err.Error()),
		)
		return
	}

	deleted := 0
	planned := 0
	for _, run := range result.Runs {
		switch run.Status {
		case retentionUseCases.RunStatusDeleted:
			deleted++
			args.Logger.Info(
				"retention run deleted",
				zap.String("command", args.Command),
				zap.String("run_id", run.RunID),
				zap.String("outcome", run.Status),
				zap.Int("objects", run.Objects),
				zap.Int64("bytes", run.Bytes),
			)
		case retentionUseCases.RunStatusPlanned:
			planned++
			args.Logger.Info(
				"retention run planned",
				zap.String("command", args.Command),
				zap.String("run_id", run.RunID),
				zap.String("outcome", run.Status),
				zap.Int("objects", run.Objects),
				zap.Int64("bytes", run.Bytes),
			)
		case retentionUseCases.RunStatusFailed:
			args.Logger.Error(
				"retention run failed",
				zap.String("command", args.Command),
				zap.String("target", run.Target),
				zap.String("run_id", run.RunID),
				zap.String("outcome", run.Status),
				zap.String("error", run.Error),
			)
		}
	}

	args.Logger.Info(
		"retention finished",
		zap.String("command", args.Command),
		zap.String("outcome", "finished"),
		zap.Bool("dry_run", result.DryRun),
		zap.Int("kept", result.Kept),
		zap.Int("deleted", deleted),
		zap.Int("planned", planned),
		zap.Int("failed", countRetentionFailures(result)),
	)
}

// countRetentionFailures counts runs that retention could not delete.
func countRetentionFailures(result retentionUseCases.Result) int {
	failed := 0
	for _, run := range result.Runs {
		if run.Status == retentionUseCases.RunStatusFailed {
			failed++
		}
	}

	return failed
}

// retentionTargetsArgs holds the inputs for retentionTargets.
type retentionTargetsArgs struct {
	Replicas []backupUseCases.ReplicaTarget
}

// retentionTargets converts replication targets to retention targets.
func retentionTargets(args retentionTargetsArgs) []retentionUseCases.Target {
	targets := make([]retentionUseCases.Target, 0, len(args.Replicas))
	for _, replica := range args.Replicas {
		targets = append(targets, retentionUseCases.Target{
			Name:   replica.Name,
			Prefix: replica.Prefix,
			Store:  replica.Store,
		})
	}

	return targets
}

// buildRetentionTargetsArgs holds the inputs for buildRetentionTargets.
type buildRetentionTargetsArgs struct {
	Context  context.Context
	Targets  []config.StorageTarget
	NewStore func(context.Context, config.StorageTarget) (sharedDefinitions.ObjectStore, error)
}

// buildRetentionTargets creates stores for every configured replica.
func buildRetentionTargets(args buildRetentionTargetsArgs) ([]retentionUseCases.Target, error) {
	targets := make([]retentionUseCases.Target, 0, len(args.Targets))
	for _, target := range args.Targets {
		store, err := args.NewStore(args.Context, target)
		if err != nil {
			return nil, err
		}
		targets = append(targets, retentionUseCases.Target{
			Name:   target.Name(),
			Prefix: target.Prefix(),
			Store:  store,
		})
	}

	return targets, nil
}
