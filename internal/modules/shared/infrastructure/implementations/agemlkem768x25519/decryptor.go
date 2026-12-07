package agemlkem768x25519

import (
	"context"
	"errors"
	"fmt"

	agecrypto "filippo.io/age"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/agecommon"
)

// Decryptor decrypts age streams with a hybrid private identity file.
type Decryptor struct{}

var _ definitions.Decryptor = (*Decryptor)(nil)

// NewDecryptor returns a streaming hybrid age decryptor.
func NewDecryptor() *Decryptor {
	return &Decryptor{}
}

// ValidateIdentity checks the configured hybrid private identity file.
func (d *Decryptor) ValidateIdentity(request definitions.IdentityRequest) error {
	if err := requireAlgorithm(request.Algorithm); err != nil {
		return err
	}

	return agecommon.ValidateIdentity(agecommon.LoadIdentitiesArgs{
		Algorithm: request.Algorithm,
		Path:      request.IdentityFile,
	})
}

// Decrypt authenticates and decrypts one stream into the request destination.
func (d *Decryptor) Decrypt(ctx context.Context, request definitions.DecryptRequest) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := requireAlgorithm(request.Algorithm); err != nil {
		return err
	}
	if request.Source == nil {
		return errors.New("agemlkem768x25519: encrypted source is required")
	}
	if request.Destination == nil {
		return errors.New("agemlkem768x25519: destination writer is required")
	}

	identities, err := agecommon.LoadIdentities(agecommon.LoadIdentitiesArgs{
		Algorithm: request.Algorithm,
		Path:      request.IdentityFile,
	})
	if err != nil {
		return err
	}

	plaintext, err := agecrypto.Decrypt(request.Source, identities...)
	if err != nil {
		return fmt.Errorf("agemlkem768x25519: opening encrypted stream: %w", err)
	}

	if err := agecommon.CopyWithContext(ctx, agecommon.CopyWithContextArgs{
		Destination: request.Destination,
		Source:      plaintext,
	}); err != nil {
		return fmt.Errorf("agemlkem768x25519: decrypting stream: %w", err)
	}

	return nil
}
