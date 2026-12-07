//go:build e2e

package harness

import (
	"context"

	appManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/application/manifest"
)

// ReadManifestArgs identifies one committed run to inspect.
type ReadManifestArgs struct {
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
	store, err := e.Storage.Store(args.Bucket)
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
