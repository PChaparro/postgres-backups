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

func TestRetentionCore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()

	for _, algorithm := range constants.AllEncryptionAlgorithms {
		t.Run(string(algorithm), func(t *testing.T) {
			t.Run("deletes old complete runs", func(t *testing.T) {
				var complete40 harness.SeedRunResult
				var complete35 harness.SeedRunResult
				var incomplete harness.SeedRunResult

				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:      algorithm,
					IncludeGlobals: false,
					Compression:    constants.CompressionGzip,
					ReplicaCount:   1,
					Retention:      true,
					ExtraEnv: map[string]string{
						"RETENTION_DAYS":      "30",
						"RETENTION_MIN_COUNT": "1",
					},
					BeforeBackup: func(fixture *backupFixture) {
						plaintext, version := seedPlaintext(t, ctx, fixture)
						complete40 = seedRetentionRun(t, ctx, seedRetentionRunArgs{
							Fixture:       fixture,
							Plaintext:     plaintext,
							PGDumpVersion: version,
							CreatedAt:     time.Now().UTC().Add(-40 * 24 * time.Hour),
						})
						complete35 = seedRetentionRun(t, ctx, seedRetentionRunArgs{
							Fixture:       fixture,
							Plaintext:     plaintext,
							PGDumpVersion: version,
							CreatedAt:     time.Now().UTC().Add(-35 * 24 * time.Hour),
						})
						incomplete = seedRetentionRun(t, ctx, seedRetentionRunArgs{
							Fixture:         fixture,
							Plaintext:       plaintext,
							PGDumpVersion:   version,
							CreatedAt:       time.Now().UTC().Add(-40 * 24 * time.Hour),
							MissingManifest: true,
						})
					},
				})

				requireRunDeleted(t, ctx, fixture, complete40, true)
				requireRunDeleted(t, ctx, fixture, complete35, true)
				requireIncompleteRunKept(t, ctx, fixture, incomplete)
				requireFixtureRunPresent(t, ctx, fixture)
			})

			t.Run("minimum count protects newest", func(t *testing.T) {
				var complete40 harness.SeedRunResult
				var complete35 harness.SeedRunResult

				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:      algorithm,
					IncludeGlobals: false,
					Compression:    constants.CompressionGzip,
					ReplicaCount:   1,
					Retention:      true,
					ExtraEnv: map[string]string{
						"RETENTION_DAYS":      "30",
						"RETENTION_MIN_COUNT": "2",
					},
					BeforeBackup: func(fixture *backupFixture) {
						plaintext, version := seedPlaintext(t, ctx, fixture)
						complete40 = seedRetentionRun(t, ctx, seedRetentionRunArgs{
							Fixture:       fixture,
							Plaintext:     plaintext,
							PGDumpVersion: version,
							CreatedAt:     time.Now().UTC().Add(-40 * 24 * time.Hour),
						})
						complete35 = seedRetentionRun(t, ctx, seedRetentionRunArgs{
							Fixture:       fixture,
							Plaintext:     plaintext,
							PGDumpVersion: version,
							CreatedAt:     time.Now().UTC().Add(-35 * 24 * time.Hour),
						})
					},
				})

				requireRunDeleted(t, ctx, fixture, complete40, true)
				requireRunPresent(t, ctx, fixture, complete35)
				requireFixtureRunPresent(t, ctx, fixture)
			})

			t.Run("dry run keeps old runs", func(t *testing.T) {
				var complete40 harness.SeedRunResult

				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:      algorithm,
					IncludeGlobals: false,
					Compression:    constants.CompressionGzip,
					ReplicaCount:   1,
					Retention:      true,
					ExtraEnv: map[string]string{
						"RETENTION_DAYS":      "30",
						"RETENTION_MIN_COUNT": "1",
						"RETENTION_DRY_RUN":   "true",
					},
					BeforeBackup: func(fixture *backupFixture) {
						plaintext, version := seedPlaintext(t, ctx, fixture)
						complete40 = seedRetentionRun(t, ctx, seedRetentionRunArgs{
							Fixture:       fixture,
							Plaintext:     plaintext,
							PGDumpVersion: version,
							CreatedAt:     time.Now().UTC().Add(-40 * 24 * time.Hour),
						})
					},
				})

				requireRunPresent(t, ctx, fixture, complete40)
				if !fixture.Result.HasLog("retention run planned") {
					t.Fatal("backup did not log the planned retention deletion")
				}
			})

			t.Run("listing failure does not fail backup", func(t *testing.T) {
				proxy, err := harness.StartFaultProxy(harness.FaultProxyArgs{
					TargetEndpoint: testEnvironment.Storage.Endpoint,
				})
				harness.RequireNoError(t, err)
				t.Cleanup(proxy.Close)
				proxy.DenyList(true)

				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:       algorithm,
					IncludeGlobals:  false,
					Compression:     constants.CompressionGzip,
					Retention:       true,
					PrimaryEndpoint: proxy.Endpoint(),
					ExtraEnv: map[string]string{
						"RETENTION_DAYS":      "30",
						"RETENTION_MIN_COUNT": "1",
					},
				})

				if !fixture.Result.HasLog("retention failed") {
					t.Fatal("backup did not log the retention listing failure")
				}
			})
		})
	}
}

