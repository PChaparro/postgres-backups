// Package securefile creates and publishes private temporary files.
package securefile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// CreateTempArgs holds the inputs for CreateTemp.
type CreateTempArgs struct {
	// Dir is the directory for the new file. Empty uses the system default.
	Dir string

	// Pattern is the file name pattern.
	Pattern string
}

// CreateTemp creates a mode 0600 temporary file.
func CreateTemp(args CreateTempArgs) (file *os.File, err error) {
	file, err = os.CreateTemp(args.Dir, args.Pattern)
	if err != nil {
		return nil, fmt.Errorf("create temporary file: %w", err)
	}
	if chmodErr := file.Chmod(0o600); chmodErr != nil {
		err = fmt.Errorf("set temporary file permissions: %w", chmodErr)
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close temporary file: %w", closeErr))
		}
		if removeErr := os.Remove(file.Name()); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("remove temporary file: %w", removeErr))
		}
		return nil, err
	}

	return file, nil
}

// WriteAtomicArgs holds the inputs for WriteAtomic.
type WriteAtomicArgs struct {
	// Destination is the final file path.
	Destination string

	// Force replaces an existing destination atomically.
	Force bool

	// Write fills the temporary file.
	Write func(io.Writer) error
}

// WriteAtomic writes a mode 0600 temporary file and publishes it only after
// Write succeeds. Without Force, publication uses a hard link so an existing
// destination is never replaced, even if another process creates it
// concurrently.
func WriteAtomic(args WriteAtomicArgs) (err error) {
	if args.Destination == "" {
		return errors.New("destination path is required")
	}
	if args.Write == nil {
		return errors.New("write function is required")
	}
	if !args.Force {
		if _, statErr := os.Stat(args.Destination); statErr == nil {
			return fmt.Errorf("destination %q already exists", args.Destination)
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("check destination %q: %w", args.Destination, statErr)
		}
	}

	directory := filepath.Dir(args.Destination)
	file, err := CreateTemp(CreateTempArgs{
		Dir:     directory,
		Pattern: "." + filepath.Base(args.Destination) + ".tmp-*",
	})
	if err != nil {
		return err
	}
	temporaryPath := file.Name()
	closed := false
	published := false
	defer func() {
		if !closed {
			if closeErr := file.Close(); closeErr != nil {
				err = errors.Join(err, fmt.Errorf("close temporary file: %w", closeErr))
			}
		}
		if !published {
			if removeErr := os.Remove(temporaryPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("remove temporary file: %w", removeErr))
			}
		}
	}()

	if err := args.Write(file); err != nil {
		return err
	}
	if err := file.Sync(); err != nil {
		return fmt.Errorf("sync temporary file: %w", err)
	}
	if err := file.Close(); err != nil {
		return fmt.Errorf("close temporary file: %w", err)
	}
	closed = true

	if args.Force {
		if err := os.Rename(temporaryPath, args.Destination); err != nil {
			return fmt.Errorf("publish %q: %w", args.Destination, err)
		}
		published = true
		return nil
	}

	if err := os.Link(temporaryPath, args.Destination); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("destination %q already exists", args.Destination)
		}
		return fmt.Errorf("publish %q: %w", args.Destination, err)
	}
	published = true
	if removeErr := os.Remove(temporaryPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
		return fmt.Errorf("remove temporary file after publishing: %w", removeErr)
	}

	return nil
}
