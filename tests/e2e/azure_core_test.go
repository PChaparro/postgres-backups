//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

func TestAzureBackupRecovery(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	fixture := runBackupFixture(t, ctx, backupFixtureArgs{
		Provider:       config.StorageProviderAzure,
		Algorithm:      constants.EncryptionX25519,
		IncludeGlobals: true,
		Compression:    constants.CompressionGzip,
	})
	harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *fixture.Result, Want: 0})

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

	azureBucket, ok := fixture.Bucket.(*harness.AzureBucket)
	if !ok {
		t.Fatalf("azure fixture bucket has type %T", fixture.Bucket)
	}
	metadata, err := azureBucket.ObjectMetadata(ctx, harness.ObjectArgs{Key: fixture.Keys.Database})
	harness.RequireNoError(t, err)
	harness.RequireValue(t, metadata["run_id"], fixture.RunID)
	harness.RequireValue(t, metadata["tool_version"], fixture.Manifest.ToolVersion)

	verified := fixture.Verify(ctx, verifyCommandArgs{
		ManifestSHA256: fixture.ManifestSHA,
		Dir:            t.TempDir(),
	})
	harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *verified, Want: 0})
	harness.RequireLog(t, harness.LogArgs{Result: *verified, Message: "backup verified"})

	output := filepath.Join(t.TempDir(), "database.dump")
	decrypted := fixture.Decrypt(ctx, decryptCommandArgs{
		Identity:       fixture.Identity,
		ManifestSHA256: fixture.ManifestSHA,
		Object:         domainManifest.ObjectKindDatabase,
		Output:         output,
	})
	harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *decrypted, Want: 0})
	content, err := os.ReadFile(output)
	harness.RequireNoError(t, err)
	if !bytes.HasPrefix(content, []byte("PGDMP")) {
		t.Fatalf("decrypted database does not look like a pg_dump archive")
	}

	target := createRestoreTarget(t, ctx, harness.CreateTargetDatabaseArgs{
		PrepareGlobalsGrantor: true,
	})
	restored := fixture.Restore(ctx, restoreCommandArgs{
		Identity:           fixture.Identity,
		ManifestSHA256:     fixture.ManifestSHA,
		RestoreDatabaseURL: target.URL,
		Yes:                true,
	})
	harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *restored, Want: 0})
	harness.RequireLog(t, harness.LogArgs{Result: *restored, Message: "backup restored"})
	requireTargetData(t, ctx, target.Name)
	requireTargetRoles(t, ctx, target.Name)
}

func TestAzureMixedProviderReplication(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	t.Run("azure primary and s3 replica", func(t *testing.T) {
		fixture := runBackupFixture(t, ctx, backupFixtureArgs{
			Provider:        config.StorageProviderAzure,
			ReplicaProvider: config.StorageProviderS3,
			Algorithm:       constants.EncryptionX25519,
			IncludeGlobals:  true,
			ReplicaCount:    1,
		})
		requireReplicaObjects(t, replicaObjectsArgs{
			Context: ctx,
			Fixture: fixture,
			Bucket:  fixture.ReplicaBuckets[0],
		})

		harness.RequireNoError(t, fixture.ReplicaBuckets[0].DeleteObject(ctx, harness.DeleteObjectArgs{
			Key: fixture.Keys.Database,
		}))
		result := fixture.Replicate(ctx, replicateCommandArgs{
			TargetsJSON: fixture.ValidTargetsJSON,
		})
		harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
		harness.RequireLog(t, harness.LogArgs{Result: *result, Message: "replica repair finished"})
		requireReplicaObjects(t, replicaObjectsArgs{
			Context: ctx,
			Fixture: fixture,
			Bucket:  fixture.ReplicaBuckets[0],
		})
	})

	t.Run("s3 primary and azure replica", func(t *testing.T) {
		fixture := runBackupFixture(t, ctx, backupFixtureArgs{
			Provider:        config.StorageProviderS3,
			ReplicaProvider: config.StorageProviderAzure,
			Algorithm:       constants.EncryptionX25519,
			IncludeGlobals:  true,
			ReplicaCount:    1,
		})
		requireReplicaObjects(t, replicaObjectsArgs{
			Context: ctx,
			Fixture: fixture,
			Bucket:  fixture.ReplicaBuckets[0],
		})

		harness.RequireNoError(t, fixture.ReplicaBuckets[0].DeleteObject(ctx, harness.DeleteObjectArgs{
			Key: fixture.Keys.Database,
		}))
		result := fixture.Reconcile(ctx, reconcileCommandArgs{
			TargetsJSON: fixture.ValidTargetsJSON,
			Since:       "30d",
			Limit:       10,
		})
		harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
		harness.RequireLog(t, harness.LogArgs{Result: *result, Message: "reconcile finished"})
		requireReplicaObjects(t, replicaObjectsArgs{
			Context: ctx,
			Fixture: fixture,
			Bucket:  fixture.ReplicaBuckets[0],
		})
	})
}

func TestAzureRetention(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	var old harness.SeedRunResult
	fixture := runBackupFixture(t, ctx, backupFixtureArgs{
		Provider:        config.StorageProviderAzure,
		ReplicaProvider: config.StorageProviderAzure,
		Algorithm:       constants.EncryptionX25519,
		Compression:     constants.CompressionGzip,
		ReplicaCount:    1,
		Retention:       true,
		ExtraEnv: map[string]string{
			"RETENTION_DAYS":      "30",
			"RETENTION_MIN_COUNT": "1",
		},
		BeforeBackup: func(fixture *backupFixture) {
			plaintext, version := seedPlaintext(t, ctx, fixture)
			old = seedRetentionRun(t, ctx, seedRetentionRunArgs{
				Fixture:       fixture,
				Plaintext:     plaintext,
				PGDumpVersion: version,
				CreatedAt:     time.Now().UTC().Add(-40 * 24 * time.Hour),
			})
		},
	})

	requireRunDeleted(t, ctx, fixture, old, true)
	requireFixtureRunPresent(t, ctx, fixture)
}
