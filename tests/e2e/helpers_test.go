//go:build e2e

package e2e

import (
	"context"
	"fmt"
	"maps"
	"os"
	"testing"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	"github.com/PChaparro/postgres-backups/tests/e2e/harness"
)

type objectBucket interface {
	PutObject(context.Context, harness.PutObjectArgs) error
	GetObject(context.Context, harness.GetObjectArgs) ([]byte, error)
	StatObject(context.Context, harness.StatObjectArgs) (int64, error)
	DeleteObject(context.Context, harness.DeleteObjectArgs) error
	CorruptObject(context.Context, harness.ObjectArgs) error
	TruncateObject(context.Context, harness.ObjectArgs) error
	ObjectExists(context.Context, harness.ObjectArgs) (bool, error)
}

type backupFixture struct {
	Source             *harness.Database
	Provider           config.StorageProvider
	ReplicaProvider    config.StorageProvider
	BucketName         string
	Bucket             objectBucket
	ReplicaBuckets     []objectBucket
	ReplicaBucketNames []string
	Identity           *harness.Identity
	RunID              string
	ManifestSHA        string
	Manifest           domainManifest.Manifest
	Keys               domainManifest.ObjectKeys
	WorkDir            string
	Environment        map[string]string
	ValidTargetsJSON   string
	Result             *harness.CLIResult
}

type backupFixtureArgs struct {
	Provider        config.StorageProvider
	ReplicaProvider config.StorageProvider
	Algorithm       constants.EncryptionAlgorithm
	IncludeGlobals  bool
	Compression     constants.Compression
	ReplicaCount    int
	ReplicaFailure  bool
	ExpectedExit    int
	Retention       bool
	PrimaryEndpoint string
	ExtraEnv        map[string]string
	BeforeBackup    func(*backupFixture)
}

