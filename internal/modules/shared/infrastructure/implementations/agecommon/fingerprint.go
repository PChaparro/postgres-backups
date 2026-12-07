package agecommon

import (
	"crypto/sha256"
	"encoding/hex"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// fingerprintLength is the number of hexadecimal characters kept per digest.
const fingerprintLength = 16

// FingerprintsArgs holds the inputs for Fingerprints.
type FingerprintsArgs struct {
	// Algorithm is the selected encryption algorithm.
	Algorithm domainConstants.EncryptionAlgorithm

	// Recipients are the public recipient strings.
	Recipients []string
}

// Fingerprints validates the algorithm and recipients and returns one stable
// short fingerprint per recipient, preserving recipient order.
func Fingerprints(args FingerprintsArgs) ([]string, error) {
	if err := validateAlgorithm(args.Algorithm); err != nil {
		return nil, err
	}
	if _, err := ParseRecipients(ParseRecipientsArgs{
		Algorithm:  args.Algorithm,
		Recipients: args.Recipients,
	}); err != nil {
		return nil, err
	}

	fingerprints := make([]string, len(args.Recipients))
	for index, value := range args.Recipients {
		fingerprints[index] = fingerprint(value)
	}

	return fingerprints, nil
}

// fingerprint returns the first 16 lowercase hexadecimal characters of the
// SHA-256 digest of value.
func fingerprint(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])[:fingerprintLength]
}
