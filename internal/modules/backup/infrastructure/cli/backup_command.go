// Package cli exposes the backup command.
package cli

import (
	"context"
	"fmt"
	"strings"
	"time"

	backupUseCases "github.com/PChaparro/postgres-backups/internal/modules/backup/application/use_cases"
	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
	retentionUseCases "github.com/PChaparro/postgres-backups/internal/modules/retention/application/use_cases"
	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

// Dependencies provides the concrete adapters used by the backup command.
type Dependencies struct {
	Version      string
	NewDumper    func() sharedDefinitions.Dumper
	NewEncryptor func(sharedConstants.EncryptionAlgorithm) (sharedDefinitions.Encryptor, error)
	NewStore     func(context.Context, config.StorageTarget) (sharedDefinitions.ObjectStore, error)
}

// NewBackupCommand returns the one-shot backup command.
func NewBackupCommand(dependencies Dependencies) *cobra.Command {
	var encryption string
	var compression string
	var includeGlobals bool
	var runTimeout string
	var retentionFlags *retentionFlagValues

	command := &cobra.Command{
		Use:   "backup",
		Short: "Create an encrypted PostgreSQL backup",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return runBackup(runBackupArgs{
				Command:        command,
				Dependencies:   dependencies,
				Encryption:     encryption,
				Compression:    compression,
				IncludeGlobals: includeGlobals,
				RunTimeout:     runTimeout,
				Retention:      retentionFlags,
			})
		},
	}

	command.Flags().StringVar(&encryption, "encryption", "", "encryption algorithm: ml-kem-768-x25519 or x25519")
	command.Flags().StringVar(&compression, "compression", "", "compression: gzip, zstd, or none")
	command.Flags().BoolVar(&includeGlobals, "include-globals", false, "dump cluster-wide roles and privileges")
	command.Flags().StringVar(&runTimeout, sharedCLI.RunTimeoutFlag, "", "maximum run duration, such as 6h")
	retentionFlags = registerRetentionFlags(command)

	return command
}

// runBackupArgs holds the inputs for runBackup.
type runBackupArgs struct {
	Command        *cobra.Command
	Dependencies   Dependencies
	Encryption     string
	Compression    string
	IncludeGlobals bool
	RunTimeout     string
	Retention      *retentionFlagValues
}

// runBackup loads configuration, wires the use case, and reports the result.
func runBackup(args runBackupArgs) error {
	overrides := config.Overrides{
		AllowInsecureTransport: sharedCLI.BoolFlagOverride(sharedCLI.BoolFlagOverrideArgs{
			Command: args.Command,
			Name:    sharedCLI.AllowInsecureTransportFlag,
		}),
		Retention: args.Retention.overrides(args.Command),
	}
	if args.Command.Flags().Changed("encryption") {
		overrides.Encryption = &args.Encryption
	}
	if args.Command.Flags().Changed("compression") {
		overrides.Compression = &args.Compression
	}
	if args.Command.Flags().Changed("include-globals") {
		overrides.IncludeGlobals = &args.IncludeGlobals
	}
	if args.Command.Flags().Changed(sharedCLI.RunTimeoutFlag) {
		overrides.RunTimeout = &args.RunTimeout
	}

	cfg, err := config.Load(config.LoadArgs{
		Requirements: config.Requirements{
			Backup:     true,
			Database:   true,
			Recipients: true,
			Retention:  true,
		},
		Overrides: overrides,
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("configuration: %w", err),
		})
	}

	if err := logging.Configure(logging.Options{
		Level:  cfg.LogLevel,
		Format: cfg.LogFormat,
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

	encryptor, err := args.Dependencies.NewEncryptor(cfg.Encryption)
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("creating encryptor: %w", err),
		})
	}

	runContext, cancel := context.WithTimeout(args.Command.Context(), cfg.RunTimeout)
	defer cancel()

	store, err := args.Dependencies.NewStore(runContext, cfg.Primary)
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("creating object store: %w", err),
		})
	}

	replicas := make([]backupUseCases.ReplicaTarget, 0, len(cfg.Replicas))
	for _, target := range cfg.Replicas {
		replicaStore, err := args.Dependencies.NewStore(runContext, target)
		if err != nil {
			return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
				Code: 1,
				Err:  fmt.Errorf("creating replica store %q: %w", target.Name(), err),
			})
		}
		replicas = append(replicas, backupUseCases.ReplicaTarget{
			Name:   target.Name(),
			Prefix: target.Prefix(),
			Store:  replicaStore,
		})
	}

	useCase := backupUseCases.NewRunBackupUseCase(backupUseCases.NewRunBackupUseCaseArgs{
		Dumper:    args.Dependencies.NewDumper(),
		Encryptor: encryptor,
		Store:     store,
		Replicas:  replicas,
	})

	startedAt := time.Now()
	result, err := useCase.Execute(runContext, backupDTO.RunBackupRequest{
		DatabaseURL:    cfg.DatabaseURL,
		Compression:    cfg.Compression,
		Encryption:     cfg.Encryption,
		Recipients:     cfg.Recipients,
		Prefix:         cfg.Primary.Prefix(),
		ToolVersion:    args.Dependencies.Version,
		IncludeGlobals: cfg.IncludeGlobals,
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 2, Err: err})
	}

	logger.Info(
		"backup committed",
		zap.String("command", "backup"),
		zap.String("target", cfg.Primary.Name()),
		zap.String("outcome", "committed"),
		zap.String("run_id", result.RunID),
		zap.String("manifest_sha256", result.ManifestSHA256),
		zap.Int("objects", len(result.Objects)),
		zap.Int64("duration_ms", time.Since(startedAt).Milliseconds()),
	)
	for _, object := range result.Objects {
		logger.Info(
			"backup object committed",
			zap.String("command", "backup"),
			zap.String("target", cfg.Primary.Name()),
			zap.String("outcome", "committed"),
			zap.String("run_id", result.RunID),
			zap.String("kind", object.Kind),
			zap.String("object_key", object.Key),
			zap.Int64("plaintext_bytes", object.PlaintextSize),
			zap.Int64("ciphertext_bytes", object.CiphertextSize),
		)
	}

	failedReplicas := make([]string, 0, len(result.Replicas))
	for _, replica := range result.Replicas {
		fields := []zap.Field{
			zap.String("command", "backup"),
			zap.String("target", replica.Target),
			zap.String("run_id", result.RunID),
			zap.String("outcome", replica.Status),
			zap.Int("objects", len(replica.ObjectsCopied)),
			zap.Int64("bytes", replica.BytesCopied),
		}
		if replica.Status == backupDTO.ReplicaStatusFailed {
			failedReplicas = append(failedReplicas, replica.Target)
			logger.Error("backup replica failed", append(fields, zap.String("error", replica.Error))...)
			continue
		}
		logger.Info("backup replica committed", fields...)
	}
	if len(failedReplicas) > 0 {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 3,
			Err: fmt.Errorf(
				"backup committed to primary %q but replica targets failed: %s",
				cfg.Primary.Name(),
				strings.Join(failedReplicas, ", "),
			),
		})
	}

	applyRetention(applyRetentionArgs{
		Context: runContext,
		Logger:  logger,
		Command: "backup",
		Policy:  cfg.Retention,
		Primary: retentionUseCases.Target{
			Name:   cfg.Primary.Name(),
			Prefix: cfg.Primary.Prefix(),
			Store:  store,
		},
		Replicas: retentionTargets(retentionTargetsArgs{Replicas: replicas}),
	})

	return nil
}