type seedRetentionRunArgs struct {
	Fixture         *backupFixture
	Plaintext       harness.SeedPlaintext
	PGDumpVersion   string
	CreatedAt       time.Time
	MissingManifest bool
}

func seedRetentionRun(t *testing.T, ctx context.Context, args seedRetentionRunArgs) harness.SeedRunResult {
	t.Helper()

	primary, err := testEnvironment.SeedRun(ctx, harness.SeedRunArgs{
		Provider:        args.Fixture.Provider,
		Bucket:          args.Fixture.BucketName,
		CreatedAt:       args.CreatedAt,
		Identity:        args.Fixture.Identity,
		Compression:     constants.CompressionGzip,
		Plaintext:       args.Plaintext,
		PGDumpVersion:   args.PGDumpVersion,
		MissingManifest: args.MissingManifest,
	})
	harness.RequireNoError(t, err)

	for index := range args.Fixture.ReplicaBuckets {
		if index >= len(args.Fixture.ReplicaBucketNames) {
			t.Fatal("replica bucket name is missing")
		}
		_, err := testEnvironment.SeedRun(ctx, harness.SeedRunArgs{
			Provider:        args.Fixture.ReplicaProvider,
			Bucket:          args.Fixture.ReplicaBucketNames[index],
			RunID:           primary.RunID,
			CreatedAt:       args.CreatedAt,
			Identity:        args.Fixture.Identity,
			Compression:     constants.CompressionGzip,
			Plaintext:       args.Plaintext,
			PGDumpVersion:   args.PGDumpVersion,
			MissingManifest: args.MissingManifest,
		})
		harness.RequireNoError(t, err)
	}

	return primary
}

func seedPlaintext(t *testing.T, ctx context.Context, fixture *backupFixture) (harness.SeedPlaintext, string) {
	t.Helper()
	plaintext, version, err := harness.DumpPlaintext(ctx, harness.DumpPlaintextArgs{
		DatabaseURL:    fixture.Source.URL,
		IncludeGlobals: false,
		Compression:    constants.CompressionGzip,
	})
	harness.RequireNoError(t, err)
	return plaintext, version
}

func requireRunDeleted(t *testing.T, ctx context.Context, fixture *backupFixture, run harness.SeedRunResult, includeReplica bool) {
	t.Helper()
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{RunID: run.RunID})
	harness.RequireObjectMissing(t, harness.ObjectMissingArgs{Context: ctx, Bucket: fixture.Bucket, Key: keys.Database})
	harness.RequireObjectMissing(t, harness.ObjectMissingArgs{Context: ctx, Bucket: fixture.Bucket, Key: keys.Manifest})
	if includeReplica {
		for _, replica := range fixture.ReplicaBuckets {
			harness.RequireObjectMissing(t, harness.ObjectMissingArgs{Context: ctx, Bucket: replica, Key: keys.Database})
			harness.RequireObjectMissing(t, harness.ObjectMissingArgs{Context: ctx, Bucket: replica, Key: keys.Manifest})
		}
	}
}

func requireRunPresent(t *testing.T, ctx context.Context, fixture *backupFixture, run harness.SeedRunResult) {
	t.Helper()
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{RunID: run.RunID})
	harness.RequireObject(t, harness.ObjectExistsArgs{Context: ctx, Bucket: fixture.Bucket, Key: keys.Database, Size: -1})
	harness.RequireObject(t, harness.ObjectExistsArgs{Context: ctx, Bucket: fixture.Bucket, Key: keys.Manifest, Size: -1})
	for _, replica := range fixture.ReplicaBuckets {
		harness.RequireObject(t, harness.ObjectExistsArgs{Context: ctx, Bucket: replica, Key: keys.Database, Size: -1})
		harness.RequireObject(t, harness.ObjectExistsArgs{Context: ctx, Bucket: replica, Key: keys.Manifest, Size: -1})
	}
}

func requireIncompleteRunKept(t *testing.T, ctx context.Context, fixture *backupFixture, run harness.SeedRunResult) {
	t.Helper()
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{RunID: run.RunID})
	harness.RequireObject(t, harness.ObjectExistsArgs{Context: ctx, Bucket: fixture.Bucket, Key: keys.Database, Size: -1})
	harness.RequireObjectMissing(t, harness.ObjectMissingArgs{Context: ctx, Bucket: fixture.Bucket, Key: keys.Manifest})
}

func requireFixtureRunPresent(t *testing.T, ctx context.Context, fixture *backupFixture) {
	t.Helper()
	harness.RequireObject(t, harness.ObjectExistsArgs{Context: ctx, Bucket: fixture.Bucket, Key: fixture.Keys.Database, Size: -1})
	harness.RequireObject(t, harness.ObjectExistsArgs{Context: ctx, Bucket: fixture.Bucket, Key: fixture.Keys.Manifest, Size: -1})
}
