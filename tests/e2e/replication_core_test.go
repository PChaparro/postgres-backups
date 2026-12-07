//go:build e2e

package e2e

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

func TestReplicationCore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	for _, algorithm := range constants.AllEncryptionAlgorithms {
		t.Run(string(algorithm), func(t *testing.T) {
			t.Run("primary and two replicas", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:      algorithm,
					IncludeGlobals: true,
					ReplicaCount:   2,
				})
				for _, replica := range fixture.ReplicaBuckets {
					requireReplicaObjects(t, replicaObjectsArgs{
						Context: ctx,
						Fixture: fixture,
						Bucket:  replica,
					})
				}
			})

			t.Run("replica failure and repair", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:      algorithm,
					IncludeGlobals: true,
					ReplicaCount:   2,
					ReplicaFailure: true,
					ExpectedExit:   3,
				})
				if !fixture.Result.HasLog("backup replica failed") {
					t.Fatal("backup did not report the failed replica")
				}

				result := fixture.Replicate(ctx, replicateCommandArgs{
					TargetsJSON: fixture.ValidTargetsJSON,
					Concurrency: 2,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
				harness.RequireLog(t, harness.LogArgs{Result: *result, Message: "replica repair finished"})

				outcomes := replicaRepairOutcomes(replicaRepairOutcomesArgs{Result: result})
				if len(outcomes) != 2 {
					t.Fatalf("unexpected replica repair log count: got %d want 2", len(outcomes))
				}
				if !slices.Contains(outcomes, "repaired") {
					t.Fatalf("replica repair did not report a repaired target: %v", outcomes)
				}

				for _, replica := range fixture.ReplicaBuckets {
					requireReplicaObjects(t, replicaObjectsArgs{
						Context: ctx,
						Fixture: fixture,
						Bucket:  replica,
					})
				}

				second := fixture.Replicate(ctx, replicateCommandArgs{
					TargetsJSON: fixture.ValidTargetsJSON,
					Concurrency: 2,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *second, Want: 0})
				for _, outcome := range replicaRepairOutcomes(replicaRepairOutcomesArgs{Result: second}) {
					if outcome != "complete" {
						t.Fatalf("idempotent replay reported outcome %q, want complete", outcome)
					}
				}
			})

			t.Run("target filter and dry run", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:      algorithm,
					IncludeGlobals: true,
					ReplicaCount:   2,
				})
				for _, replica := range fixture.ReplicaBuckets {
					harness.RequireNoError(t, replica.DeleteObject(ctx, harness.DeleteObjectArgs{Key: fixture.Keys.Database}))
				}

				dryRun := fixture.Replicate(ctx, replicateCommandArgs{
					TargetsJSON: fixture.ValidTargetsJSON,
					Target:      "replica-1",
					DryRun:      true,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *dryRun, Want: 0})
				if !slices.Contains(replicaRepairOutcomes(replicaRepairOutcomesArgs{Result: dryRun}), "planned") {
					t.Fatalf("dry run did not report a planned repair: %v", replicaRepairOutcomes(replicaRepairOutcomesArgs{Result: dryRun}))
				}
				harness.RequireObjectMissing(t, harness.ObjectMissingArgs{
					Context: ctx,
					Bucket:  fixture.ReplicaBuckets[0],
					Key:     fixture.Keys.Database,
				})
				harness.RequireObjectMissing(t, harness.ObjectMissingArgs{
					Context: ctx,
					Bucket:  fixture.ReplicaBuckets[1],
					Key:     fixture.Keys.Database,
				})

				first := fixture.Replicate(ctx, replicateCommandArgs{
					TargetsJSON: fixture.ValidTargetsJSON,
					Target:      "replica-1",
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *first, Want: 0})
				harness.RequireObject(t, harness.ObjectExistsArgs{
					Context: ctx,
					Bucket:  fixture.ReplicaBuckets[0],
					Key:     fixture.Keys.Database,
					Size:    fixture.Object(t, "database").CiphertextSize,
				})
				harness.RequireObjectMissing(t, harness.ObjectMissingArgs{
					Context: ctx,
					Bucket:  fixture.ReplicaBuckets[1],
					Key:     fixture.Keys.Database,
				})

				second := fixture.Replicate(ctx, replicateCommandArgs{
					TargetsJSON: fixture.ValidTargetsJSON,
					Target:      "replica-2",
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *second, Want: 0})
				for _, replica := range fixture.ReplicaBuckets {
					requireReplicaObjects(t, replicaObjectsArgs{
						Context: ctx,
						Fixture: fixture,
						Bucket:  replica,
					})
				}
			})

			t.Run("reconcile repairs", func(t *testing.T) {
				fixture := runBackupFixture(t, ctx, backupFixtureArgs{
					Algorithm:      algorithm,
					IncludeGlobals: true,
					ReplicaCount:   1,
					ReplicaFailure: true,
					ExpectedExit:   3,
				})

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

				second := fixture.Reconcile(ctx, reconcileCommandArgs{
					TargetsJSON: fixture.ValidTargetsJSON,
					Since:       "30d",
					Limit:       10,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *second, Want: 0})
				requireReplicaObjects(t, replicaObjectsArgs{
					Context: ctx,
					Fixture: fixture,
					Bucket:  fixture.ReplicaBuckets[0],
				})
			})
		})
	}
}

type replicaObjectsArgs struct {
	Context context.Context
	Fixture *backupFixture
	Bucket  *harness.Bucket
}

func requireReplicaObjects(t *testing.T, args replicaObjectsArgs) {
	t.Helper()
	for _, object := range args.Fixture.Manifest.Objects {
		harness.RequireObject(t, harness.ObjectExistsArgs{
			Context: args.Context,
			Bucket:  args.Bucket,
			Key:     object.Key,
			Size:    object.CiphertextSize,
		})
	}
	harness.RequireObject(t, harness.ObjectExistsArgs{
		Context: args.Context,
		Bucket:  args.Bucket,
		Key:     args.Fixture.Keys.Manifest,
		Size:    -1,
	})
}

type replicaRepairOutcomesArgs struct {
	Result *harness.CLIResult
}

func replicaRepairOutcomes(args replicaRepairOutcomesArgs) []string {
	outcomes := make([]string, 0)
	for _, entry := range args.Result.Logs() {
		if harness.StringField(entry, "message") == "replica repair finished" {
			outcomes = append(outcomes, harness.StringField(entry, "outcome"))
		}
	}
	return outcomes
}
