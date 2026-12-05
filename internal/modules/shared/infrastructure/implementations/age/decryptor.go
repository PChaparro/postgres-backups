package age

import (
	"context"
	"errors"
	"fmt"
	"io"

	agecrypto "filippo.io/age"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/ageidentity"
)

const decryptBufferSize = 32 * 1024

// Decryptor decrypts age streams with a private identity file.
type Decryptor struct{}

var _ definitions.Decryptor = (*Decryptor)(nil)

// NewDecryptor returns a streaming age decryptor.
func NewDecryptor() *Decryptor {
	return &Decryptor{}
}

// ValidateIdentity checks the configured private identity file.
func (d *Decryptor) ValidateIdentity(request definitions.IdentityRequest) error {
	return ageidentity.Validate(ageidentity.LoadArgs{
		Profile: request.Profile,
		Path:    request.IdentityFile,
	})
}

// Decrypt authenticates and decrypts one stream into the request destination.
func (d *Decryptor) Decrypt(ctx context.Context, request definitions.DecryptRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if request.Source == nil {
		return errors.New("age: encrypted source is required")
	}
	if request.Destination == nil {
		return errors.New("age: destination writer is required")
	}

	identities, err := ageidentity.Load(ageidentity.LoadArgs{
		Profile: request.Profile,
		Path:    request.IdentityFile,
	})
	if err != nil {
		return err
	}

	plaintext, err := agecrypto.Decrypt(request.Source, identities...)
	if err != nil {
		return fmt.Errorf("age: opening encrypted stream: %w", err)
	}

	if err := copyWithContext(ctx, copyWithContextArgs{
		Destination: request.Destination,
		Source:      plaintext,
	}); err != nil {
		return fmt.Errorf("age: decrypting stream: %w", err)
	}

	return nil
}

// copyWithContextArgs holds the inputs for copyWithContext.
type copyWithContextArgs struct {
	Destination io.Writer
	Source      io.Reader
}

// copyWithContext copies chunks while honoring context cancellation.
func copyWithContext(ctx context.Context, args copyWithContextArgs) error {
	buffer := make([]byte, decryptBufferSize)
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
