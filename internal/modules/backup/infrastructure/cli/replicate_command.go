package cli

import (
	"fmt"
	"time"

	backupUseCases "github.com/PChaparro/postgres-backups/internal/modules/backup/application/use_cases"
	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
	retentionUseCases "github.com/PChaparro/postgres-backups/internal/modules/retention/application/use_cases"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

// NewReplicateCommand returns the command that repairs one committed run.
func NewReplicateCommand(dependencies ReplicationDependencies) *cobra.Command {
	var runID string
	var target string
	var dryRun bool
	var concurrency int
	var jsonOutput bool
	var retentionFlags *retentionFlagValues

	command := &cobra.Command{
		Use:   "replicate",
		Short: "Copy a committed backup run to replica targets",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return runReplicate(runReplicateArgs{
				Command:      command,
				Dependencies: dependencies,
				RunID:        runID,
				Target:       target,
				DryRun:       dryRun,
				Concurrency:  concurrency,
				JSON:         jsonOutput,
				Retention:    retentionFlags,
			})
		},
	}

	command.Flags().StringVar(&runID, "run-id", "", "committed run identifier")
	command.Flags().StringVar(&target, "target", "", "replica target name (default: all replicas)")
	command.Flags().BoolVar(&dryRun, "dry-run", false, "report the copy plan without writing")
	command.Flags().IntVar(&concurrency, "concurrency", 4, "simultaneous object copies per target")
	command.Flags().BoolVar(&jsonOutput, "json", false, "write the result as JSON to stdout")
	retentionFlags = registerRetentionFlags(command)
	_ = command.MarkFlagRequired("run-id")

	return command
}

// runReplicateArgs holds the inputs for runReplicate.
type runReplicateArgs struct {
	Command      *cobra.Command
	Dependencies ReplicationDependencies
	RunID        string
	Target       string
	DryRun       bool
	Concurrency  int
	JSON         bool
	Retention    *retentionFlagValues
}

// runReplicate loads configuration, repairs one run, and reports the outcome.
func runReplicate(args runReplicateArgs) error {
	if err := runid.Validate(args.RunID); err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 1, Err: err})
	}
	if args.Concurrency < 1 || args.Concurrency > 64 {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("--concurrency must be between 1 and 64"),
		})
	}

	cfg, err := loadReplicationConfig(loadReplicationConfigArgs{
		Command:   args.Command,
		Retention: args.Retention.overrides(args.Command),
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("configuration: %w", err),
		})
	}
	if err := configureReplicationLogger(configureReplicationLoggerArgs{
		Config:     cfg,
		JSONOutput: args.JSON,
	}); err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("configuring logger: %w", err),
		})
	}
	logger := logging.GetLogger()
	for _, warning := range cfg.Warnings {
		logger.Warn(warning)
	}

	targets, err := selectReplicationTargets(selectReplicationTargetsArgs{
		Targets: cfg.Replicas,
		Name:    args.Target,
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 1, Err: err})
	}
	replicas, err := buildReplicaTargets(buildReplicaTargetsArgs{
		Context:  args.Command.Context(),
		Targets:  targets,
		NewStore: args.Dependencies.NewStore,
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 1, Err: err})
	}
	primaryStore, err := args.Dependencies.NewStore(args.Command.Context(), cfg.Primary)
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("creating primary store: %w", err),
		})
	}

	useCase := backupUseCases.NewReplicateUseCase(backupUseCases.NewReplicateUseCaseArgs{
		Source:       primaryStore,
		SourcePrefix: cfg.Primary.Prefix(),
		Replicas:     replicas,
	})

	startedAt := time.Now()
	result, err := useCase.Execute(args.Command.Context(), backupDTO.ReplicateRequest{
		RunID:       args.RunID,
		DryRun:      args.DryRun,
		Concurrency: args.Concurrency,
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 2, Err: err})
	}

	if args.JSON {
		if err := writeJSON(writeJSONArgs{
			Writer: args.Command.OutOrStdout(),
			Value:  result,
		}); err != nil {
			return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 1, Err: err})
		}
	} else {
		logReplicaResults(logReplicaResultsArgs{
			Command:  "replicate",
			RunID:    result.RunID,
			Targets:  result.Targets,
			Duration: time.Since(startedAt),
			Logger:   logger,
		})
	}

	if result.HasFailures() {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 3,
			Err: fmt.Errorf(
				"run %s is incomplete in replica targets: %v",
				result.RunID,
				result.FailedTargets(),
			),
		})
	}

	if !args.DryRun && cfg.Retention.Enabled {
		retentionReplicas, err := buildRetentionTargets(buildRetentionTargetsArgs{
			Context:  args.Command.Context(),
			Targets:  cfg.Replicas,
			NewStore: args.Dependencies.NewStore,
		})
		if err != nil {
			logger.Warn(
				"retention skipped",
				zap.String("command", "replicate"),
				zap.String("outcome", "skipped"),
				zap.Error(err),
			)
		} else {
			applyRetention(applyRetentionArgs{
				Context: args.Command.Context(),
				Logger:  logger,
				Command: "replicate",
				Policy:  cfg.Retention,
				Primary: retentionUseCases.Target{
					Name:   cfg.Primary.Name(),
					Prefix: cfg.Primary.Prefix(),
					Store:  primaryStore,
				},
				Replicas: retentionReplicas,
			})
		}
	}

	return nil
}

// logReplicaResultsArgs holds the inputs for logReplicaResults.
type logReplicaResultsArgs struct {
	Command  string
	RunID    string
	Targets  []backupDTO.ReplicaTargetResult
	Duration time.Duration
	Logger   *logging.Logger
}

// logReplicaResults emits one structured entry per replica target.
func logReplicaResults(args logReplicaResultsArgs) {
	for _, target := range args.Targets {
		fields := []zap.Field{
			zap.String("command", args.Command),
			zap.String("target", target.Target),
			zap.String("run_id", args.RunID),
			zap.String("outcome", target.Status),
			zap.Int("objects", len(target.ObjectsCopied)),
			zap.Int64("bytes", target.BytesCopied),
			zap.Int64("duration_ms", args.Duration.Milliseconds()),
		}
		if target.Status == backupDTO.ReplicaStatusFailed {
			args.Logger.Error("replica repair failed", append(fields, zap.String("error", target.Error))...)
			continue
		}
		args.Logger.Info("replica repair finished", fields...)
	}
}
