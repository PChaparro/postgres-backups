package definitions

import (
	"context"
	"io"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// EncryptRequest describes a streaming encryption operation.
type EncryptRequest struct {
	// Profile is the selected encryption profile.
	Profile domainConstants.EncryptionProfile

	// Recipients are the public age recipients.
	Recipients []string

	// Destination receives the encrypted stream.
	Destination io.Writer
}

// FingerprintRequest describes a recipient fingerprint request.
type FingerprintRequest struct {
	// Profile is the selected encryption profile.
	Profile domainConstants.EncryptionProfile

	// Recipients are the public age recipients.
	Recipients []string
}

// Encryptor encrypts streams with age.
type Encryptor interface {
	// Encrypt returns a writer that encrypts into the request destination.
	Encrypt(ctx context.Context, request EncryptRequest) (io.WriteCloser, error)

	// Fingerprints returns stable short fingerprints for the recipients.
	Fingerprints(request FingerprintRequest) ([]string, error)
}
