// Package cli exposes the restore command.
package cli

import (
	"context"
	"fmt"
	"time"

	restoreUseCases "github.com/PChaparro/postgres-backups/internal/modules/restore/application/use_cases"
	restoreDTO "github.com/PChaparro/postgres-backups/internal/modules/restore/domain/dto"
	backupobject "github.com/PChaparro/postgres-backups/internal/modules/shared/application/backupobject"
	sharedManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/application/manifest"
	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

const maxRestoreJobs = 64

// Dependencies provides the concrete adapters used by the restore command.
type Dependencies struct {
	Version      string
	NewStore     func(context.Context, config.StorageTarget) (sharedDefinitions.ObjectStore, error)
	NewDecryptor func(sharedConstants.EncryptionAlgorithm) (sharedDefinitions.Decryptor, error)
	NewRestorer  func() sharedDefinitions.Restorer
}

// NewRestoreCommand returns the explicit-target restore command.
func NewRestoreCommand(dependencies Dependencies) *cobra.Command {
	var runID string
	var encryption string
	var jobs int
	var confirmed bool
	var manifestSHA256 string
	var allowUntrustedManifest bool
	var runTimeout string

	command := &cobra.Command{
		Use:   "restore",
		Short: "Restore a committed backup into an explicit target",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return runRestore(runRestoreArgs{
				Command:                command,
				Dependencies:           dependencies,
				RunID:                  runID,
				Encryption:             encryption,
				Jobs:                   jobs,
				Confirmed:              confirmed,
				ManifestSHA256:         manifestSHA256,
				AllowUntrustedManifest: allowUntrustedManifest,
				RunTimeout:             runTimeout,
			})
		},
	}

	command.Flags().StringVar(&runID, "run-id", "", "backup run ID to restore")
	command.Flags().StringVar(&encryption, "encryption", "", "encryption algorithm: ml-kem-768-x25519 or x25519")
	command.Flags().IntVar(&jobs, "jobs", 1, "parallel restore jobs (1..64)")
	command.Flags().BoolVar(&confirmed, "yes", false, "confirm writing to RESTORE_DATABASE_URL")
	command.Flags().StringVar(&manifestSHA256, "manifest-sha256", "", "trusted SHA-256 of the plaintext manifest")
	command.Flags().BoolVar(&allowUntrustedManifest, "allow-untrusted-manifest", false, "restore without a trusted manifest SHA-256")
	command.Flags().StringVar(&runTimeout, sharedCLI.RunTimeoutFlag, "", "maximum run duration, such as 6h")
	_ = command.MarkFlagRequired("run-id")

	return command
}

// runRestoreArgs holds the inputs for runRestore.
type runRestoreArgs struct {
	Command                *cobra.Command
	Dependencies           Dependencies
	RunID                  string
	Encryption             string
	Jobs                   int
	Confirmed              bool
	ManifestSHA256         string
	AllowUntrustedManifest bool
	RunTimeout             string
}

// runRestore loads configuration, restores one run, and reports the result.
func runRestore(args runRestoreArgs) error {
	if err := validateRestoreArgs(args); err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 1, Err: err})
	}

	overrides := config.Overrides{
		AllowInsecureTransport: sharedCLI.BoolFlagOverride(sharedCLI.BoolFlagOverrideArgs{
			Command: args.Command,
			Name:    sharedCLI.AllowInsecureTransportFlag,
		}),
	}
	if args.Command.Flags().Changed("encryption") {
		overrides.Encryption = &args.Encryption
	}
	if args.Command.Flags().Changed(sharedCLI.RunTimeoutFlag) {
		overrides.RunTimeout = &args.RunTimeout
	}

	cfg, err := config.Load(config.LoadArgs{
		Requirements: config.Requirements{
			Identity:      true,
			RestoreTarget: true,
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

	trust, err := sharedCLI.ResolveManifestTrust(sharedCLI.ManifestTrustArgs{
		ExpectedSHA256: sharedCLI.EffectiveString(sharedCLI.EffectiveStringArgs{
			Configured:  cfg.TrustedManifestSHA256,
			FlagValue:   args.ManifestSHA256,
			FlagChanged: args.Command.Flags().Changed("manifest-sha256"),
		}),
		AllowUntrusted: sharedCLI.EffectiveBool(sharedCLI.EffectiveBoolArgs{
			Configured:  cfg.AllowUntrustedManifest,
			FlagValue:   args.AllowUntrustedManifest,
			FlagChanged: args.Command.Flags().Changed("allow-untrusted-manifest"),
		}),
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 1, Err: err})
	}
	if trust.AllowUntrusted {
		logger.Warn("manifest provenance is not verified; set --manifest-sha256 or TRUSTED_MANIFEST_SHA256 for zero-trust validation")
	}

	decryptor, err := args.Dependencies.NewDecryptor(cfg.Encryption)
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("creating decryptor: %w", err),
		})
	}
	if err := decryptor.ValidateIdentity(sharedDefinitions.IdentityRequest{
		Algorithm:    cfg.Encryption,
		IdentityFile: cfg.IdentityFile,
	}); err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("validating identity: %w", err),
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

	useCase := restoreUseCases.NewRestoreBackupUseCase(restoreUseCases.NewRestoreBackupUseCaseArgs{
		Stager: backupobject.NewStager(backupobject.NewStagerArgs{
			Store:     store,
			Decryptor: decryptor,
		}),
		Restorer: args.Dependencies.NewRestorer(),
		Manifests: sharedManifest.NewReader(sharedManifest.NewReaderArgs{
			Store:     store,
			Decryptor: decryptor,
		}),
	})

	startedAt := time.Now()
	result, err := useCase.Execute(runContext, restoreDTO.RestoreBackupRequest{
		RunID:          args.RunID,
		Prefix:         cfg.Primary.Prefix(),
		Algorithm:      cfg.Encryption,
		IdentityFile:   cfg.IdentityFile,
		ExpectedSHA256: trust.ExpectedSHA256,
		AllowUntrusted: trust.AllowUntrusted,
		DatabaseURL:    cfg.RestoreDatabaseURL,
		Jobs:           args.Jobs,
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 2, Err: err})
	}

	logger.Info(
		"backup restored",
		zap.String("command", "restore"),
		zap.String("target", cfg.Primary.Name()),
		zap.String("outcome", "restored"),
		zap.String("run_id", result.RunID),
		zap.String("manifest_sha256", result.ManifestSHA256),
		zap.Bool("manifest_trusted", result.Trusted),
		zap.Strings("objects", result.Objects),
		zap.Int("jobs", result.Jobs),
		zap.Int64("duration_ms", time.Since(startedAt).Milliseconds()),
	)

	return nil
}

// validateRestoreArgs checks the destructive-action guard and flag ranges.
func validateRestoreArgs(args runRestoreArgs) error {
	if !args.Confirmed {
		return fmt.Errorf("restore requires --yes")
	}
	if err := runid.Validate(args.RunID); err != nil {
		return fmt.Errorf("run ID: %w", err)
	}
	if args.Jobs < 1 || args.Jobs > maxRestoreJobs {
		return fmt.Errorf("--jobs must be between 1 and %d", maxRestoreJobs)
	}

	return nil
}
