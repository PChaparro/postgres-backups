// Package cli exposes the backup command.
package cli

import (
	"context"
	"fmt"
	"time"

	backupUseCases "github.com/PChaparro/postgres-backups/internal/modules/backup/application/use_cases"
	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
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
	NewEncryptor func() sharedDefinitions.Encryptor
	NewStore     func(config.StorageTarget) (sharedDefinitions.ObjectStore, error)
}

// NewBackupCommand returns the one-shot backup command.
func NewBackupCommand(dependencies Dependencies) *cobra.Command {
	var encryption string
	var compression string

	command := &cobra.Command{
		Use:   "backup",
		Short: "Create an encrypted PostgreSQL backup",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return runBackup(runBackupArgs{
				Command:      command,
				Dependencies: dependencies,
				Encryption:   encryption,
				Compression:  compression,
			})
		},
	}

	command.Flags().StringVar(&encryption, "encryption", "", "encryption profile: age-pq or age-x25519")
	command.Flags().StringVar(&compression, "compression", "", "compression: gzip, zstd, or none")

	return command
}

// runBackupArgs holds the inputs for runBackup.
type runBackupArgs struct {
	Command      *cobra.Command
	Dependencies Dependencies
	Encryption   string
	Compression  string
}

// runBackup loads configuration, wires the use case, and reports the result.
func runBackup(args runBackupArgs) error {
	overrides := config.Overrides{}
	if args.Command.Flags().Changed("encryption") {
		overrides.Encryption = &args.Encryption
	}
	if args.Command.Flags().Changed("compression") {
		overrides.Compression = &args.Compression
	}

	cfg, err := config.Load(config.LoadArgs{
		Requirements: config.Requirements{
			Backup:     true,
			Database:   true,
			Recipients: true,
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

	store, err := args.Dependencies.NewStore(cfg.Primary)
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("creating object store: %w", err),
		})
	}

	useCase := backupUseCases.NewRunBackupUseCase(backupUseCases.NewRunBackupUseCaseArgs{
		Dumper:    args.Dependencies.NewDumper(),
		Encryptor: args.Dependencies.NewEncryptor(),
		Store:     store,
	})

	runContext, cancel := context.WithTimeout(args.Command.Context(), cfg.RunTimeout)
	defer cancel()

	startedAt := time.Now()
	result, err := useCase.Execute(runContext, backupDTO.RunBackupRequest{
		DatabaseURL:    cfg.DatabaseURL,
		Compression:    cfg.Compression,
		Encryption:     cfg.Encryption,
		Recipients:     cfg.Recipients,
		Prefix:         cfg.Primary.Prefix,
		ToolVersion:    args.Dependencies.Version,
		IncludeGlobals: cfg.IncludeGlobals,
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 2, Err: err})
	}

	logger.Info(
		"backup committed",
		zap.String("command", "backup"),
		zap.String("target", cfg.Primary.Name),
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
			zap.String("target", cfg.Primary.Name),
			zap.String("outcome", "committed"),
			zap.String("run_id", result.RunID),
			zap.String("kind", object.Kind),
			zap.String("object_key", object.Key),
			zap.Int64("plaintext_bytes", object.PlaintextSize),
			zap.Int64("ciphertext_bytes", object.CiphertextSize),
		)
	}

	return nil
}
