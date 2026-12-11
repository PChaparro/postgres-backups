//go:build e2e

// Package harness starts the real dependencies and drives the CLI for end-to-end tests.
package harness

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/network"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
)

const (
	sourceUser     = "e2e_source"
	sourcePassword = "e2e_source_password"
	sourceDatabase = "e2e_source"
	targetUser     = "e2e_target"
	targetPassword = "e2e_target_password"
	targetDatabase = "e2e_target"

	minioUser     = "e2e_minio"
	minioPassword = "e2e_minio_password"
)

var postgresImages = map[string]string{
	"16": "docker.io/library/postgres:16-bookworm@sha256:cd0e9518bda5f2ea667ff84d22795d089720c883f288e215d97ce57437e8ef37",
	"17": "docker.io/library/postgres:17-bookworm@sha256:1eff563f6c868b9b433566e9f3cf6e5c79fbd3b95bf70ec7277d376cdbfc50d7",
	"18": "docker.io/library/postgres:18-bookworm@sha256:e742a2668255221388004f3a42b6150a2103f5054ab3a4a93ae9e4f01e551c35",
}

// StartArgs holds the inputs for Start.
type StartArgs struct {
	// PGVersion selects the PostgreSQL major version.
	PGVersion string

	// RepoRoot is the repository root; it is discovered when empty.
	RepoRoot string
}

// Environment holds the shared real dependencies and paths for one E2E binary.
type Environment struct {
	PGVersion string
	RepoRoot  string
	Testdata  string
	CLI       string
	TempRoot  string
	Coverage  string
	Source    *Postgres
	Target    *Postgres
	Storage   *Storage
	GCS       *GCSStorage
	Azure     *AzureStorage
	SFTP      *SFTPStorage
}

// Start starts PostgreSQL, object storage, and the instrumented CLI.
func Start(ctx context.Context, args StartArgs) (*Environment, error) {
	version := strings.TrimSpace(args.PGVersion)
	if version == "" {
		version = "18"
	}
	image, ok := postgresImages[version]
	if !ok {
		return nil, fmt.Errorf("unsupported E2E_PG_MAJOR %q: use 16, 17, or 18", version)
	}

	repoRoot := args.RepoRoot
	if repoRoot == "" {
		var err error
		repoRoot, err = findRepoRoot()
		if err != nil {
			return nil, err
		}
	}

	if err := checkPGTools(ctx, checkPGToolsArgs{Version: version}); err != nil {
		return nil, err
	}
	if err := checkAgeTools(ctx); err != nil {
		return nil, err
	}

	tempRoot, err := os.MkdirTemp("", "postgres-backups-e2e-*")
	if err != nil {
		return nil, fmt.Errorf("create E2E temp root: %w", err)
	}

	env := &Environment{
		PGVersion: version,
		RepoRoot:  repoRoot,
		Testdata:  filepath.Join(repoRoot, "tests", "e2e", "testdata"),
		CLI:       filepath.Join(tempRoot, "postgres-backups"),
		TempRoot:  tempRoot,
		Coverage:  filepath.Join(tempRoot, "coverage"),
	}
	if err := os.MkdirAll(env.Coverage, 0o700); err != nil {
		env.Close(ctx)
		return nil, fmt.Errorf("create coverage directory: %w", err)
	}

	if err := buildCLI(ctx, buildCLIArgs{RepoRoot: repoRoot, Output: env.CLI}); err != nil {
		env.Close(ctx)
		return nil, err
	}

	env.Source, err = startPostgres(ctx, startPostgresArgs{
		Image:    image,
		User:     sourceUser,
		Password: sourcePassword,
		Database: sourceDatabase,
	})
	if err != nil {
		env.Close(ctx)
		return nil, fmt.Errorf("start source PostgreSQL: %w", err)
	}

	env.Target, err = startPostgres(ctx, startPostgresArgs{
		Image:    image,
		User:     targetUser,
		Password: targetPassword,
		Database: targetDatabase,
	})
	if err != nil {
		env.Close(ctx)
		return nil, fmt.Errorf("start target PostgreSQL: %w", err)
	}

	env.Storage, err = startStorage(ctx)
	if err != nil {
		env.Close(ctx)
		return nil, fmt.Errorf("start object storage: %w", err)
	}

	env.GCS, err = startGCSStorage(ctx)
	if err != nil {
		env.Close(ctx)
		return nil, fmt.Errorf("start GCS storage: %w", err)
	}

	env.Azure, err = startAzureStorage(ctx)
	if err != nil {
		env.Close(ctx)
		return nil, fmt.Errorf("start Azure storage: %w", err)
	}

	env.SFTP, err = startSFTPStorage(ctx)
	if err != nil {
		env.Close(ctx)
		return nil, fmt.Errorf("start SFTP storage: %w", err)
	}

	if err := env.ensureSourceRoles(ctx); err != nil {
		env.Close(ctx)
		return nil, fmt.Errorf("create source roles: %w", err)
	}

	return env, nil
}

// Close terminates the containers and removes temporary files.
func (e *Environment) Close(ctx context.Context) {
	if e == nil {
		return
	}
	if e.Storage != nil && e.Storage.Container != nil {
		_ = e.Storage.Container.Terminate(ctx)
	}
	if e.GCS != nil {
		_ = e.GCS.Close()
		if e.GCS.Container != nil {
			_ = e.GCS.Container.Terminate(ctx)
		}
	}
	if e.Azure != nil && e.Azure.Container != nil {
		_ = e.Azure.Container.Terminate(ctx)
	}
	if e.SFTP != nil {
		e.SFTP.Close(ctx)
	}
	if e.Target != nil && e.Target.Container != nil {
		_ = e.Target.Container.Terminate(ctx)
	}
	if e.Source != nil && e.Source.Container != nil {
		_ = e.Source.Container.Terminate(ctx)
	}
	if e.TempRoot != "" {
		_ = os.RemoveAll(e.TempRoot)
	}
}

