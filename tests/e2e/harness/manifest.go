//go:build e2e

package harness

import (
	"context"
	"fmt"

	appManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/application/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
)

// ReadManifestArgs identifies one committed run to inspect.
type ReadManifestArgs struct {
	Provider config.StorageProvider
	Bucket   string
	Prefix   string
	RunID    string
	Identity *Identity
}

// ReadManifest reads and validates a manifest through the production reader.
func (e *Environment) ReadManifest(
	ctx context.Context,
	args ReadManifestArgs,
) (appManifest.ReadResult, error) {
	store, err := e.manifestStore(ctx, args)
	if err != nil {
		return appManifest.ReadResult{}, err
	}
	decryptor, err := DecryptorFor(args.Identity.Algorithm)
	if err != nil {
		return appManifest.ReadResult{}, err
	}

	reader := appManifest.NewReader(appManifest.NewReaderArgs{
		Store:     store,
		Decryptor: decryptor,
	})
	return reader.Read(ctx, appManifest.ReadRequest{
		Prefix:         args.Prefix,
		RunID:          args.RunID,
		Algorithm:      args.Identity.Algorithm,
		IdentityFile:   args.Identity.File,
		AllowUntrusted: true,
	})
}

// manifestStore returns the object store for the requested provider.
func (e *Environment) manifestStore(
	ctx context.Context,
	args ReadManifestArgs,
) (definitions.ObjectStore, error) {
	switch args.Provider {
	case "", config.StorageProviderS3:
		return e.Storage.Store(args.Bucket)
	case config.StorageProviderGCS:
		return e.GCS.Store(ctx, args.Bucket)
	case config.StorageProviderAzure:
		return e.Azure.Store(ctx, args.Bucket)
	case config.StorageProviderSFTP:
		return e.SFTP.Store(ctx, args.Bucket)
	default:
		return nil, fmt.Errorf("unsupported manifest provider %q", args.Provider)
	}
}
