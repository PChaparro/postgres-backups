//go:build e2e

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

func TestRestoreCore(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Minute)
	defer cancel()

	for _, algorithm := range constants.AllEncryptionAlgorithms {
		t.Run(string(algorithm), func(t *testing.T) {
			fixture := runBackupFixture(t, ctx, backupFixtureArgs{
				Algorithm:      algorithm,
				IncludeGlobals: true,
				Compression:    constants.CompressionGzip,
			})
			noGlobalsFixture := runBackupFixture(t, ctx, backupFixtureArgs{
				Algorithm:      algorithm,
				IncludeGlobals: false,
				Compression:    constants.CompressionGzip,
			})

			t.Run("globals and database", func(t *testing.T) {
				target := createRestoreTarget(t, ctx, harness.CreateTargetDatabaseArgs{
					PrepareGlobalsGrantor: true,
				})
				result := fixture.Restore(ctx, restoreCommandArgs{
					Identity:           fixture.Identity,
					ManifestSHA256:     fixture.ManifestSHA,
					RestoreDatabaseURL: target.URL,
					Yes:                true,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
				restored := harness.RequireLog(t, harness.LogArgs{Result: *result, Message: "backup restored"})
				harness.RequireValue(t, harness.StringField(restored, "run_id"), fixture.RunID)
				harness.RequireValue(t, harness.StringField(restored, "manifest_sha256"), fixture.ManifestSHA)
				requireTargetData(t, ctx, target.Name)
				requireTargetRoles(t, ctx, target.Name)
			})

			t.Run("database without globals", func(t *testing.T) {
				target := createRestoreTarget(t, ctx, harness.CreateTargetDatabaseArgs{
					WithAppRoles:     true,
					EnsureSourceRole: true,
				})
				result := noGlobalsFixture.Restore(ctx, restoreCommandArgs{
					Identity:           noGlobalsFixture.Identity,
					ManifestSHA256:     noGlobalsFixture.ManifestSHA,
					RestoreDatabaseURL: target.URL,
					Yes:                true,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
				requireTargetData(t, ctx, target.Name)
			})

			t.Run("jobs 2", func(t *testing.T) {
				target := createRestoreTarget(t, ctx, harness.CreateTargetDatabaseArgs{
					WithAppRoles:     true,
					EnsureSourceRole: true,
				})
				result := noGlobalsFixture.Restore(ctx, restoreCommandArgs{
					Identity:           noGlobalsFixture.Identity,
					ManifestSHA256:     noGlobalsFixture.ManifestSHA,
					RestoreDatabaseURL: target.URL,
					Jobs:               2,
					Yes:                true,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 0})
				requireTargetData(t, ctx, target.Name)
			})

			t.Run("tampered database leaves target unchanged", func(t *testing.T) {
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

				target := createRestoreTarget(t, ctx, harness.CreateTargetDatabaseArgs{})
				harness.RequireNoError(t, fixture.Bucket.CorruptObject(ctx, harness.ObjectArgs{Key: fixture.Keys.Database}))
				result := fixture.Restore(ctx, restoreCommandArgs{
					Identity:           fixture.Identity,
					ManifestSHA256:     fixture.ManifestSHA,
					RestoreDatabaseURL: target.URL,
					Yes:                true,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})
				requireTargetSchemaAbsent(t, ctx, target.Name)
			})

			t.Run("wrong identity leaves target unchanged", func(t *testing.T) {
				other, err := testEnvironment.NewIdentity(ctx, harness.NewIdentityArgs{
					Algorithm: algorithm,
					Directory: t.TempDir(),
					Name:      "other",
				})
				harness.RequireNoError(t, err)

				target := createRestoreTarget(t, ctx, harness.CreateTargetDatabaseArgs{})
				result := fixture.Restore(ctx, restoreCommandArgs{
					Identity:           other,
					ManifestSHA256:     fixture.ManifestSHA,
					RestoreDatabaseURL: target.URL,
					Yes:                true,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 2})
				requireTargetSchemaAbsent(t, ctx, target.Name)
			})

			t.Run("requires yes", func(t *testing.T) {
				target := createRestoreTarget(t, ctx, harness.CreateTargetDatabaseArgs{})
				result := fixture.Restore(ctx, restoreCommandArgs{
					Identity:           fixture.Identity,
					ManifestSHA256:     fixture.ManifestSHA,
					RestoreDatabaseURL: target.URL,
				})
				harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: 1})
				requireTargetSchemaAbsent(t, ctx, target.Name)
			})

		})
	}
}

func createRestoreTarget(t *testing.T, ctx context.Context, args harness.CreateTargetDatabaseArgs) *harness.Database {
	t.Helper()

	target, err := testEnvironment.CreateTargetDatabase(ctx, args)
	harness.RequireNoError(t, err)
	return target
}

func requireTargetData(t *testing.T, ctx context.Context, database string) {
	t.Helper()

	for _, query := range []struct {
		table string
		want  string
	}{
		{table: "app.customers", want: "5"},
		{table: "app.products", want: "6"},
		{table: "app.orders", want: "4"},
		{table: "app.order_items", want: "8"},
		{table: "app.payments", want: "4"},
		{table: "app.audit_log", want: "12"},
		{table: "app.order_summary", want: "4"},
	} {
		harness.RequireQuery(t, harness.QueryArgs{
			Context:      ctx,
			Environment:  testEnvironment,
			DatabaseName: database,
			SQL:          "SELECT count(*) FROM " + query.table,
			Want:         query.want,
		})
	}
}

func requireTargetRoles(t *testing.T, ctx context.Context, database string) {
	t.Helper()

	harness.RequireQuery(t, harness.QueryArgs{
		Context:      ctx,
		Environment:  testEnvironment,
		DatabaseName: database,
		SQL:          "SELECT count(*) FROM pg_roles WHERE rolname IN ('app_readonly', 'app_writer', 'e2e_app', 'e2e_reader', 'e2e_restricted', 'e2e_source')",
		Want:         "6",
	})
}

func requireTargetSchemaAbsent(t *testing.T, ctx context.Context, database string) {
	t.Helper()

	harness.RequireQuery(t, harness.QueryArgs{
		Context:      ctx,
		Environment:  testEnvironment,
		DatabaseName: database,
		SQL:          "SELECT to_regclass('app.customers') IS NULL",
		Want:         "t",
	})
}
