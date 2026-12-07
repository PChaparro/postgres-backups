// Package use_cases implements backup verification flows.
package use_cases

import (
	"context"
	"errors"
	"fmt"
	"time"

	backupobject "github.com/PChaparro/postgres-backups/internal/modules/shared/application/backupobject"
	sharedManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/application/manifest"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	verifyDTO "github.com/PChaparro/postgres-backups/internal/modules/verify/domain/dto"
)

// VerifyBackupUseCase authenticates and inspects one committed backup.
type VerifyBackupUseCase struct {
	stager    *backupobject.Stager
	restorer  sharedDefinitions.Restorer
	manifests *sharedManifest.Reader
	now       func() time.Time
}

// NewVerifyBackupUseCaseArgs holds the boundaries for VerifyBackupUseCase.
type NewVerifyBackupUseCaseArgs struct {
	Stager    *backupobject.Stager
	Restorer  sharedDefinitions.Restorer
	Manifests *sharedManifest.Reader
}

// NewVerifyBackupUseCase builds a verification use case.
func NewVerifyBackupUseCase(args NewVerifyBackupUseCaseArgs) *VerifyBackupUseCase {
	return &VerifyBackupUseCase{
		stager:    args.Stager,
		restorer:  args.Restorer,
		manifests: args.Manifests,
		now:       time.Now,
	}
}

// Execute verifies every object referenced by the authenticated manifest.
func (useCase *VerifyBackupUseCase) Execute(
	ctx context.Context,
	request verifyDTO.VerifyBackupRequest,
) (verifyDTO.VerifyBackupResult, error) {
	startedAt := useCase.now()

	decoded, err := useCase.manifests.Read(ctx, sharedManifest.ReadRequest{
		Prefix:         request.Prefix,
		RunID:          request.RunID,
		Algorithm:      request.Algorithm,
		IdentityFile:   request.IdentityFile,
		ExpectedSHA256: request.ExpectedSHA256,
		AllowUntrusted: request.AllowUntrusted,
	})
	if err != nil {
		return verifyDTO.VerifyBackupResult{}, err
	}

	verified := make([]verifyDTO.VerifiedObject, 0, len(decoded.Manifest.Objects))
	for _, object := range decoded.Manifest.Objects {
		result, err := useCase.verifyObject(ctx, verifyObjectArgs{
			Request: request,
			Object:  object,
		})
		if err != nil {
			return verifyDTO.VerifyBackupResult{}, err
		}
		verified = append(verified, result)
	}

	return verifyDTO.VerifyBackupResult{
		RunID:          request.RunID,
		Objects:        verified,
		ManifestSHA256: decoded.SHA256,
		Trusted:        decoded.Trusted,
		Duration:       useCase.now().Sub(startedAt),
	}, nil
}

// verifyObjectArgs holds one manifest object and its verification request.
type verifyObjectArgs struct {
	Request verifyDTO.VerifyBackupRequest
	Object  domainManifest.ManifestObject
}

// verifyObject stages one object, validates its manifest metadata, and lists
// the database table of contents.
func (useCase *VerifyBackupUseCase) verifyObject(
	ctx context.Context,
	args verifyObjectArgs,
) (verifyDTO.VerifiedObject, error) {
	staged, err := useCase.stager.Stage(ctx, backupobject.StageRequest{
		Key:          args.Object.Key,
		Algorithm:    args.Request.Algorithm,
		IdentityFile: args.Request.IdentityFile,
		Object:       args.Object,
	})
	if err != nil {
		return verifyDTO.VerifiedObject{}, err
	}

	cleanup := func(cause error) error {
		cleanupErr := useCase.stager.Cleanup(staged)
		if cleanupErr != nil {
			return errors.Join(cause, cleanupErr)
		}
		return cause
	}

	if args.Object.Kind == domainManifest.ObjectKindDatabase {
		if err := useCase.restorer.ListTOC(ctx, sharedDefinitions.ListTOCRequest{
			DumpPath: staged.Path,
		}); err != nil {
			return verifyDTO.VerifiedObject{}, cleanup(fmt.Errorf(
				"listing %s table of contents: %w",
				args.Object.Kind,
				err,
			))
		}
	}
	if err := useCase.stager.Cleanup(staged); err != nil {
		return verifyDTO.VerifiedObject{}, err
	}

	return verifyDTO.VerifiedObject{
		Kind:           args.Object.Kind,
		Key:            args.Object.Key,
		PlaintextSize:  staged.PlaintextSize,
		CiphertextSize: staged.CiphertextSize,
	}, nil
}