func runBackupFixture(t *testing.T, ctx context.Context, args backupFixtureArgs) *backupFixture {
	t.Helper()

	source, err := testEnvironment.CreateSourceDatabase(ctx)
	harness.RequireNoError(t, err)
	t.Cleanup(func() {
		cleanupCtx, cleanupCancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cleanupCancel()
		_ = testEnvironment.DropDatabase(cleanupCtx, harness.DropDatabaseArgs{Name: source.Name})
	})

	provider := args.Provider
	if provider == "" {
		provider = config.StorageProviderS3
	}
	replicaProvider := args.ReplicaProvider
	if replicaProvider == "" {
		replicaProvider = provider
	}

	primaryBucketName, primaryBucket := createFixtureBucket(t, ctx, provider)

	targets := []config.StorageTarget{
		fixtureTarget(t, provider, harness.TargetArgs{
			Name:     "primary",
			Role:     constants.StorageRolePrimary,
			Bucket:   primaryBucketName,
			Endpoint: args.PrimaryEndpoint,
		}),
	}
	replicaBuckets := make([]objectBucket, 0, args.ReplicaCount)
	replicaBucketNames := make([]string, 0, args.ReplicaCount)
	for index := 0; index < args.ReplicaCount; index++ {
		replicaBucketName, replicaBucket := createFixtureBucket(t, ctx, replicaProvider)
		replicaBuckets = append(replicaBuckets, replicaBucket)
		replicaBucketNames = append(replicaBucketNames, replicaBucketName)
		targets = append(targets, fixtureTarget(t, replicaProvider, harness.TargetArgs{
			Name:   fmt.Sprintf("replica-%d", index+1),
			Role:   constants.StorageRoleReplica,
			Bucket: replicaBucketName,
		}))
	}

	validTargetsJSON, err := testEnvironment.Storage.TargetsJSON(targets...)
	harness.RequireNoError(t, err)

	if args.ReplicaFailure {
		if len(targets) < 2 {
			t.Fatal("replica failure requires at least one replica target")
		}
		switch replicaTarget := targets[len(targets)-1].(type) {
		case *config.S3Target:
			replicaTarget.EndpointURL = "http://127.0.0.1:1"
		case *config.GCSTarget:
			replicaTarget.EndpointURL = "http://127.0.0.1:1"
		case *config.AzureTarget:
			replicaTarget.BlobEndpoint = "http://127.0.0.1:1"
		case *config.SFTPTarget:
			replicaTarget.Host = "127.0.0.1"
			replicaTarget.Port = 1
		default:
			t.Fatal("replica failure requires a supported replica target")
		}
	}
	targetsJSON, err := testEnvironment.Storage.TargetsJSON(targets...)
	harness.RequireNoError(t, err)

	identityDir := t.TempDir()
	identity, err := testEnvironment.NewIdentity(ctx, harness.NewIdentityArgs{
		Algorithm: args.Algorithm,
		Directory: identityDir,
		Name:      "backup",
	})
	harness.RequireNoError(t, err)

	environment, err := identity.Env()
	harness.RequireNoError(t, err)
	maps.Copy(environment, providerEnvironment(provider))
	if args.ReplicaCount > 0 {
		maps.Copy(environment, providerEnvironment(replicaProvider))
	}
	environment["DATABASE_URL"] = source.URL
	environment["STORAGE_TARGETS"] = targetsJSON
	environment["INCLUDE_GLOBALS"] = fmt.Sprintf("%t", args.IncludeGlobals)
	environment["RETENTION_ENABLED"] = "false"
	if args.Retention {
		environment["RETENTION_ENABLED"] = "true"
		environment["RETENTION_MIN_COUNT"] = "0"
	}
	if args.Compression != "" {
		environment["COMPRESSION"] = string(args.Compression)
	}
	for key, value := range args.ExtraEnv {
		environment[key] = value
	}

	workDir := t.TempDir()
	fixture := &backupFixture{
		Source:             source,
		Provider:           provider,
		ReplicaProvider:    replicaProvider,
		BucketName:         primaryBucketName,
		Bucket:             primaryBucket,
		ReplicaBuckets:     replicaBuckets,
		ReplicaBucketNames: replicaBucketNames,
		Identity:           identity,
		WorkDir:            workDir,
		Environment:        environment,
		ValidTargetsJSON:   validTargetsJSON,
	}
	if args.BeforeBackup != nil {
		args.BeforeBackup(fixture)
	}

	command := []string{"backup", "--encryption", string(args.Algorithm)}
	if args.Compression != "" {
		command = append(command, "--compression", string(args.Compression))
	}

	result, err := testEnvironment.RunCLI(ctx, harness.CLIArgs{
		Args: command,
		Env:  environment,
		Dir:  workDir,
	})
	harness.RequireNoError(t, err)
	harness.RequireExitCode(t, harness.ExitCodeArgs{Result: *result, Want: args.ExpectedExit})

	committed := harness.RequireLog(t, harness.LogArgs{Result: *result, Message: "backup committed"})
	runID := harness.StringField(committed, "run_id")
	manifestSHA := harness.StringField(committed, "manifest_sha256")
	if runID == "" {
		t.Fatal("backup committed log is missing run_id")
	}
	if manifestSHA == "" {
		t.Fatal("backup committed log is missing manifest_sha256")
	}

	read, err := testEnvironment.ReadManifest(ctx, harness.ReadManifestArgs{
		Provider: provider,
		Bucket:   primaryBucketName,
		RunID:    runID,
		Identity: identity,
	})
	harness.RequireNoError(t, err)

	fixture.RunID = runID
	fixture.ManifestSHA = manifestSHA
	fixture.Manifest = read.Manifest
	fixture.Keys = domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{Prefix: "", RunID: runID})
	fixture.Result = result
	return fixture
}

func (f *backupFixture) Object(t *testing.T, kind string) domainManifest.ManifestObject {
	t.Helper()
	object, ok := domainManifest.FindObject(domainManifest.FindObjectArgs{
		Objects: f.Manifest.Objects,
		Kind:    kind,
	})
	if !ok {
		t.Fatalf("manifest is missing object kind %q", kind)
	}
	return object
}

