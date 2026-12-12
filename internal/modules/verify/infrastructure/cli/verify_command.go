// Package cli exposes the verify command.
package cli

import (
	"context"
	"fmt"
	"time"

	backupobject "github.com/PChaparro/postgres-backups/internal/modules/shared/application/backupobject"
	sharedManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/application/manifest"
	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
	verifyUseCases "github.com/PChaparro/postgres-backups/internal/modules/verify/application/use_cases"
	verifyDTO "github.com/PChaparro/postgres-backups/internal/modules/verify/domain/dto"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

// Dependencies provides the concrete adapters used by the verify command.
type Dependencies struct {
	Version      string
	NewStore     func(context.Context, config.StorageTarget) (sharedDefinitions.ObjectStore, error)
	NewDecryptor func(sharedConstants.EncryptionAlgorithm) (sharedDefinitions.Decryptor, error)
	NewRestorer  func() sharedDefinitions.Restorer
}

// NewVerifyCommand returns the backup verification command.
func NewVerifyCommand(dependencies Dependencies) *cobra.Command {
	var runID string
	var encryption string
	var manifestSHA256 string
	var allowUntrustedManifest bool
	var runTimeout string

	command := &cobra.Command{
		Use:   "verify",
		Short: "Authenticate and inspect a committed backup",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return runVerify(runVerifyArgs{
				Command:                command,
				Dependencies:           dependencies,
				RunID:                  runID,
				Encryption:             encryption,
				ManifestSHA256:         manifestSHA256,
				AllowUntrustedManifest: allowUntrustedManifest,
				RunTimeout:             runTimeout,
			})
		},
	}

	command.Flags().StringVar(&runID, "run-id", "", "backup run ID to verify")
	command.Flags().StringVar(&encryption, "encryption", "", "encryption algorithm: ml-kem-768-x25519 or x25519")
	command.Flags().StringVar(&manifestSHA256, "manifest-sha256", "", "trusted SHA-256 of the plaintext manifest")
	command.Flags().BoolVar(&allowUntrustedManifest, "allow-untrusted-manifest", false, "verify without a trusted manifest SHA-256")
	command.Flags().StringVar(&runTimeout, sharedCLI.RunTimeoutFlag, "", "maximum run duration, such as 6h")
	_ = command.MarkFlagRequired("run-id")

	return command
}

// runVerifyArgs holds the inputs for runVerify.
type runVerifyArgs struct {
	Command                *cobra.Command
	Dependencies           Dependencies
	RunID                  string
	Encryption             string
	ManifestSHA256         string
	AllowUntrustedManifest bool
	RunTimeout             string
}

// runVerify loads configuration, verifies one run, and reports the result.
func runVerify(args runVerifyArgs) error {
	if err := runid.Validate(args.RunID); err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{
			Code: 1,
			Err:  fmt.Errorf("run ID: %w", err),
		})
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
		Requirements: config.Requirements{Identity: true},
		Overrides:    overrides,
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

	useCase := verifyUseCases.NewVerifyBackupUseCase(verifyUseCases.NewVerifyBackupUseCaseArgs{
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
	result, err := useCase.Execute(runContext, verifyDTO.VerifyBackupRequest{
		RunID:          args.RunID,
		Prefix:         cfg.Primary.Prefix(),
		Algorithm:      cfg.Encryption,
		IdentityFile:   cfg.IdentityFile,
		ExpectedSHA256: trust.ExpectedSHA256,
		AllowUntrusted: trust.AllowUntrusted,
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 2, Err: err})
	}

	logger.Info(
		"backup verified",
		zap.String("command", "verify"),
		zap.String("target", cfg.Primary.Name()),
		zap.String("outcome", "verified"),
		zap.String("run_id", result.RunID),
		zap.String("manifest_sha256", result.ManifestSHA256),
		zap.Bool("manifest_trusted", result.Trusted),
		zap.Int("objects", len(result.Objects)),
		zap.Int64("duration_ms", time.Since(startedAt).Milliseconds()),
	)
	for _, object := range result.Objects {
		logger.Info(
			"backup object verified",
			zap.String("command", "verify"),
			zap.String("target", cfg.Primary.Name()),
			zap.String("outcome", "verified"),
			zap.String("run_id", result.RunID),
			zap.String("kind", object.Kind),
			zap.String("object_key", object.Key),
			zap.Int64("plaintext_bytes", object.PlaintextSize),
			zap.Int64("ciphertext_bytes", object.CiphertextSize),
		)
	}

	return nil
}
