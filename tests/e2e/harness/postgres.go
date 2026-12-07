//go:build e2e

package harness

import (
	"bytes"
	"context"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/testcontainers/testcontainers-go"
)

// Postgres holds one disposable PostgreSQL container.
type Postgres struct {
	Container testcontainers.Container
	Host      string
	Port      string
	User      string
	Password  string
	Database  string
}

// Database identifies one disposable database and its connection URL.
type Database struct {
	Name string
	URL  string
}

// CreateSourceDatabase creates and seeds a source database.
func (e *Environment) CreateSourceDatabase(ctx context.Context) (*Database, error) {
	name := "e2e_src_" + randomHex()
	if err := e.Source.createDatabase(ctx, createDatabaseArgs{Name: name, Owner: sourceUser}); err != nil {
		return nil, err
	}

	database := &Database{Name: name, URL: e.Source.url(name)}
	cleanup := true
	defer func() {
		if cleanup {
			_ = e.Source.dropDatabase(ctx, name)
		}
	}()

	if err := e.Source.runFile(ctx, runFileArgs{Database: name, Path: filepath.Join(e.Testdata, "schema.sql")}); err != nil {
		return nil, err
	}
	if err := e.Source.runFile(ctx, runFileArgs{Database: name, Path: filepath.Join(e.Testdata, "seed.sql")}); err != nil {
		return nil, err
	}
	if _, err := e.Source.exec(ctx, execArgs{
		Database: name,
		SQL: fmt.Sprintf(
			`REVOKE CONNECT ON DATABASE %s FROM PUBLIC; GRANT CONNECT ON DATABASE %s TO e2e_source, e2e_app, e2e_reader;`,
			quoteIdentifier(name),
			quoteIdentifier(name),
		),
	}); err != nil {
		return nil, err
	}

	cleanup = false
	return database, nil
}

// CreateTargetDatabase resets the target cluster and creates one restore database.
func (e *Environment) CreateTargetDatabase(ctx context.Context, args CreateTargetDatabaseArgs) (*Database, error) {
	if err := e.ResetTargetCluster(ctx); err != nil {
		return nil, err
	}

	name := "e2e_dst_" + randomHex()
	if err := e.Target.createDatabase(ctx, createDatabaseArgs{Name: name, Owner: targetUser}); err != nil {
		return nil, err
	}
	database := &Database{Name: name, URL: e.Target.url(name)}

	if args.WithAppRoles {
		if err := e.Target.runFile(ctx, runFileArgs{Database: targetDatabase, Path: filepath.Join(e.Testdata, "roles.sql")}); err != nil {
			return nil, err
		}
	}
	if args.EnsureSourceRole {
		if _, err := e.Target.exec(ctx, execArgs{
			Database: targetDatabase,
			SQL:      `DO $$ BEGIN IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'e2e_source') THEN CREATE ROLE e2e_source NOLOGIN; END IF; END $$;`,
		}); err != nil {
			return nil, err
		}
	}
	if args.PrepareGlobalsGrantor {
		if _, err := e.Target.exec(ctx, execArgs{
			Database: targetDatabase,
			SQL: `DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app_readonly') THEN
        CREATE ROLE app_readonly NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'app_writer') THEN
        CREATE ROLE app_writer NOLOGIN;
    END IF;
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'e2e_source') THEN
        CREATE ROLE e2e_source NOLOGIN;
    END IF;
END
$$;
GRANT app_readonly, app_writer TO e2e_source WITH ADMIN OPTION;`,
		}); err != nil {
			return nil, err
		}
	}
	return database, nil
}

// CreateTargetDatabaseArgs holds the inputs for CreateTargetDatabase.
type CreateTargetDatabaseArgs struct {
	// WithAppRoles creates the application roles before a restore without globals.
	WithAppRoles bool

	// EnsureSourceRole creates the dump owner role before a restore without globals.
	EnsureSourceRole bool

	// PrepareGlobalsGrantor creates the grantor and its ADMIN OPTION before a
	// globals restore whose GRANT statements name e2e_source as grantor.
	PrepareGlobalsGrantor bool
}

