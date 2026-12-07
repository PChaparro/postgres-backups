// Package agemlkem768x25519 implements age encryption with ML-KEM-768 + X25519
// hybrid recipients.
package agemlkem768x25519

import (
	"context"
	"errors"
	"fmt"
	"io"

	agecrypto "filippo.io/age"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/agecommon"
)

// algorithm is the encryption algorithm this package implements.
const algorithm = domainConstants.EncryptionMLKEM768X25519

// Encryptor encrypts streams with ML-KEM-768 + X25519 hybrid recipients.
type Encryptor struct{}

var _ definitions.Encryptor = (*Encryptor)(nil)

// NewEncryptor returns a streaming hybrid age encryptor.
func NewEncryptor() *Encryptor {
	return &Encryptor{}
}

// Encrypt validates the request and returns a writer that encrypts into the
// request destination.
func (e *Encryptor) Encrypt(ctx context.Context, request definitions.EncryptRequest) (io.WriteCloser, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if err := requireAlgorithm(request.Algorithm); err != nil {
		return nil, err
	}

	recipients, err := agecommon.ParseRecipients(agecommon.ParseRecipientsArgs{
		Algorithm:  request.Algorithm,
		Recipients: request.Recipients,
	})
	if err != nil {
		return nil, err
	}
	if request.Destination == nil {
		return nil, errors.New("agemlkem768x25519: destination writer is required")
	}

	return agecrypto.Encrypt(request.Destination, recipients...)
}

// Fingerprints validates the request and returns one stable short fingerprint
// per recipient, preserving recipient order.
func (e *Encryptor) Fingerprints(request definitions.FingerprintRequest) ([]string, error) {
	if err := requireAlgorithm(request.Algorithm); err != nil {
		return nil, err
	}

	return agecommon.Fingerprints(agecommon.FingerprintsArgs{
		Algorithm:  request.Algorithm,
		Recipients: request.Recipients,
	})
}

// requireAlgorithm rejects requests for another encryption algorithm.
func requireAlgorithm(value domainConstants.EncryptionAlgorithm) error {
	if value != algorithm {
		return fmt.Errorf("agemlkem768x25519: unsupported encryption algorithm %q", value)
	}
	return nil
}
