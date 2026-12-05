// Package recipient validates age public recipients for the supported profiles.
package recipient

import (
	"errors"
	"fmt"
	"strings"

	agecrypto "filippo.io/age"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

const (
	// privateIdentityPrefix is shared by all age private identity strings.
	privateIdentityPrefix = "AGE-SECRET-KEY-"
)

// ParseArgs holds the inputs for Parse.
type ParseArgs struct {
	Profile    domainConstants.EncryptionProfile
	Recipients []string
}

// Validate verifies that every recipient is valid for the selected profile.
func Validate(args ParseArgs) error {
	_, err := Parse(args)
	return err
}

// Parse validates the profile and recipient strings and returns the parsed
// age recipients.
func Parse(args ParseArgs) ([]agecrypto.Recipient, error) {
	if err := validateProfile(args.Profile); err != nil {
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
			profile: args.Profile,
			value:   value,
			index:   index,
		})
		if err != nil {
			return nil, err
		}
		recipients = append(recipients, parsed)
	}

	return recipients, nil
}

// validateProfile reports whether profile is supported.
func validateProfile(profile domainConstants.EncryptionProfile) error {
	switch profile {
	case domainConstants.EncryptionAgePQ, domainConstants.EncryptionAgeX25519:
		return nil
	default:
		return fmt.Errorf("unknown encryption profile %q", profile)
	}
}

// parseRecipientArgs holds the inputs for parseRecipient.
type parseRecipientArgs struct {
	profile domainConstants.EncryptionProfile
	value   string
	index   int
}

// parseRecipient parses one recipient for the selected profile and rejects
// recipients that belong to the other profile.
func parseRecipient(args parseRecipientArgs) (agecrypto.Recipient, error) {
	switch args.profile {
	case domainConstants.EncryptionAgePQ:
		recipient, err := agecrypto.ParseHybridRecipient(args.value)
		if err == nil {
			return recipient, nil
		}
		if isX25519Recipient(args.value) {
			return nil, fmt.Errorf("recipient %d for profile %q is an age-x25519 key; mixing profiles is not allowed", args.index, args.profile)
		}
	case domainConstants.EncryptionAgeX25519:
		recipient, err := agecrypto.ParseX25519Recipient(args.value)
		if err == nil {
			return recipient, nil
		}
		if isHybridRecipient(args.value) {
			return nil, fmt.Errorf("recipient %d for profile %q is an age-pq key; mixing profiles is not allowed", args.index, args.profile)
		}
	}

	return nil, fmt.Errorf("recipient %d is not valid for profile %q", args.index, args.profile)
}

// isX25519Recipient reports whether value parses as an X25519 recipient.
func isX25519Recipient(value string) bool {
	_, err := agecrypto.ParseX25519Recipient(value)
	return err == nil
}

// isHybridRecipient reports whether value parses as a hybrid recipient.
func isHybridRecipient(value string) bool {
	_, err := agecrypto.ParseHybridRecipient(value)
	return err == nil
}
