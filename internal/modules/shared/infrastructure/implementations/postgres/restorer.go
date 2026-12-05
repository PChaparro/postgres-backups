package postgres

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
)

// Restorer runs pg_restore and psql from PATH.
type Restorer struct{}

var _ definitions.Restorer = (*Restorer)(nil)

// NewRestorer returns a PostgreSQL restorer.
func NewRestorer() *Restorer {
	return &Restorer{}
}

// Restore applies a validated plaintext custom-format dump to the target.
func (r *Restorer) Restore(ctx context.Context, request definitions.RestoreRequest) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if request.DumpPath == "" {
		return errors.New("pg_restore: dump path is required")
	}
	if request.Jobs < 1 {
		return errors.New("pg_restore: jobs must be at least 1")
	}

	settings, err := parseDatabaseURL(request.DatabaseURL)
	if err != nil {
		return err
	}
	passfilePath, err := createPassfile(settings)
	if err != nil {
		return err
	}
	defer func() {
		err = joinPassfileRemoval(joinPassfileRemovalArgs{
			Err:  err,
			Path: passfilePath,
		})
	}()

	dumpFile, err := os.Open(request.DumpPath)
	if err != nil {
		return fmt.Errorf("open dump: %w", err)
	}
	defer func() {
		if closeErr := dumpFile.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close dump: %w", closeErr))
		}
	}()

	arguments := []string{
		"--exit-on-error",
		"--no-password",
		"--dbname=" + settings.database,
	}
	var stdin io.Reader
	if request.Jobs > 1 {
		arguments = append(arguments, fmt.Sprintf("--jobs=%d", request.Jobs), request.DumpPath)
	} else {
		stdin = dumpFile
	}

	return runProcess(runProcessArgs{
		ctx:       ctx,
		program:   "pg_restore",
		arguments: arguments,
		environment: buildChildEnv(buildChildEnvArgs{
			parent:       os.Environ(),
			settings:     settings,
			passfilePath: passfilePath,
		}),
		stdin:  stdin,
		stdout: io.Discard,
	})
}

// RestoreGlobals applies a validated globals SQL script to the target.
func (r *Restorer) RestoreGlobals(ctx context.Context, request definitions.RestoreGlobalsRequest) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if request.SQLPath == "" {
		return errors.New("psql: globals path is required")
	}

	settings, err := parseDatabaseURL(request.DatabaseURL)
	if err != nil {
		return err
	}
	passfilePath, err := createPassfile(settings)
	if err != nil {
		return err
	}
	defer func() {
		err = joinPassfileRemoval(joinPassfileRemovalArgs{
			Err:  err,
			Path: passfilePath,
		})
	}()

	sqlFile, err := os.Open(request.SQLPath)
	if err != nil {
		return fmt.Errorf("open globals SQL: %w", err)
	}
	defer func() {
		if closeErr := sqlFile.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close globals SQL: %w", closeErr))
		}
	}()

	return runProcess(runProcessArgs{
		ctx:       ctx,
		program:   "psql",
		arguments: []string{"--no-psqlrc", "--no-password", "--set=ON_ERROR_STOP=1"},
		environment: buildChildEnv(buildChildEnvArgs{
			parent:       os.Environ(),
			settings:     settings,
			passfilePath: passfilePath,
		}),
		stdin:  sqlFile,
		stdout: io.Discard,
	})
}

// ListTOC validates a plaintext custom-format dump by listing its table of contents.
func (r *Restorer) ListTOC(ctx context.Context, request definitions.ListTOCRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if request.DumpPath == "" {
		return errors.New("pg_restore: dump path is required")
	}

	return runProcess(runProcessArgs{
		ctx:         ctx,
		program:     "pg_restore",
		arguments:   []string{"--list", request.DumpPath},
		environment: buildChildEnv(buildChildEnvArgs{parent: os.Environ()}),
		stdout:      io.Discard,
	})
}

// runProcessArgs holds the inputs for runProcess.
type runProcessArgs struct {
	ctx         context.Context
	program     string
	arguments   []string
	environment []string
	stdin       io.Reader
	stdout      io.Writer
}

// runProcess executes one PostgreSQL tool and returns a contextual error with
// its captured stderr.
func runProcess(args runProcessArgs) error {
	command := exec.CommandContext(args.ctx, args.program, args.arguments...)
	command.Env = args.environment
	command.Stdin = args.stdin
	command.Stdout = args.stdout

	stderr := newLimitedBuffer(stderrLimit)
	command.Stderr = stderr

	if err := command.Run(); err != nil {
		return waitError(waitErrorArgs{
			program: args.program,
			err:     err,
			stderr:  stderr.String(),
		})
	}

	return nil
}

// joinPassfileRemovalArgs holds the inputs for joinPassfileRemoval.
type joinPassfileRemovalArgs struct {
	Err  error
	Path string
}

// joinPassfileRemoval adds a pgpass cleanup failure to the operation result.
func joinPassfileRemoval(args joinPassfileRemovalArgs) error {
	if removeErr := os.Remove(args.Path); removeErr != nil {
		return errors.Join(args.Err, fmt.Errorf("remove pgpass file: %w", removeErr))
	}

	return args.Err
}