// ResetTargetCluster removes every database and role created by previous tests.
// It runs serially, and its role list must stay in sync with
// tests/e2e/testdata/roles.sql.
func (e *Environment) ResetTargetCluster(ctx context.Context) error {
	output, err := e.Target.exec(ctx, execArgs{
		Database: targetDatabase,
		SQL:      `SELECT datname FROM pg_database WHERE datname NOT IN ('postgres', 'template0', 'template1', 'e2e_target');`,
	})
	if err != nil {
		return err
	}
	for _, name := range strings.Split(strings.TrimSpace(output), "\n") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		if _, err := e.Target.exec(ctx, execArgs{
			Database: targetDatabase,
			SQL:      "DROP DATABASE IF EXISTS " + quoteIdentifier(name) + " WITH (FORCE);",
		}); err != nil {
			return err
		}
	}

	_, err = e.Target.exec(ctx, execArgs{
		Database: targetDatabase,
		SQL: `DO $$
DECLARE role_name text;
BEGIN
    FOREACH role_name IN ARRAY ARRAY['app_readonly', 'app_writer', 'e2e_app', 'e2e_reader', 'e2e_restricted', 'e2e_source']
    LOOP
        IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = role_name) THEN
            EXECUTE format('DROP OWNED BY %I', role_name);
            EXECUTE format('DROP ROLE %I', role_name);
        END IF;
    END LOOP;
END
$$;`,
	})
	return err
}

// DropDatabase removes one disposable database.
func (e *Environment) DropDatabase(ctx context.Context, args DropDatabaseArgs) error {
	return e.Source.dropDatabase(ctx, args.Name)
}

// DropDatabaseArgs holds the inputs for DropDatabase.
type DropDatabaseArgs struct {
	Name string
}

// QueryTargetScalarArgs holds the inputs for QueryTargetScalar.
type QueryTargetScalarArgs struct {
	Database string
	SQL      string
}

// QueryTargetScalar returns one value from the target database.
func (e *Environment) QueryTargetScalar(ctx context.Context, args QueryTargetScalarArgs) (string, error) {
	output, err := e.Target.exec(ctx, execArgs{Database: args.Database, SQL: args.SQL})
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(output), nil
}

func (p *Postgres) url(database string) string {
	connection := &url.URL{
		Scheme:   "postgres",
		User:     url.UserPassword(p.User, p.Password),
		Host:     net.JoinHostPort(p.Host, p.Port),
		Path:     "/" + database,
		RawQuery: "sslmode=disable",
	}
	return connection.String()
}

type createDatabaseArgs struct {
	Name  string
	Owner string
}

func (p *Postgres) createDatabase(ctx context.Context, args createDatabaseArgs) error {
	_, err := p.exec(ctx, execArgs{
		Database: p.Database,
		SQL:      "CREATE DATABASE " + quoteIdentifier(args.Name) + " OWNER " + quoteIdentifier(args.Owner) + ";",
	})
	return err
}

func (p *Postgres) dropDatabase(ctx context.Context, name string) error {
	_, err := p.exec(ctx, execArgs{
		Database: p.Database,
		SQL:      "DROP DATABASE IF EXISTS " + quoteIdentifier(name) + " WITH (FORCE);",
	})
	return err
}

func (e *Environment) ensureSourceRoles(ctx context.Context) error {
	return e.Source.runFile(ctx, runFileArgs{
		Database: sourceDatabase,
		Path:     filepath.Join(e.Testdata, "roles.sql"),
	})
}

type execArgs struct {
	Database string
	SQL      string
}

type runFileArgs struct {
	Database string
	Path     string
}

func (p *Postgres) exec(ctx context.Context, args execArgs) (string, error) {
	return p.psql(ctx, psqlArgs{Database: args.Database, SQL: args.SQL})
}

func (p *Postgres) runFile(ctx context.Context, args runFileArgs) error {
	_, err := p.psql(ctx, psqlArgs{Database: args.Database, Path: args.Path})
	return err
}

type psqlArgs struct {
	Database string
	SQL      string
	Path     string
}

func (p *Postgres) psql(ctx context.Context, args psqlArgs) (string, error) {
	commandArgs := []string{"-X", "-q", "-A", "-t", "-v", "ON_ERROR_STOP=1"}
	if args.Path != "" {
		commandArgs = append(commandArgs, "-f", args.Path)
	} else {
		commandArgs = append(commandArgs, "-c", args.SQL)
	}

	command := exec.CommandContext(ctx, "psql", commandArgs...)
	command.Env = baseEnv(map[string]string{
		"PGHOST":     p.Host,
		"PGPORT":     p.Port,
		"PGUSER":     p.User,
		"PGPASSWORD": p.Password,
		"PGDATABASE": args.Database,
		"PGSSLMODE":  "disable",
	})
	var stdout bytes.Buffer
	var stderr bytes.Buffer
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		return "", fmt.Errorf("psql %s: %w: %s", args.Database, err, strings.TrimSpace(stderr.String()))
	}
	return stdout.String(), nil
}

func quoteIdentifier(value string) string {
	return `"` + strings.ReplaceAll(value, `"`, `""`) + `"`
}
