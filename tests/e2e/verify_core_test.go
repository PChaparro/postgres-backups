//go:build e2e

package e2e

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

func TestVerifyCore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	for _, algorithm := range constants.AllEncryptionAlgorithms {
		t.Run(string(algorithm), func(t *testing.T) {
			t.Run("trusted manifest", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:      algorithm,
					IncludeGlobals: true,
					Compression:    constants.CompressionGzip,
				})
				workDir := t.TempDir()
				result := fixture.Verify(ctx, verifyCommandArgs{
					ManifestSHA256: fixture.ManifestSHA,
					Dir:            workDir,
				})

				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
				verified := harness.RequireLog(t, harness.LogArgs{Result: *result, Message: "backup verified"})
				harness.RequireValue(t, harness.StringField(verified, "run_id"), fixture.RunID)
				harness.RequireValue(t, verified["manifest_trusted"], true)
				harness.RequireValue(t, harness.FloatField(verified, "objects"), float64(len(fixture.Manifest.Objects)))
				requireObjectLogs(t, *result, len(fixture.Manifest.Objects))
				requireEmptyDir(t, workDir)
			})

			t.Run("untrusted manifest", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:      algorithm,
					IncludeGlobals: true,
				})
				result := fixture.Verify(ctx, verifyCommandArgs{
					AllowUntrusted: true,
					Dir:            t.TempDir(),
				})

				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
				verified := harness.RequireLog(t, harness.LogArgs{Result: *result, Message: "backup verified"})
				harness.RequireValue(t, verified["manifest_trusted"], false)
			})

			t.Run("missing trust", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{Algorithm: algorithm})
				result := fixture.Verify(ctx, verifyCommandArgs{Dir: t.TempDir()})

				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 1})
				if result.HasLog("backup verified") {
					t.Fatal("verify succeeded without manifest trust")
				}
			})

			t.Run("wrong manifest digest", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{Algorithm: algorithm})
				result := fixture.Verify(ctx, verifyCommandArgs{
					ManifestSHA256: strings.Repeat("0", 64),
					Dir:            t.TempDir(),
				})

				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})
				if result.HasLog("backup verified") {
					t.Fatal("verify succeeded with a wrong manifest digest")
				}
			})

			t.Run("tampered database object", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{Algorithm: algorithm})
				harness.RequireNoError(t, fixture.Bucket.CorruptObject(ctx, harness.ObjectArgs{Key: fixture.Keys.Database}))
				workDir := t.TempDir()
				result := fixture.Verify(ctx, verifyCommandArgs{
					ManifestSHA256: fixture.ManifestSHA,
					Dir:            workDir,
				})

				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})
				if result.HasLog("backup verified") {
					t.Fatal("verify succeeded with a tampered object")
				}
				requireEmptyDir(t, workDir)
			})

			t.Run("truncated database object", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{Algorithm: algorithm})
				harness.RequireNoError(t, fixture.Bucket.TruncateObject(ctx, harness.ObjectArgs{Key: fixture.Keys.Database}))
				result := fixture.Verify(ctx, verifyCommandArgs{
					ManifestSHA256: fixture.ManifestSHA,
					Dir:            t.TempDir(),
				})

				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})
				if result.HasLog("backup verified") {
					t.Fatal("verify succeeded with a truncated object")
				}
			})

			t.Run("wrong identity", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{Algorithm: algorithm})
				wrongIdentity, err := testEnvironment.NewIdentity(ctx, harness.NewIdentityArgs{
					Algorithm: algorithm,
					Directory: t.TempDir(),
					Name:      "wrong",
				})
				harness.RequireNoError(t, err)
				result := fixture.Verify(ctx, verifyCommandArgs{
					Identity:       wrongIdentity,
					ManifestSHA256: fixture.ManifestSHA,
					Dir:            t.TempDir(),
				})

				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})
				if result.HasLog("backup verified") {
					t.Fatal("verify succeeded with the wrong identity")
				}
			})

			t.Run("missing manifest", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{Algorithm: algorithm})
				harness.RequireNoError(t, fixture.Bucket.DeleteObject(ctx, harness.DeleteObjectArgs{Key: fixture.Keys.Manifest}))
				result := fixture.Verify(ctx, verifyCommandArgs{
					ManifestSHA256: fixture.ManifestSHA,
					Dir:            t.TempDir(),
				})

				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})
				if result.HasLog("backup verified") {
					t.Fatal("verify succeeded without a manifest")
				}
			})
		})
	}
}