func requireEmptyDir(t *testing.T, path string) {
	t.Helper()
	entries, err := os.ReadDir(path)
	harness.RequireNoError(t, err)
	if len(entries) != 0 {
		t.Fatalf("temporary directory is not empty: %v", entries)
	}
}

func requireObjectLogs(t *testing.T, result harness.CLIResult, want int) {
	t.Helper()
	count := 0
	for _, entry := range result.Logs() {
		if harness.StringField(entry, "message") == "backup object verified" {
			count++
		}
	}
	if count != want {
		t.Fatalf("unexpected verified object log count: got %d want %d", count, want)
	}
}

type verifyCommandArgs struct {
	Identity       *harness.Identity
	ManifestSHA256 string
	AllowUntrusted bool
	Dir            string
}

func (f *backupFixture) Verify(ctx context.Context, args verifyCommandArgs) *harness.CLIResult {
	environment := maps.Clone(f.Environment)
	if args.Identity != nil {
		identityEnv, err := args.Identity.Env()
		if err != nil {
			panic(err)
		}
		maps.Copy(environment, identityEnv)
	}

	command := []string{"verify", "--run-id", f.RunID}
	if args.ManifestSHA256 != "" {
		command = append(command, "--manifest-sha256", args.ManifestSHA256)
	}
	if args.AllowUntrusted {
		command = append(command, "--allow-untrusted-manifest")
	}

	result, err := testEnvironment.RunCLI(ctx, harness.CLIArgs{
		Args: command,
		Env:  environment,
		Dir:  args.Dir,
	})
	if err != nil {
		panic(err)
	}
	return result
}

type decryptCommandArgs struct {
	Identity       *harness.Identity
	ManifestSHA256 string
	Object         string
	Output         string
	Stdout         bool
	Force          bool
}

func (f *backupFixture) Decrypt(ctx context.Context, args decryptCommandArgs) *harness.CLIResult {
	environment := maps.Clone(f.Environment)
	if args.Identity != nil {
		identityEnv, err := args.Identity.Env()
		if err != nil {
			panic(err)
		}
		maps.Copy(environment, identityEnv)
	}

	command := []string{"decrypt", "--run-id", f.RunID}
	if args.ManifestSHA256 != "" {
		command = append(command, "--manifest-sha256", args.ManifestSHA256)
	}
	if args.Object != "" {
		command = append(command, "--object", args.Object)
	}
	if args.Output != "" {
		command = append(command, "--output", args.Output)
	}
	if args.Stdout {
		command = append(command, "--stdout")
	}
	if args.Force {
		command = append(command, "--force")
	}

	result, err := testEnvironment.RunCLI(ctx, harness.CLIArgs{
		Args: command,
		Env:  environment,
	})
	if err != nil {
		panic(err)
	}
	return result
}

type restoreCommandArgs struct {
	Identity           *harness.Identity
	ManifestSHA256     string
	RestoreDatabaseURL string
	Jobs               int
	Yes                bool
}

func (f *backupFixture) Restore(ctx context.Context, args restoreCommandArgs) *harness.CLIResult {
	environment := maps.Clone(f.Environment)
	if args.Identity != nil {
		identityEnv, err := args.Identity.Env()
		if err != nil {
			panic(err)
		}
		maps.Copy(environment, identityEnv)
	}
	if args.RestoreDatabaseURL != "" {
		environment["RESTORE_DATABASE_URL"] = args.RestoreDatabaseURL
	}

	command := []string{"restore", "--run-id", f.RunID}
	if args.ManifestSHA256 != "" {
		command = append(command, "--manifest-sha256", args.ManifestSHA256)
	}
	if args.Jobs != 0 {
		command = append(command, "--jobs", fmt.Sprintf("%d", args.Jobs))
	}
	if args.Yes {
		command = append(command, "--yes")
	}

	result, err := testEnvironment.RunCLI(ctx, harness.CLIArgs{
		Args: command,
		Env:  environment,
	})
	if err != nil {
		panic(err)
	}
	return result
}

