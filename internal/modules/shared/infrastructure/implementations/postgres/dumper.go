// Package postgres implements PostgreSQL backup contracts using pg_dump.
package postgres

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"sync"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
)

// stderrLimit is the maximum number of pg_dump stderr bytes retained for error messages.
const stderrLimit = 64 * 1024

var _ definitions.Dumper = (*Dumper)(nil)

var _ definitions.DumpStream = (*dumpStream)(nil)

// Dumper runs pg_dump from PATH.
type Dumper struct{}

// NewDumper returns a pg_dump backed Dumper.
func NewDumper() *Dumper {
	return &Dumper{}
}

// Dump starts a pg_dump process and returns its output stream.
func (d *Dumper) Dump(ctx context.Context, request definitions.DumpRequest) (definitions.DumpStream, error) {
	compression, err := compressionArgument(request.Compression)
	if err != nil {
		return nil, err
	}

	settings, err := parseDatabaseURL(request.DatabaseURL)
	if err != nil {
		return nil, err
	}

	passfilePath, err := createPassfile(settings)
	if err != nil {
		return nil, err
	}

	stream, err := startDump(ctx, startDumpArgs{
		settings:     settings,
		compression:  compression,
		passfilePath: passfilePath,
	})
	if err != nil {
		_ = os.Remove(passfilePath)
		return nil, err
	}

	return stream, nil
}

// Version returns the pg_dump version from pg_dump --version.
func (d *Dumper) Version(ctx context.Context) (string, error) {
	output, err := exec.CommandContext(ctx, "pg_dump", "--version").Output()
	if err != nil {
		return "", fmt.Errorf("read pg_dump version: %w", err)
	}

	return strings.TrimSpace(string(output)), nil
}

// startDumpArgs describes one pg_dump process launch.
type startDumpArgs struct {
	settings     connectionSettings
	compression  string
	passfilePath string
}

// startDump launches pg_dump and returns its stream.
func startDump(ctx context.Context, args startDumpArgs) (*dumpStream, error) {
	cmd := exec.CommandContext(ctx, "pg_dump",
		"--format=custom",
		"--no-password",
		"--compress="+args.compression,
	)
	cmd.Env = buildChildEnv(buildChildEnvArgs{
		parent:       os.Environ(),
		settings:     args.settings,
		passfilePath: args.passfilePath,
	})

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, fmt.Errorf("create pg_dump stdout pipe: %w", err)
	}

	stderr := newLimitedBuffer(stderrLimit)
	cmd.Stderr = stderr

	if err := cmd.Start(); err != nil {
		_ = stdout.Close()
		return nil, fmt.Errorf("start pg_dump: %w", err)
	}

	return &dumpStream{
		cmd:          cmd,
		reader:       stdout,
		stderr:       stderr,
		passfilePath: args.passfilePath,
	}, nil
}

// dumpStream exposes one running pg_dump process.
type dumpStream struct {
	cmd          *exec.Cmd
	reader       io.Reader
	stderr       *limitedBuffer
	passfilePath string

	waitOnce sync.Once
	waitErr  error

	closeOnce sync.Once
	closeErr  error
}

// Reader returns the pg_dump stdout stream.
func (s *dumpStream) Reader() io.Reader {
	return s.reader
}

// Wait waits for pg_dump, removes the pgpass file, and reports the process result.
func (s *dumpStream) Wait() error {
	s.waitOnce.Do(func() {
		s.waitErr = s.waitForProcess()
	})

	return s.waitErr
}

// waitForProcess waits for pg_dump and converts a non-zero exit into a contextual error.
func (s *dumpStream) waitForProcess() error {
	err := s.cmd.Wait()
	removeErr := s.removePassfile()
	if err == nil {
		if removeErr != nil {
			return fmt.Errorf("remove pgpass file: %w", removeErr)
		}
		return nil
	}

	waitErr := waitError(waitErrorArgs{
		err:    err,
		stderr: s.stderr.String(),
	})
	if removeErr != nil {
		return errors.Join(waitErr, fmt.Errorf("remove pgpass file: %w", removeErr))
	}

	return waitErr
}

// Close stops pg_dump if it is still running, waits for it, and removes the pgpass file.
func (s *dumpStream) Close() error {
	s.closeOnce.Do(func() {
		s.killProcess()
		s.closeErr = s.Wait()
	})

	return s.closeErr
}

// killProcess terminates pg_dump when it is still running.
func (s *dumpStream) killProcess() {
	if s.cmd.Process == nil {
		return
	}

	// The process may already be reaped by Wait; ErrProcessDone is expected.
	_ = s.cmd.Process.Kill()
}

// removePassfile deletes the pgpass file and reports failures.
func (s *dumpStream) removePassfile() error {
	if s.passfilePath == "" {
		return nil
	}

	err := os.Remove(s.passfilePath)
	if err == nil {
		s.passfilePath = ""
	}

	return err
}

// waitErrorArgs describes one pg_dump failure message.
type waitErrorArgs struct {
	err    error
	stderr string
}

// waitError returns a pg_dump failure error that includes captured stderr.
func waitError(args waitErrorArgs) error {
	stderr := strings.TrimSpace(args.stderr)
	if stderr == "" {
		return fmt.Errorf("pg_dump failed: %w", args.err)
	}

	return fmt.Errorf("pg_dump failed: %w: %s", args.err, stderr)
}

// limitedBuffer keeps at most max bytes and records whether output was truncated.
type limitedBuffer struct {
	mu        sync.Mutex
	buffer    bytes.Buffer
	max       int
	truncated bool
}

// newLimitedBuffer returns a bounded buffer with the given byte limit.
func newLimitedBuffer(maxBytes int) *limitedBuffer {
	return &limitedBuffer{max: maxBytes}
}

// Write appends bytes until the limit is reached.
func (b *limitedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	written := len(p)
	remaining := b.max - b.buffer.Len()
	if remaining <= 0 {
		b.truncated = true
		return written, nil
	}
	if len(p) > remaining {
		p = p[:remaining]
		b.truncated = true
	}
	_, _ = b.buffer.Write(p)

	return written, nil
}

// String returns the captured output and marks truncation.
func (b *limitedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	if b.truncated {
		return b.buffer.String() + "\n[stderr truncated]"
	}

	return b.buffer.String()
}
