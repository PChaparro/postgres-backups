// Package use_cases implements backup restore flows.
package use_cases

import (
	"context"
	"errors"
	"fmt"
	"time"

	restoreDTO "github.com/PChaparro/postgres-backups/internal/modules/restore/domain/dto"
	restoreErrors "github.com/PChaparro/postgres-backups/internal/modules/restore/domain/errors"
	backupobject "github.com/PChaparro/postgres-backups/internal/modules/shared/application/backupobject"
	sharedManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/application/manifest"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
)

// RestoreBackupUseCase restores one committed backup into an explicit target.
type RestoreBackupUseCase struct {
	stager    *backupobject.Stager
	restorer  sharedDefinitions.Restorer
	manifests *sharedManifest.Reader
	now       func() time.Time
}

// NewRestoreBackupUseCaseArgs holds the boundaries for RestoreBackupUseCase.
type NewRestoreBackupUseCaseArgs struct {
	Stager    *backupobject.Stager
	Restorer  sharedDefinitions.Restorer
	Manifests *sharedManifest.Reader
}

// NewRestoreBackupUseCase builds a restore use case.
func NewRestoreBackupUseCase(args NewRestoreBackupUseCaseArgs) *RestoreBackupUseCase {
	return &RestoreBackupUseCase{
		stager:    args.Stager,
		restorer:  args.Restorer,
		manifests: args.Manifests,
		now:       time.Now,
	}
}

const maxRestoreJobs = 64

// Execute stages and validates every object before applying globals and the
// database dump to the target.
func (useCase *RestoreBackupUseCase) Execute(
	ctx context.Context,
	request restoreDTO.RestoreBackupRequest,
) (result restoreDTO.RestoreBackupResult, err error) {
	if request.Jobs < 1 || request.Jobs > maxRestoreJobs {
		return restoreDTO.RestoreBackupResult{}, fmt.Errorf(
			"%w: jobs must be between 1 and %d",
			restoreErrors.ErrRestoreFailed,
			maxRestoreJobs,
		)
	}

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
		return restoreDTO.RestoreBackupResult{}, fmt.Errorf(
			"%w: reading manifest: %w",
			restoreErrors.ErrRestoreFailed,
			err,
		)
	}

	var stagedGlobals *backupobject.StagedObject
	var stagedDatabase *backupobject.StagedObject
	defer func() {
		if stagedGlobals != nil {
			err = errors.Join(err, useCase.stager.Cleanup(*stagedGlobals))
		}
		if stagedDatabase != nil {
			err = errors.Join(err, useCase.stager.Cleanup(*stagedDatabase))
		}
	}()

	if globals, exists := domainManifest.FindObject(domainManifest.FindObjectArgs{
		Objects: decoded.Manifest.Objects,
		Kind:    domainManifest.ObjectKindGlobals,
	}); exists {
		staged, stageErr := useCase.stager.Stage(ctx, backupobject.StageRequest{
			Key:          globals.Key,
			Algorithm:    request.Algorithm,
			IdentityFile: request.IdentityFile,
			Object:       globals,
		})
		if stageErr != nil {
			return restoreDTO.RestoreBackupResult{}, fmt.Errorf(
				"%w: staging globals: %w",
				restoreErrors.ErrRestoreFailed,
				stageErr,
			)
		}
		stagedGlobals = &staged
	}

	database, exists := domainManifest.FindObject(domainManifest.FindObjectArgs{
		Objects: decoded.Manifest.Objects,
		Kind:    domainManifest.ObjectKindDatabase,
	})
	if !exists {
		return restoreDTO.RestoreBackupResult{}, fmt.Errorf(
			"%w: manifest has no database object",
			restoreErrors.ErrRestoreFailed,
		)
	}
	staged, err := useCase.stager.Stage(ctx, backupobject.StageRequest{
		Key:          database.Key,
		Algorithm:    request.Algorithm,
		IdentityFile: request.IdentityFile,
		Object:       database,
	})
	if err != nil {
		return restoreDTO.RestoreBackupResult{}, fmt.Errorf(
			"%w: staging database: %w",
			restoreErrors.ErrRestoreFailed,
			err,
		)
	}
	stagedDatabase = &staged

	restored := make([]string, 0, len(decoded.Manifest.Objects))
	if stagedGlobals != nil {
		if err := useCase.restorer.RestoreGlobals(ctx, sharedDefinitions.RestoreGlobalsRequest{
			DatabaseURL: request.DatabaseURL,
			SQLPath:     stagedGlobals.Path,
		}); err != nil {
			return restoreDTO.RestoreBackupResult{}, fmt.Errorf(
				"%w: restoring globals: %w",
				restoreErrors.ErrRestoreFailed,
				err,
			)
		}
		restored = append(restored, domainManifest.ObjectKindGlobals)
	}

	if err := useCase.restorer.Restore(ctx, sharedDefinitions.RestoreRequest{
		DatabaseURL: request.DatabaseURL,
		DumpPath:    stagedDatabase.Path,
		Jobs:        request.Jobs,
	}); err != nil {
		return restoreDTO.RestoreBackupResult{}, fmt.Errorf(
			"%w: restoring database: %w",
			restoreErrors.ErrRestoreFailed,
			err,
		)
	}
	restored = append(restored, domainManifest.ObjectKindDatabase)

	return restoreDTO.RestoreBackupResult{
		RunID:          request.RunID,
		Objects:        restored,
		Jobs:           request.Jobs,
		ManifestSHA256: decoded.SHA256,
		Trusted:        decoded.Trusted,
		Duration:       useCase.now().Sub(startedAt),
	}, nil
}