type replicateCommandArgs struct {
	TargetsJSON string
	Target      string
	DryRun      bool
	Concurrency int
}

func (f *backupFixture) Replicate(ctx context.Context, args replicateCommandArgs) *harness.CLIResult {
	environment := maps.Clone(f.Environment)
	if args.TargetsJSON != "" {
		environment["STORAGE_TARGETS"] = args.TargetsJSON
	}

	command := []string{"replicate", "--run-id", f.RunID}
	if args.Target != "" {
		command = append(command, "--target", args.Target)
	}
	if args.DryRun {
		command = append(command, "--dry-run")
	}
	if args.Concurrency != 0 {
		command = append(command, "--concurrency", fmt.Sprintf("%d", args.Concurrency))
	}

	result, err := testEnvironment.RunCLI(ctx, harness.CLIArgs{
		Args: command,
		Env:  environment,
	})
	if err != nil {
		panic(err)
	}
	return result
}

type reconcileCommandArgs struct {
	TargetsJSON string
	Since       string
	Limit       int
}

func (f *backupFixture) Reconcile(ctx context.Context, args reconcileCommandArgs) *harness.CLIResult {
	environment := maps.Clone(f.Environment)
	if args.TargetsJSON != "" {
		environment["STORAGE_TARGETS"] = args.TargetsJSON
	}

	command := []string{"reconcile"}
	if args.Since != "" {
		command = append(command, "--since", args.Since)
	}
	if args.Limit != 0 {
		command = append(command, "--limit", fmt.Sprintf("%d", args.Limit))
	}

	result, err := testEnvironment.RunCLI(ctx, harness.CLIArgs{
		Args: command,
		Env:  environment,
	})
	if err != nil {
		panic(err)
	}
	return result
}

// createFixtureBucket creates one bucket on the requested provider.
func createFixtureBucket(
	t *testing.T,
	ctx context.Context,
	provider config.StorageProvider,
) (string, objectBucket) {
	t.Helper()

	switch provider {
	case config.StorageProviderS3:
		name, err := testEnvironment.Storage.CreateBucket(ctx)
		harness.RequireNoError(t, err)
		return name, testEnvironment.Storage.Bucket(name)
	case config.StorageProviderGCS:
		name, err := testEnvironment.GCS.CreateBucket(ctx)
		harness.RequireNoError(t, err)
		return name, testEnvironment.GCS.Bucket(name)
	case config.StorageProviderAzure:
		name, err := testEnvironment.Azure.CreateBucket(ctx)
		harness.RequireNoError(t, err)
		return name, testEnvironment.Azure.Bucket(name)
	case config.StorageProviderSFTP:
		name, err := testEnvironment.SFTP.CreateBucket(ctx)
		harness.RequireNoError(t, err)
		return name, testEnvironment.SFTP.Bucket(name)
	default:
		t.Fatalf("unsupported fixture provider %q", provider)
		return "", nil
	}
}

// fixtureTarget builds a target for the requested provider.
func fixtureTarget(
	t *testing.T,
	provider config.StorageProvider,
	args harness.TargetArgs,
) config.StorageTarget {
	t.Helper()

	switch provider {
	case config.StorageProviderS3:
		return testEnvironment.Storage.Target(args)
	case config.StorageProviderGCS:
		return testEnvironment.GCS.Target(args)
	case config.StorageProviderAzure:
		return testEnvironment.Azure.Target(args)
	case config.StorageProviderSFTP:
		return testEnvironment.SFTP.Target(args)
	default:
		t.Fatalf("unsupported fixture provider %q", provider)
		return nil
	}
}

// providerEnvironment returns the environment needed by one provider.
func providerEnvironment(provider config.StorageProvider) map[string]string {
	switch provider {
	case config.StorageProviderGCS:
		return testEnvironment.GCS.Env()
	default:
		return nil
	}
}
