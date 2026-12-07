//go:build e2e

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

func TestBackupCore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()

	for _, algorithm := range constants.AllEncryptionAlgorithms {
		t.Run(string(algorithm), func(t *testing.T) {
			fixture := runBackupFixture(t, ctx, backupFixtureArgs{
				Algorithm:      algorithm,
				IncludeGlobals: true,
			})

			harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *fixture.Result, Want: 0})
			committed := harness.RequireLog(t, harness.LogArgs{Result: *fixture.Result, Message: "backup committed"})
			harness.RequireValue(t, harness.StringField(committed, "run_id"), fixture.RunID)
			harness.RequireValue(t, harness.StringField(committed, "manifest_sha256"), fixture.ManifestSHA)
			harness.RequireValue(t, fixture.Manifest.RunID, fixture.RunID)
			harness.RequireValue(t, fixture.Manifest.Encryption, algorithm)

			databaseObject := fixture.Object(t, domainManifest.ObjectKindDatabase)
			globalsObject := fixture.Object(t, domainManifest.ObjectKindGlobals)
			harness.RequireObject(t, harness.ObjectExistsArgs{
				Context: ctx,
				Bucket:  fixture.Bucket,
				Key:     fixture.Keys.Database,
				Size:    databaseObject.CiphertextSize,
			})
			harness.RequireObject(t, harness.ObjectExistsArgs{
				Context: ctx,
				Bucket:  fixture.Bucket,
				Key:     fixture.Keys.Globals,
				Size:    globalsObject.CiphertextSize,
			})
			harness.RequireObject(t, harness.ObjectExistsArgs{
				Context: ctx,
				Bucket:  fixture.Bucket,
				Key:     fixture.Keys.Manifest,
				Size:    -1,
			})
			requireEmptyDir(t, fixture.WorkDir)
		})
	}
}
