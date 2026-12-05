// Package ageidentity loads and validates private age identity files.
package ageidentity

import (
	"fmt"
	"os"

	agecrypto "filippo.io/age"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// LoadArgs holds the inputs for Load.
type LoadArgs struct {
	// Profile is the encryption profile the identities must belong to.
	Profile domainConstants.EncryptionProfile

	// Path is the private identity file path.
	Path string
}

// Load reads, validates, and parses a private age identity file.
func Load(args LoadArgs) ([]agecrypto.Identity, error) {
	if args.Path == "" {
		return nil, fmt.Errorf("identity file path is required")
	}
	if args.Profile != domainConstants.EncryptionAgePQ && args.Profile != domainConstants.EncryptionAgeX25519 {
		return nil, fmt.Errorf("unknown encryption profile %q", args.Profile)
	}

	info, err := os.Stat(args.Path)
	if err != nil {
		return nil, fmt.Errorf("identity file is not readable: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("identity file must be a regular file")
	}
	if info.Mode().Perm() != 0o600 {
		return nil, fmt.Errorf("identity file permissions must be 0600, got %04o", info.Mode().Perm())
	}

	file, err := os.Open(args.Path)
	if err != nil {
		return nil, fmt.Errorf("open identity file: %w", err)
	}
	defer func() { _ = file.Close() }()

	identities, err := agecrypto.ParseIdentities(file)
	if err != nil {
		return nil, fmt.Errorf("parse identity file: %w", err)
	}
	if len(identities) == 0 {
		return nil, fmt.Errorf("identity file contains no identities")
	}
	for index, identity := range identities {
		if err := validateIdentityProfile(validateIdentityProfileArgs{
			profile:  args.Profile,
			identity: identity,
			index:    index,
		}); err != nil {
			return nil, err
		}
	}

	return identities, nil
}

// Validate checks a private age identity file without returning its identities.
func Validate(args LoadArgs) error {
	_, err := Load(args)
	return err
}

// validateIdentityProfileArgs holds the inputs for validateIdentityProfile.
type validateIdentityProfileArgs struct {
	profile  domainConstants.EncryptionProfile
	identity agecrypto.Identity
	index    int
}

// validateIdentityProfile rejects identities that belong to another profile.
func validateIdentityProfile(args validateIdentityProfileArgs) error {
	switch args.identity.(type) {
	case *agecrypto.HybridIdentity:
		if args.profile != domainConstants.EncryptionAgePQ {
			return fmt.Errorf(
				"identity %d for profile %q is an age-pq key; mixing profiles is not allowed",
				args.index,
				args.profile,
			)
		}
	case *agecrypto.X25519Identity:
		if args.profile != domainConstants.EncryptionAgeX25519 {
			return fmt.Errorf(
				"identity %d for profile %q is an age-x25519 key; mixing profiles is not allowed",
				args.index,
				args.profile,
			)
		}
	default:
		return fmt.Errorf("identity %d has an unsupported type", args.index)
	}

	return nil
}
