package cli

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	backupUseCases "github.com/PChaparro/postgres-backups/internal/modules/backup/application/use_cases"
	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
	retentionUseCases "github.com/PChaparro/postgres-backups/internal/modules/retention/application/use_cases"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

// NewReconcileCommand returns the command that repairs recent incomplete runs.
func NewReconcileCommand(dependencies ReplicationDependencies) *cobra.Command {
	var since string
	var limit int
	var target string
	var dryRun bool
	var concurrency int
	var jsonOutput bool
	var retentionFlags *retentionFlagValues

	command := &cobra.Command{
		Use:   "reconcile",
		Short: "Repair recent backup runs that are incomplete in replica targets",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return runReconcile(runReconcileArgs{
				Command:      command,
				Dependencies: dependencies,
				Since:        since,
				Limit:        limit,
				Target:       target,
				DryRun:       dryRun,
				Concurrency:  concurrency,
				JSON:         jsonOutput,
				Retention:    retentionFlags,
			})
		},
	}

	command.Flags().StringVar(&since, "since", "7d", "oldest run age to inspect, such as 7d or 24h")
	command.Flags().IntVar(&limit, "limit", 10, "maximum runs to inspect")
	command.Flags().StringVar(&target, "target", "", "replica target name (default: all replicas)")
	command.Flags().BoolVar(&dryRun, "dry-run", false, "report the copy plan without writing")
	command.Flags().IntVar(&concurrency, "concurrency", 4, "simultaneous object copies per target")
	command.Flags().BoolVar(&jsonOutput, "json", false, "write the result as JSON to stdout")
	retentionFlags = registerRetentionFlags(command)

	return command
}

// runReconcileArgs holds the inputs for runReconcile.
type runReconcileArgs struct {
	Command      *cobra.Command
	Dependencies ReplicationDependencies
	Since        string
	Limit        int
	Target       string
	DryRun       bool
	Concurrency  int
	JSON         bool
	Retention    *retentionFlagValues
}

// runReconcile loads configuration, repairs recent runs, and reports the outcome.
func runReconcile(args runReconcileArgs) error {
	since, err := parseReconcileSince(args.Since)
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 1, Err: err})
	}
	if args.Limit < 1 || args.Limit > 1000 {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("--limit must be between 1 and 1000"),
		})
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

	useCase := backupUseCases.NewReconcileUseCase(backupUseCases.NewReconcileUseCaseArgs{
		Source:       primaryStore,
		SourcePrefix: cfg.Primary.Prefix(),
		Replicas:     replicas,
	})

	startedAt := time.Now()
	result, err := useCase.Execute(args.Command.Context(), backupDTO.ReconcileRequest{
		Since:       since,
		Limit:       args.Limit,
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
		for _, run := range result.Runs {
			if run.Error != "" {
				logger.Error(
					"reconcile run failed",
					zap.String("command", "reconcile"),
					zap.String("run_id", run.RunID),
					zap.String("error", run.Error),
				)
				continue
			}
			logReplicaResults(logReplicaResultsArgs{
				Command:  "reconcile",
				RunID:    run.RunID,
				Targets:  run.Targets,
				Duration: time.Since(startedAt),
				Logger:   logger,
			})
		}
		logger.Info(
			"reconcile finished",
			zap.String("command", "reconcile"),
			zap.Int("runs", len(result.Runs)),
			zap.Int("failed", countFailedTargets(result)),
			zap.Int64("duration_ms", time.Since(startedAt).Milliseconds()),
		)
	}

	if result.HasSourceErrors() {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 2,
			Err:  fmt.Errorf("one or more primary runs could not be read"),
		})
	}
	if result.HasFailures() {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 3,
			Err:  fmt.Errorf("one or more replica targets remain incomplete"),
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
				zap.String("command", "reconcile"),
				zap.String("outcome", "skipped"),
				zap.Error(err),
			)
		} else {
			applyRetention(applyRetentionArgs{
				Context: args.Command.Context(),
				Logger:  logger,
				Command: "reconcile",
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

// parseReconcileSince parses a duration that may use a day suffix.
func parseReconcileSince(raw string) (time.Duration, error) {
	value := strings.TrimSpace(raw)
	if daysRaw, matched := strings.CutSuffix(value, "d"); matched {
		days, err := strconv.ParseInt(daysRaw, 10, 64)
		if err != nil || days <= 0 {
			return 0, fmt.Errorf("--since must be a positive duration such as 7d or 24h")
		}
		return time.Duration(days) * 24 * time.Hour, nil
	}

	duration, err := time.ParseDuration(value)
	if err != nil || duration <= 0 {
		return 0, fmt.Errorf("--since must be a positive duration such as 7d or 24h")
	}

	return duration, nil
}

// countFailedTargets counts replica targets that remain incomplete.
func countFailedTargets(result backupDTO.ReconcileResult) int {
	failed := 0
	for _, run := range result.Runs {
		for _, target := range run.Targets {
			if target.Status == backupDTO.ReplicaStatusFailed {
				failed++
			}
		}
	}

	return failed
}
