// Package sensitivefile reads secret and trust files after validating their
// metadata on the same descriptor.
package sensitivefile

import (
	"errors"
	"fmt"
	"io"
	"os"
	"runtime"
)

// DefaultMaxSize bounds sensitive files to avoid loading unexpectedly large
// content.
const DefaultMaxSize = 1 << 20

// ReadArgs holds the inputs for Read.
type ReadArgs struct {
	// Path is the file to read.
	Path string

	// Setting is the configuration field name used in warnings.
	Setting string

	// MaxSize is the maximum accepted file size. Zero uses DefaultMaxSize.
	MaxSize int64

	// WarnIfReadable reports group/other readability as a warning.
	WarnIfReadable bool
}

// Result holds the file content and any non-fatal warnings.
type Result struct {
	Data     []byte
	Warnings []string
}

// Read opens a sensitive file once, validates the same descriptor, and returns
// its content without exposing the path.
func Read(args ReadArgs) (result Result, err error) {
	file, err := os.Open(args.Path)
	if err != nil {
		return Result{}, fmt.Errorf("must reference an accessible file")
	}
	defer func() {
		if closeErr := file.Close(); closeErr != nil {
			err = errors.Join(err, errors.New("close sensitive file"))
		}
	}()

	info, err := file.Stat()
	if err != nil {
		return Result{}, fmt.Errorf("must reference an accessible file")
	}
	if !info.Mode().IsRegular() {
		return Result{}, fmt.Errorf("must reference a regular file")
	}

	maxSize := args.MaxSize
	if maxSize <= 0 {
		maxSize = DefaultMaxSize
	}
	if info.Size() > maxSize {
		return Result{}, fmt.Errorf("must not exceed %d bytes", maxSize)
	}

	var warnings []string
	if runtime.GOOS != "windows" {
		permissions := info.Mode().Perm()
		if permissions&0o400 == 0 {
			return Result{}, fmt.Errorf("must be readable by the owner")
		}
		if permissions&0o022 != 0 {
			return Result{}, fmt.Errorf("must not be writable by group or others")
		}
		if args.WarnIfReadable && permissions&0o044 != 0 {
			warnings = append(warnings,
				fmt.Sprintf("%s is readable by group or others; use mode 0600 or a secret mount with restrictive permissions", args.Setting),
			)
		}
	}

	data, err := io.ReadAll(io.LimitReader(file, maxSize+1))
	if err != nil {
		return Result{}, fmt.Errorf("must reference a readable file")
	}
	if int64(len(data)) > maxSize {
		return Result{}, fmt.Errorf("must not exceed %d bytes", maxSize)
	}

	return Result{Data: data, Warnings: warnings}, nil
}
