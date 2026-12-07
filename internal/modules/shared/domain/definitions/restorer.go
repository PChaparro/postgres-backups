package definitions

import "context"

// RestoreRequest describes one database restore.
type RestoreRequest struct {
	// DatabaseURL is the explicit restore target.
	DatabaseURL string

	// DumpPath is a validated plaintext custom-format dump.
	DumpPath string

	// Jobs is the number of parallel pg_restore workers.
	Jobs int
}

// RestoreGlobalsRequest describes one globals SQL restore.
type RestoreGlobalsRequest struct {
	// DatabaseURL is the explicit restore target.
	DatabaseURL string

	// SQLPath is a validated plaintext globals SQL script.
	SQLPath string
}

// ListTOCRequest describes one archive table-of-contents read.
type ListTOCRequest struct {
	// DumpPath is a validated plaintext custom-format dump.
	DumpPath string
}

// Restorer applies PostgreSQL dumps and globals to an explicit target.
type Restorer interface {
	// Restore applies a custom-format dump.
	Restore(ctx context.Context, request RestoreRequest) error

	// RestoreGlobals applies a globals SQL script.
	RestoreGlobals(ctx context.Context, request RestoreGlobalsRequest) error

	// ListTOC validates a custom-format dump by listing its table of contents.
	ListTOC(ctx context.Context, request ListTOCRequest) error
}
