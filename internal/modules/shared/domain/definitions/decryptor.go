package definitions

import (
	"context"
	"io"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// IdentityRequest identifies one private age identity file.
type IdentityRequest struct {
	// Profile is the encryption profile the identity must belong to.
	Profile domainConstants.EncryptionProfile

	// IdentityFile is the private identity file path.
	IdentityFile string
}

// DecryptRequest describes one age decryption operation.
type DecryptRequest struct {
	// Profile is the encryption profile used by the ciphertext.
	Profile domainConstants.EncryptionProfile

	// IdentityFile is the private identity file path.
	IdentityFile string

	// Source is the encrypted stream.
	Source io.Reader

	// Destination receives authenticated plaintext.
	Destination io.Writer
}

// Decryptor decrypts age-encrypted streams with a private identity file.
type Decryptor interface {
	// Decrypt authenticates and decrypts one stream.
	Decrypt(ctx context.Context, request DecryptRequest) error

	// ValidateIdentity checks the identity file path, permissions, and profile.
	ValidateIdentity(request IdentityRequest) error
}
