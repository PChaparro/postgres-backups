package postgres

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"regexp"
	"strings"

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

	globalsFile, err := os.Open(request.SQLPath)
	if err != nil {
		return fmt.Errorf("open globals SQL: %w", err)
	}
	defer func() {
		if closeErr := globalsFile.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close globals SQL: %w", closeErr))
		}
	}()

	environment := buildChildEnv(buildChildEnvArgs{
		parent:       os.Environ(),
		settings:     settings,
		passfilePath: passfilePath,
	})

	// Existing roles are allowed because a prepared target may already contain
	// the grantor and the roles it administers. Any other psql error fails the
	// restore, although psql may already have applied preceding statements.
	stderr, err := runProcessCapture(runProcessArgs{
		ctx:         ctx,
		program:     "psql",
		arguments:   []string{"--no-psqlrc", "--no-password", "--set=ON_ERROR_STOP=0"},
		environment: withCLocale(environment),
		stdin:       globalsFile,
		stdout:      io.Discard,
	})
	if err != nil {
		return err
	}

	return validateGlobalsStderr(stderr)
}

var duplicateRoleError = regexp.MustCompile(`^ERROR:\s+role\s+"(?:[^"]|"")*"\s+already exists$`)

// validateGlobalsStderr accepts duplicate-role errors from a prepared target
// and rejects every other psql error.
func validateGlobalsStderr(stderr string) error {
	if strings.Contains(stderr, "[stderr truncated]") {
		return errors.New("psql stderr exceeded the capture limit")
	}

	for rawLine := range strings.SplitSeq(stderr, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if duplicateRoleError.MatchString(line) {
			continue
		}
		if strings.HasPrefix(line, "ERROR:") || strings.HasPrefix(line, "FATAL:") {
			return fmt.Errorf("psql reported an unexpected error: %s", line)
		}
	}

	return nil
}

// withCLocale forces English PostgreSQL messages so stderr validation is
// independent of the host locale.
func withCLocale(environment []string) []string {
	filtered := make([]string, 0, len(environment)+1)
	for _, entry := range environment {
		if strings.HasPrefix(entry, "LC_ALL=") || strings.HasPrefix(entry, "LANG=") {
			continue
		}
		filtered = append(filtered, entry)
	}

	return append(filtered, "LC_ALL=C")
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
	_, err := runProcessCapture(args)
	return err
}

// runProcessCapture executes one PostgreSQL tool and returns its captured
// stderr even when the command succeeds.
func runProcessCapture(args runProcessArgs) (string, error) {
	command := exec.CommandContext(args.ctx, args.program, args.arguments...)
	command.Env = args.environment
	command.Stdin = args.stdin
	command.Stdout = args.stdout

	stderr := newLimitedBuffer(stderrLimit)
	command.Stderr = stderr

	if err := command.Run(); err != nil {
		return stderr.String(), waitError(waitErrorArgs{
			program: args.program,
			err:     err,
			stderr:  stderr.String(),
		})
	}

	return stderr.String(), nil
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
