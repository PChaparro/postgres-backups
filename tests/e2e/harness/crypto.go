//go:build e2e

package harness

import (
	"fmt"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/agemlkem768x25519"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/agex25519"
)

// EncryptorFor returns the production encryptor for one algorithm.
func EncryptorFor(algorithm constants.EncryptionAlgorithm) (definitions.Encryptor, error) {
	switch algorithm {
	case constants.EncryptionX25519:
		return agex25519.NewEncryptor(), nil
	case constants.EncryptionMLKEM768X25519:
		return agemlkem768x25519.NewEncryptor(), nil
	default:
		return nil, fmt.Errorf("unsupported encryption algorithm %q", algorithm)
	}
}

// DecryptorFor returns the production decryptor for one algorithm.
func DecryptorFor(algorithm constants.EncryptionAlgorithm) (definitions.Decryptor, error) {
	switch algorithm {
	case constants.EncryptionX25519:
		return agex25519.NewDecryptor(), nil
	case constants.EncryptionMLKEM768X25519:
		return agemlkem768x25519.NewDecryptor(), nil
	default:
		return nil, fmt.Errorf("unsupported encryption algorithm %q", algorithm)
	}
}
