// Package cli exposes the decrypt command.
package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	decryptUseCases "github.com/PChaparro/postgres-backups/internal/modules/decrypt/application/use_cases"
	decryptDTO "github.com/PChaparro/postgres-backups/internal/modules/decrypt/domain/dto"
	backupobject "github.com/PChaparro/postgres-backups/internal/modules/shared/application/backupobject"
	sharedManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/application/manifest"
	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
	"github.com/spf13/cobra"
	"go.uber.org/zap"
)

// Dependencies provides the concrete adapters used by the decrypt command.
type Dependencies struct {
	Version      string
	NewStore     func(context.Context, config.StorageTarget) (sharedDefinitions.ObjectStore, error)
	NewDecryptor func(sharedConstants.EncryptionAlgorithm) (sharedDefinitions.Decryptor, error)
}

// NewDecryptCommand returns the backup decryption command.
func NewDecryptCommand(dependencies Dependencies) *cobra.Command {
	var runID string
	var encryption string
	var object string
	var output string
	var stdout bool
	var force bool
	var manifestSHA256 string
	var allowUntrustedManifest bool
	var runTimeout string

	command := &cobra.Command{
		Use:   "decrypt",
		Short: "Decrypt one object from a committed backup",
		Args:  cobra.NoArgs,
		RunE: func(command *cobra.Command, _ []string) error {
			return runDecrypt(runDecryptArgs{
				Command:                command,
				Dependencies:           dependencies,
				RunID:                  runID,
				Encryption:             encryption,
				Object:                 object,
				Output:                 output,
				Stdout:                 stdout,
				Force:                  force,
				ManifestSHA256:         manifestSHA256,
				AllowUntrustedManifest: allowUntrustedManifest,
				RunTimeout:             runTimeout,
			})
		},
	}

	command.Flags().StringVar(&runID, "run-id", "", "backup run ID to decrypt")
	command.Flags().StringVar(&encryption, "encryption", "", "encryption algorithm: ml-kem-768-x25519 or x25519")
	command.Flags().StringVar(&object, "object", domainManifest.ObjectKindDatabase, "object to decrypt: database, globals, or manifest")
	command.Flags().StringVar(&output, "output", "", "plaintext output path")
	command.Flags().BoolVar(&stdout, "stdout", false, "write plaintext to stdout")
	command.Flags().BoolVar(&force, "force", false, "replace an existing output file")
	command.Flags().StringVar(&manifestSHA256, "manifest-sha256", "", "trusted SHA-256 of the plaintext manifest")
	command.Flags().BoolVar(&allowUntrustedManifest, "allow-untrusted-manifest", false, "decrypt without a trusted manifest SHA-256")
	command.Flags().StringVar(&runTimeout, sharedCLI.RunTimeoutFlag, "", "maximum run duration, such as 6h")
	_ = command.MarkFlagRequired("run-id")

	return command
}

// runDecryptArgs holds the inputs for runDecrypt.
type runDecryptArgs struct {
	Command                *cobra.Command
	Dependencies           Dependencies
	RunID                  string
	Encryption             string
	Object                 string
	Output                 string
	Stdout                 bool
	Force                  bool
	ManifestSHA256         string
	AllowUntrustedManifest bool
	RunTimeout             string
}

// runDecrypt loads configuration, decrypts one object, and reports the result.
func runDecrypt(args runDecryptArgs) error {
	if err := validateDecryptArgs(args); err != nil {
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
	if args.Stdout {
		for _, warning := range cfg.Warnings {
			fmt.Fprintln(os.Stderr, "warning:", warning)
		}
		fmt.Fprintln(os.Stderr, "warning: authenticated plaintext will be written to stdout; output may be partial if the pipe closes")
	} else {
		for _, warning := range cfg.Warnings {
			logger.Warn(warning)
		}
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
		message := "manifest provenance is not verified; set --manifest-sha256 or TRUSTED_MANIFEST_SHA256 for zero-trust validation"
		if args.Stdout {
			fmt.Fprintln(os.Stderr, "warning:", message)
		} else {
			logger.Warn(message)
		}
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

	useCase := decryptUseCases.NewDecryptBackupUseCase(decryptUseCases.NewDecryptBackupUseCaseArgs{
		Stager: backupobject.NewStager(backupobject.NewStagerArgs{
			Store:     store,
			Decryptor: decryptor,
		}),
		Manifests: sharedManifest.NewReader(sharedManifest.NewReaderArgs{
			Store:     store,
			Decryptor: decryptor,
		}),
	})

	var stdout io.Writer
	if args.Stdout {
		stdout = os.Stdout
	}

	startedAt := time.Now()
	result, err := useCase.Execute(runContext, decryptDTO.DecryptBackupRequest{
		RunID:          args.RunID,
		Prefix:         cfg.Primary.Prefix(),
		Algorithm:      cfg.Encryption,
		IdentityFile:   cfg.IdentityFile,
		ExpectedSHA256: trust.ExpectedSHA256,
		AllowUntrusted: trust.AllowUntrusted,
		Object:         args.Object,
		OutputPath:     args.Output,
		Stdout:         stdout,
		Force:          args.Force,
	})
	if err != nil {
		return sharedCLI.WithCode(sharedCLI.WithCodeArgs{Code: 2, Err: err})
	}

	if args.Stdout {
		return nil
	}

	logger.Info(
		"backup decrypted",
		zap.String("command", "decrypt"),
		zap.String("target", cfg.Primary.Name()),
		zap.String("outcome", "decrypted"),
		zap.String("run_id", result.RunID),
		zap.String("manifest_sha256", result.ManifestSHA256),
		zap.Bool("manifest_trusted", result.Trusted),
		zap.String("object", result.Object),
		zap.String("object_key", result.Key),
		zap.Int64("plaintext_bytes", result.Size),
		zap.Int64("duration_ms", time.Since(startedAt).Milliseconds()),
	)

	return nil
}

// validateDecryptArgs checks flag combinations before reading configuration.
func validateDecryptArgs(args runDecryptArgs) error {
	if err := runid.Validate(args.RunID); err != nil {
		return fmt.Errorf("run ID: %w", err)
	}
	switch args.Object {
	case domainManifest.ObjectKindDatabase, domainManifest.ObjectKindGlobals, domainManifest.ObjectKindManifest:
	default:
		return fmt.Errorf("object must be database, globals, or manifest")
	}
	if args.Output == "" && !args.Stdout {
		return fmt.Errorf("--output or --stdout is required")
	}
	if args.Output != "" && args.Stdout {
		return fmt.Errorf("--output and --stdout are mutually exclusive")
	}
	if args.Force && !args.Stdout && args.Output == "" {
		return fmt.Errorf("--force requires --output")
	}
	if args.Force && args.Stdout {
		return fmt.Errorf("--force cannot be used with --stdout")
	}

	return nil
}
