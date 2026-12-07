// Package agecommon provides shared age-only helpers for encryption adapters.
package agecommon

import (
	"errors"
	"fmt"
	"strings"

	agecrypto "filippo.io/age"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// privateIdentityPrefix is shared by all age private identity strings.
const privateIdentityPrefix = "AGE-SECRET-KEY-"

// ParseRecipientsArgs holds the inputs for ParseRecipients.
type ParseRecipientsArgs struct {
	// Algorithm is the selected encryption algorithm.
	Algorithm domainConstants.EncryptionAlgorithm

	// Recipients are the public recipient strings.
	Recipients []string
}

// ParseRecipients validates and parses every recipient for the algorithm.
func ParseRecipients(args ParseRecipientsArgs) ([]agecrypto.Recipient, error) {
	if err := validateAlgorithm(args.Algorithm); err != nil {
		return nil, err
	}
	if len(args.Recipients) == 0 {
		return nil, errors.New("at least one recipient is required")
	}

	recipients := make([]agecrypto.Recipient, 0, len(args.Recipients))
	for index, value := range args.Recipients {
		if value == "" {
			return nil, fmt.Errorf("recipient %d is empty", index)
		}
		if strings.HasPrefix(value, privateIdentityPrefix) {
			return nil, fmt.Errorf("recipient %d is a private identity; provide public recipients only", index)
		}

		parsed, err := parseRecipient(parseRecipientArgs{
			algorithm: args.Algorithm,
			value:     value,
			index:     index,
		})
		if err != nil {
			return nil, err
		}
		recipients = append(recipients, parsed)
	}

	return recipients, nil
}

// validateAlgorithm reports whether algorithm is a supported age algorithm.
func validateAlgorithm(algorithm domainConstants.EncryptionAlgorithm) error {
	switch algorithm {
	case domainConstants.EncryptionX25519, domainConstants.EncryptionMLKEM768X25519:
		return nil
	default:
		return fmt.Errorf("unknown encryption algorithm %q", algorithm)
	}
}

// parseRecipientArgs holds the inputs for parseRecipient.
type parseRecipientArgs struct {
	algorithm domainConstants.EncryptionAlgorithm
	value     string
	index     int
}

// parseRecipient parses one recipient for the algorithm and rejects recipients
// that belong to another algorithm.
func parseRecipient(args parseRecipientArgs) (agecrypto.Recipient, error) {
	switch args.algorithm {
	case domainConstants.EncryptionX25519:
		recipient, err := agecrypto.ParseX25519Recipient(args.value)
		if err == nil {
			return recipient, nil
		}
		if parsesAsHybridRecipient(args.value) {
			return nil, fmt.Errorf(
				"recipient %d for algorithm %q is an ml-kem-768-x25519 key; mixing algorithms is not allowed",
				args.index,
				args.algorithm,
			)
		}
	case domainConstants.EncryptionMLKEM768X25519:
		recipient, err := agecrypto.ParseHybridRecipient(args.value)
		if err == nil {
			return recipient, nil
		}
		if parsesAsX25519Recipient(args.value) {
			return nil, fmt.Errorf(
				"recipient %d for algorithm %q is an x25519 key; mixing algorithms is not allowed",
				args.index,
				args.algorithm,
			)
		}
	}

	return nil, fmt.Errorf("recipient %d is not valid for algorithm %q", args.index, args.algorithm)
}

// parsesAsX25519Recipient reports whether value parses as an X25519 recipient.
func parsesAsX25519Recipient(value string) bool {
	_, err := agecrypto.ParseX25519Recipient(value)
	return err == nil
}

// parsesAsHybridRecipient reports whether value parses as a hybrid recipient.
func parsesAsHybridRecipient(value string) bool {
	_, err := agecrypto.ParseHybridRecipient(value)
	return err == nil
}