type startPostgresArgs struct {
	Image    string
	User     string
	Password string
	Database string
}

// loopbackHostConfig publishes one container port only on the loopback
// interface and lets the runtime choose the host port.
func loopbackHostConfig(port string) func(*container.HostConfig) {
	return loopbackHostConfigAt(loopbackHostConfigAtArgs{
		Port:     port,
		HostPort: "0",
	})
}

// loopbackHostConfigAtArgs identifies the container and fixed host ports.
type loopbackHostConfigAtArgs struct {
	Port     string
	HostPort string
}

// loopbackHostConfigAt publishes one container port on a fixed loopback host
// port.
func loopbackHostConfigAt(args loopbackHostConfigAtArgs) func(*container.HostConfig) {
	return func(hostConfig *container.HostConfig) {
		hostConfig.PortBindings = network.PortMap{
			network.MustParsePort(args.Port): []network.PortBinding{{
				HostIP:   netip.MustParseAddr("127.0.0.1"),
				HostPort: args.HostPort,
			}},
		}
	}
}

func startPostgres(ctx context.Context, args startPostgresArgs) (*Postgres, error) {
	request := testcontainers.ContainerRequest{
		Image:              args.Image,
		ExposedPorts:       []string{"5432/tcp"},
		HostConfigModifier: loopbackHostConfig("5432/tcp"),
		Env: map[string]string{
			"POSTGRES_USER":     args.User,
			"POSTGRES_PASSWORD": args.Password,
			"POSTGRES_DB":       args.Database,
		},
		WaitingFor: wait.ForLog("database system is ready to accept connections").
			WithOccurrence(2).
			WithStartupTimeout(2 * time.Minute),
	}
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{
		ContainerRequest: request,
		Started:          true,
	})
	if err != nil {
		return nil, err
	}

	host, err := container.Host(ctx)
	if err != nil {
		_ = container.Terminate(ctx)
		return nil, err
	}
	port, err := container.MappedPort(ctx, "5432/tcp")
	if err != nil {
		_ = container.Terminate(ctx)
		return nil, err
	}

	return &Postgres{
		Container: container,
		Host:      host,
		Port:      port.Port(),
		User:      args.User,
		Password:  args.Password,
		Database:  args.Database,
	}, nil
}

type buildCLIArgs struct {
	RepoRoot string
	Output   string
}

func buildCLI(ctx context.Context, args buildCLIArgs) error {
	command := exec.CommandContext(ctx, "go", "build", "-cover", "-o", args.Output, "./cmd/cli")
	command.Dir = args.RepoRoot
	if output, err := command.CombinedOutput(); err != nil {
		return fmt.Errorf("build instrumented CLI: %w\n%s", err, output)
	}
	return nil
}

type checkPGToolsArgs struct {
	Version string
}

func checkPGTools(ctx context.Context, args checkPGToolsArgs) error {
	tools := []string{"pg_dump", "pg_restore", "psql"}
	for _, name := range tools {
		path, err := exec.LookPath(name)
		if err != nil {
			return fmt.Errorf("%s not found in PATH: install PostgreSQL %s client tools or set PATH", name, args.Version)
		}
		output, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
		if err != nil {
			return fmt.Errorf("check %s version: %w\n%s", name, err, output)
		}
		major, err := postgresMajor(string(output))
		if err != nil {
			return fmt.Errorf("parse %s version: %w", name, err)
		}
		if major != args.Version {
			return fmt.Errorf("%s is PostgreSQL %s but E2E_PG_MAJOR is %s; put /usr/lib/postgresql/%s/bin first in PATH", name, major, args.Version, args.Version)
		}
	}
	return nil
}

func checkAgeTools(ctx context.Context) error {
	for _, name := range []string{"age", "age-keygen"} {
		path, err := exec.LookPath(name)
		if err != nil {
			return fmt.Errorf("%s not found in PATH: install age v1.4", name)
		}
		output, err := exec.CommandContext(ctx, path, "--version").CombinedOutput()
		if err != nil {
			return fmt.Errorf("check %s version: %w\n%s", name, err, output)
		}
		if !strings.Contains(strings.ToLower(string(output)), "v1.4") {
			return fmt.Errorf("%s must be v1.4, got %s", name, strings.TrimSpace(string(output)))
		}
	}
	return nil
}

func postgresMajor(version string) (string, error) {
	match := regexp.MustCompile(`PostgreSQL\)\s+(\d+)`).FindStringSubmatch(version)
	if len(match) != 2 {
		return "", fmt.Errorf("unexpected version output %q", version)
	}
	if _, err := strconv.Atoi(match[1]); err != nil {
		return "", err
	}
	return match[1], nil
}

func findRepoRoot() (string, error) {
	current, err := os.Getwd()
	if err != nil {
		return "", err
	}
	for {
		if _, err := os.Stat(filepath.Join(current, "go.mod")); err == nil {
			return current, nil
		}
		parent := filepath.Dir(current)
		if parent == current {
			return "", fmt.Errorf("go.mod not found from %s", current)
		}
		current = parent
	}
}

func randomHex() string {
	var buffer [8]byte
	if _, err := rand.Read(buffer[:]); err != nil {
		panic(fmt.Sprintf("read random bytes: %v", err))
	}
	return hex.EncodeToString(buffer[:])
}
