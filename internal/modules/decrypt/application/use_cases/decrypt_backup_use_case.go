// Package use_cases implements backup decryption flows.
package use_cases

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"time"

	decryptDTO "github.com/PChaparro/postgres-backups/internal/modules/decrypt/domain/dto"
	backupobject "github.com/PChaparro/postgres-backups/internal/modules/shared/application/backupobject"
	sharedManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/application/manifest"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/securefile"
)

// DecryptBackupUseCase decrypts one object from a committed run.
type DecryptBackupUseCase struct {
	stager    *backupobject.Stager
	manifests *sharedManifest.Reader
	now       func() time.Time
}

// NewDecryptBackupUseCaseArgs holds the boundaries for DecryptBackupUseCase.
type NewDecryptBackupUseCaseArgs struct {
	Stager    *backupobject.Stager
	Manifests *sharedManifest.Reader
}

// NewDecryptBackupUseCase builds a decryption use case.
func NewDecryptBackupUseCase(args NewDecryptBackupUseCaseArgs) *DecryptBackupUseCase {
	return &DecryptBackupUseCase{
		stager:    args.Stager,
		manifests: args.Manifests,
		now:       time.Now,
	}
}

// Execute authenticates one object and publishes it only after validation.
func (useCase *DecryptBackupUseCase) Execute(
	ctx context.Context,
	request decryptDTO.DecryptBackupRequest,
) (result decryptDTO.DecryptBackupResult, err error) {
	if err := validateDecryptRequest(request); err != nil {
		return decryptDTO.DecryptBackupResult{}, err
	}

	startedAt := useCase.now()
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: request.Prefix,
		RunID:  request.RunID,
	})

	if request.Object == domainManifest.ObjectKindManifest {
		return useCase.decryptManifest(ctx, decryptManifestArgs{
			Request:   request,
			Key:       keys.Manifest,
			StartedAt: startedAt,
		})
	}

	decoded, err := useCase.manifests.Read(ctx, sharedManifest.ReadRequest{
		Prefix:         request.Prefix,
		RunID:          request.RunID,
		Algorithm:      request.Algorithm,
		IdentityFile:   request.IdentityFile,
		ExpectedSHA256: request.ExpectedSHA256,
		AllowUntrusted: request.AllowUntrusted,
	})
	if err != nil {
		return decryptDTO.DecryptBackupResult{}, err
	}

	object, exists := domainManifest.FindObject(domainManifest.FindObjectArgs{
		Objects: decoded.Manifest.Objects,
		Kind:    request.Object,
	})
	if !exists {
		return decryptDTO.DecryptBackupResult{}, fmt.Errorf(
			"%w: run %q has no %s object",
			sharedErrors.ErrInvalidManifest,
			request.RunID,
			request.Object,
		)
	}

	staged, err := useCase.stager.Stage(ctx, backupobject.StageRequest{
		Key:          object.Key,
		Algorithm:    request.Algorithm,
		IdentityFile: request.IdentityFile,
		Object:       object,
	})
	if err != nil {
		return decryptDTO.DecryptBackupResult{}, err
	}
	defer func() {
		err = errors.Join(err, useCase.stager.Cleanup(staged))
	}()

	source, err := os.Open(staged.Path)
	if err != nil {
		return decryptDTO.DecryptBackupResult{}, fmt.Errorf("open staged plaintext: %w", err)
	}
	defer func() {
		if closeErr := source.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close staged plaintext: %w", closeErr))
		}
	}()

	if request.Stdout != nil {
		if _, copyErr := io.Copy(request.Stdout, source); copyErr != nil {
			return decryptDTO.DecryptBackupResult{}, fmt.Errorf("write plaintext to stdout: %w", copyErr)
		}
	} else {
		if err := securefile.WriteAtomic(securefile.WriteAtomicArgs{
			Destination: request.OutputPath,
			Force:       request.Force,
			Write: func(destination io.Writer) error {
				_, copyErr := io.Copy(destination, source)
				return copyErr
			},
		}); err != nil {
			return decryptDTO.DecryptBackupResult{}, fmt.Errorf("publish plaintext: %w", err)
		}
	}

	return decryptDTO.DecryptBackupResult{
		RunID:          request.RunID,
		Object:         request.Object,
		Key:            object.Key,
		Size:           staged.PlaintextSize,
		ManifestSHA256: decoded.SHA256,
		Trusted:        decoded.Trusted,
		Duration:       useCase.now().Sub(startedAt),
	}, nil
}

// decryptManifestArgs holds the inputs for decryptManifest.
type decryptManifestArgs struct {
	Request   decryptDTO.DecryptBackupRequest
	Key       string
	StartedAt time.Time
}

// decryptManifest authenticates the manifest and publishes its plaintext.
func (useCase *DecryptBackupUseCase) decryptManifest(
	ctx context.Context,
	args decryptManifestArgs,
) (decryptDTO.DecryptBackupResult, error) {
	raw, err := useCase.manifests.ReadRaw(ctx, sharedManifest.ReadRequest{
		Prefix:         args.Request.Prefix,
		RunID:          args.Request.RunID,
		Algorithm:      args.Request.Algorithm,
		IdentityFile:   args.Request.IdentityFile,
		ExpectedSHA256: args.Request.ExpectedSHA256,
		AllowUntrusted: args.Request.AllowUntrusted,
	})
	if err != nil {
		return decryptDTO.DecryptBackupResult{}, err
	}

	if args.Request.Stdout != nil {
		if _, err := args.Request.Stdout.Write(raw.Bytes); err != nil {
			return decryptDTO.DecryptBackupResult{}, fmt.Errorf("write manifest to stdout: %w", err)
		}
	} else {
		if err := securefile.WriteAtomic(securefile.WriteAtomicArgs{
			Destination: args.Request.OutputPath,
			Force:       args.Request.Force,
			Write: func(destination io.Writer) error {
				_, writeErr := destination.Write(raw.Bytes)
				return writeErr
			},
		}); err != nil {
			return decryptDTO.DecryptBackupResult{}, fmt.Errorf("publish manifest: %w", err)
		}
	}

	return decryptDTO.DecryptBackupResult{
		RunID:          args.Request.RunID,
		Object:         args.Request.Object,
		Key:            args.Key,
		Size:           int64(len(raw.Bytes)),
		ManifestSHA256: raw.SHA256,
		Trusted:        raw.Trusted,
		Duration:       useCase.now().Sub(args.StartedAt),
	}, nil
}

// validateDecryptRequest checks that exactly one destination is selected.
func validateDecryptRequest(request decryptDTO.DecryptBackupRequest) error {
	if request.OutputPath == "" && request.Stdout == nil {
		return fmt.Errorf("an output path or stdout destination is required")
	}
	if request.OutputPath != "" && request.Stdout != nil {
		return fmt.Errorf("output path and stdout are mutually exclusive")
	}
	if request.Stdout != nil && request.Force {
		return fmt.Errorf("force only applies to an output path")
	}

	return nil
}
