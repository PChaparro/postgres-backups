package agecommon

import (
	"context"
	"io"
)

// copyBufferSize is the chunk size used while copying plaintext.
const copyBufferSize = 32 * 1024

// CopyWithContextArgs holds the inputs for CopyWithContext.
type CopyWithContextArgs struct {
	// Destination receives the copied bytes.
	Destination io.Writer

	// Source provides the bytes to copy.
	Source io.Reader
}

// CopyWithContext copies chunks while honoring context cancellation.
func CopyWithContext(ctx context.Context, args CopyWithContextArgs) error {
	buffer := make([]byte, copyBufferSize)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		read, readErr := args.Source.Read(buffer)
		if read > 0 {
			if _, writeErr := args.Destination.Write(buffer[:read]); writeErr != nil {
				return writeErr
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
