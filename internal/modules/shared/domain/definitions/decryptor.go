package definitions

import (
	"context"
	"io"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// IdentityRequest identifies one private identity file.
type IdentityRequest struct {
	// Algorithm is the encryption algorithm the identity must belong to.
	Algorithm domainConstants.EncryptionAlgorithm

	// IdentityFile is the private identity file path.
	IdentityFile string
}

// DecryptRequest describes one decryption operation.
type DecryptRequest struct {
	// Algorithm is the encryption algorithm used by the ciphertext.
	Algorithm domainConstants.EncryptionAlgorithm

	// IdentityFile is the private identity file path.
	IdentityFile string

	// Source is the encrypted stream.
	Source io.Reader

	// Destination receives authenticated plaintext.
	Destination io.Writer
}

// Decryptor decrypts encrypted streams with a private identity file.
type Decryptor interface {
	// Decrypt authenticates and decrypts one stream.
	Decrypt(ctx context.Context, request DecryptRequest) error

	// ValidateIdentity checks the identity file path, permissions, and algorithm.
	ValidateIdentity(request IdentityRequest) error
}
