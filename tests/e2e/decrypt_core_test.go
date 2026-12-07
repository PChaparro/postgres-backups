//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

func TestDecryptCore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	for _, algorithm := range constants.AllEncryptionAlgorithms {
		t.Run(string(algorithm), func(t *testing.T) {
			fixture := runBackupFixture(t, ctx, backupFixtureArgs{
				Algorithm:      algorithm,
				IncludeGlobals: true,
				Compression:    constants.CompressionGzip,
			})

			t.Run("database to file", func(t *testing.T) {
				outputDir := t.TempDir()
				output := filepath.Join(outputDir, "database.dump")

				result := fixture.Decrypt(ctx, decryptCommandArgs{
					Identity:       fixture.Identity,
					ManifestSHA256: fixture.ManifestSHA,
					Object:         domainManifest.ObjectKindDatabase,
					Output:         output,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
				harness.RequireLog(t, harness.LogArgs{Result: *result, Message: "backup decrypted"})

				databaseObject := fixture.Object(t, domainManifest.ObjectKindDatabase)
				info, err := os.Stat(output)
				harness.RequireNoError(t, err)
				harness.RequireValue(t, info.Size(), databaseObject.PlaintextSize)
				harness.RequireValue(t, info.Mode().Perm(), os.FileMode(0o600))

				content, err := os.ReadFile(output)
				harness.RequireNoError(t, err)
				if !bytes.HasPrefix(content, []byte("PGDMP")) {
					t.Fatalf("decrypted database does not look like a pg_dump custom archive: %q", content[:min(5, len(content))])
				}
				requireEmptyDir(t, fixture.WorkDir)
			})

			t.Run("globals to stdout", func(t *testing.T) {
				result := fixture.Decrypt(ctx, decryptCommandArgs{
					Identity:       fixture.Identity,
					ManifestSHA256: fixture.ManifestSHA,
					Object:         domainManifest.ObjectKindGlobals,
					Stdout:         true,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
				if !strings.Contains(result.Stdout, "app_readonly") {
					t.Fatalf("decrypted globals output is missing the seeded role: %q", result.Stdout)
				}
				requireEmptyDir(t, fixture.WorkDir)
			})

			t.Run("manifest to stdout", func(t *testing.T) {
				result := fixture.Decrypt(ctx, decryptCommandArgs{
					Identity:       fixture.Identity,
					ManifestSHA256: fixture.ManifestSHA,
					Object:         domainManifest.ObjectKindManifest,
					Stdout:         true,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})

				var decoded domainManifest.Manifest
				harness.RequireNoError(t, json.Unmarshal([]byte(result.Stdout), &decoded))
				harness.RequireValue(t, decoded.RunID, fixture.RunID)
				harness.RequireValue(t, decoded.Encryption, algorithm)
				requireEmptyDir(t, fixture.WorkDir)
			})

			t.Run("refuses to overwrite without force", func(t *testing.T) {
				output := filepath.Join(t.TempDir(), "database.dump")
				harness.RequireNoError(t, os.WriteFile(output, []byte("sentinel"), 0o600))

				result := fixture.Decrypt(ctx, decryptCommandArgs{
					Identity:       fixture.Identity,
					ManifestSHA256: fixture.ManifestSHA,
					Object:         domainManifest.ObjectKindDatabase,
					Output:         output,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})

				content, err := os.ReadFile(output)
				harness.RequireNoError(t, err)
				harness.RequireValue(t, string(content), "sentinel")
			})

			t.Run("force overwrites existing output", func(t *testing.T) {
				output := filepath.Join(t.TempDir(), "database.dump")
				harness.RequireNoError(t, os.WriteFile(output, []byte("sentinel"), 0o600))

				result := fixture.Decrypt(ctx, decryptCommandArgs{
					Identity:       fixture.Identity,
					ManifestSHA256: fixture.ManifestSHA,
					Object:         domainManifest.ObjectKindDatabase,
					Output:         output,
					Force:          true,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})

				content, err := os.ReadFile(output)
				harness.RequireNoError(t, err)
				if bytes.Equal(content, []byte("sentinel")) {
					t.Fatal("forced decryption did not replace the existing output")
				}
				info, err := os.Stat(output)
				harness.RequireNoError(t, err)
				harness.RequireValue(t, info.Mode().Perm(), os.FileMode(0o600))
			})

			t.Run("tampered database publishes no output", func(t *testing.T) {
				original, err := fixture.Bucket.GetObject(ctx, harness.GetObjectArgs{Key: fixture.Keys.Database})
				harness.RequireNoError(t, err)
				t.Cleanup(func() {
					if err := fixture.Bucket.PutObject(context.Background(), harness.PutObjectArgs{
						Key:  fixture.Keys.Database,
						Data: original,
					}); err != nil {
						t.Errorf("restore database object: %v", err)
					}
				})
				harness.RequireNoError(t, fixture.Bucket.CorruptObject(ctx, harness.ObjectArgs{Key: fixture.Keys.Database}))

				output := filepath.Join(t.TempDir(), "database.dump")
				result := fixture.Decrypt(ctx, decryptCommandArgs{
					Identity:       fixture.Identity,
					ManifestSHA256: fixture.ManifestSHA,
					Object:         domainManifest.ObjectKindDatabase,
					Output:         output,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})
				if _, err := os.Stat(output); !os.IsNotExist(err) {
					t.Fatalf("tampered decryption published output: %v", err)
				}
			})

			t.Run("wrong identity fails", func(t *testing.T) {
				wrongIdentity, err := testEnvironment.NewIdentity(ctx, harness.NewIdentityArgs{
					Algorithm: algorithm,
					Directory: t.TempDir(),
					Name:      "wrong",
				})
				harness.RequireNoError(t, err)

				output := filepath.Join(t.TempDir(), "database.dump")
				result := fixture.Decrypt(ctx, decryptCommandArgs{
					Identity:       wrongIdentity,
					ManifestSHA256: fixture.ManifestSHA,
					Object:         domainManifest.ObjectKindDatabase,
					Output:         output,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})
				if _, err := os.Stat(output); !os.IsNotExist(err) {
					t.Fatalf("wrong identity published output: %v", err)
				}
			})
		})
	}
}
