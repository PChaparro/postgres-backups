// Package age implements streaming age encryption for backup objects.
package age

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"

	agecrypto "filippo.io/age"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/recipient"
)

const (
	// fingerprintLength is the number of hexadecimal characters kept per digest.
	fingerprintLength = 16
)

// Encryptor encrypts streams with age.
type Encryptor struct{}

var _ definitions.Encryptor = (*Encryptor)(nil)

// NewEncryptor returns a streaming age encryptor.
func NewEncryptor() *Encryptor {
	return &Encryptor{}
}

// Encrypt validates the request and returns a writer that encrypts into the
// request destination.
func (e *Encryptor) Encrypt(ctx context.Context, request definitions.EncryptRequest) (io.WriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	recipients, err := recipient.Parse(recipient.ParseArgs{
		Profile:    request.Profile,
		Recipients: request.Recipients,
	})
	if err != nil {
		return nil, err
	}
	if request.Destination == nil {
		return nil, errors.New("age: destination writer is required")
	}

	return agecrypto.Encrypt(request.Destination, recipients...)
}

// Fingerprints validates the profile and recipients and returns one stable
// short fingerprint per recipient, preserving recipient order.
func (e *Encryptor) Fingerprints(request definitions.FingerprintRequest) ([]string, error) {
	if err := recipient.Validate(recipient.ParseArgs{
		Profile:    request.Profile,
		Recipients: request.Recipients,
	}); err != nil {
		return nil, err
	}

	fingerprints := make([]string, len(request.Recipients))
	for index, value := range request.Recipients {
		fingerprints[index] = fingerprint(value)
	}

	return fingerprints, nil
}

// fingerprint returns the first 16 lowercase hexadecimal characters of the
// SHA-256 digest of recipient.
func fingerprint(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])[:fingerprintLength]
}
