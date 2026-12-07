//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

func TestInteropAge(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()

	for _, algorithm := range constants.AllEncryptionAlgorithms {
		t.Run(string(algorithm), func(t *testing.T) {
			fixture := runBackupFixture(t, ctx, backupFixtureArgs{
				Algorithm:      algorithm,
				IncludeGlobals: true,
				Compression:    constants.CompressionGzip,
			})

			t.Run("our ciphertext decrypts with age CLI", func(t *testing.T) {
				databaseCiphertext, err := fixture.Bucket.GetObject(ctx, harness.GetObjectArgs{Key: fixture.Keys.Database})
				harness.RequireNoError(t, err)
				databasePlaintext, err := testEnvironment.AgeDecrypt(ctx, harness.AgeDecryptArgs{
					Ciphertext: databaseCiphertext,
					Identity:   fixture.Identity,
				})
				harness.RequireNoError(t, err)
				if !bytes.HasPrefix(databasePlaintext, []byte("PGDMP")) {
					t.Fatal("age CLI did not decrypt a PostgreSQL custom dump")
				}

				manifestCiphertext, err := fixture.Bucket.GetObject(ctx, harness.GetObjectArgs{Key: fixture.Keys.Manifest})
				harness.RequireNoError(t, err)
				manifestPlaintext, err := testEnvironment.AgeDecrypt(ctx, harness.AgeDecryptArgs{
					Ciphertext: manifestCiphertext,
					Identity:   fixture.Identity,
				})
				harness.RequireNoError(t, err)
				var manifest domainManifest.Manifest
				harness.RequireNoError(t, json.Unmarshal(manifestPlaintext, &manifest))
				harness.RequireValue(t, manifest.RunID, fixture.RunID)
				harness.RequireValue(t, manifest.Encryption, algorithm)
			})

			t.Run("age CLI ciphertext verifies with our CLI", func(t *testing.T) {
				plaintext, version, err := harness.DumpPlaintext(ctx, harness.DumpPlaintextArgs{
					DatabaseURL:    fixture.Source.URL,
					IncludeGlobals: true,
					Compression:    constants.CompressionGzip,
				})
				harness.RequireNoError(t, err)
				seeded, err := testEnvironment.SeedRun(ctx, harness.SeedRunArgs{
					Bucket:        fixture.BucketName,
					Identity:      fixture.Identity,
					Compression:   constants.CompressionGzip,
					Plaintext:     plaintext,
					PGDumpVersion: version,
					Encryptor:     harness.NewAgeCLIEncryptor(harness.NewAgeCLIEncryptorArgs{}),
				})
				harness.RequireNoError(t, err)

				environment := fixture.Environment
				result, err := testEnvironment.RunCLI(ctx, harness.CLIArgs{
					Args: []string{
						"verify",
						"--run-id", seeded.RunID,
						"--encryption", string(algorithm),
						"--manifest-sha256", seeded.ManifestSHA256,
					},
					Env: environment,
					Dir: t.TempDir(),
				})
				harness.RequireNoError(t, err)
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
				verified := harness.RequireLog(t, harness.LogArgs{Result: *result, Message: "backup verified"})
				harness.RequireValue(t, harness.StringField(verified, "run_id"), seeded.RunID)
			})
		})
	}
}
