// Package definitions contains contracts shared across modules.
package definitions

import (
	"context"
	"io"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// DumpRequest describes one PostgreSQL dump.
type DumpRequest struct {
	// DatabaseURL is the PostgreSQL connection URL.
	DatabaseURL string

	// Compression is the pg_dump compression mode.
	Compression domainConstants.Compression
}

// DumpStream exposes a running dump process.
type DumpStream interface {
	// Reader returns the dump stdout stream.
	Reader() io.Reader

	// Wait waits for the dump process and returns its error.
	Wait() error

	// Close stops the dump process and releases temporary resources.
	Close() error
}

// DumpGlobalsRequest describes one PostgreSQL globals dump.
type DumpGlobalsRequest struct {
	// DatabaseURL is the PostgreSQL connection URL.
	DatabaseURL string
}

// Dumper creates PostgreSQL custom-format dumps.
type Dumper interface {
	// Dump starts a dump and returns its stream.
	Dump(ctx context.Context, request DumpRequest) (DumpStream, error)

	// DumpGlobals starts a roles and tablespaces dump and returns its stream.
	DumpGlobals(ctx context.Context, request DumpGlobalsRequest) (DumpStream, error)

	// Version returns the pg_dump version string.
	Version(ctx context.Context) (string, error)
}
