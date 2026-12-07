package agecommon

import (
	"errors"
	"fmt"
	"os"

	agecrypto "filippo.io/age"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// LoadIdentitiesArgs holds the inputs for LoadIdentities.
type LoadIdentitiesArgs struct {
	// Algorithm is the encryption algorithm the identities must belong to.
	Algorithm domainConstants.EncryptionAlgorithm

	// Path is the private identity file path.
	Path string
}

// LoadIdentities reads, validates, and parses a private age identity file.
func LoadIdentities(args LoadIdentitiesArgs) ([]agecrypto.Identity, error) {
	if err := validateAlgorithm(args.Algorithm); err != nil {
		return nil, err
	}
	if args.Path == "" {
		return nil, errors.New("identity file path is required")
	}

	info, err := os.Stat(args.Path)
	if err != nil {
		return nil, fmt.Errorf("identity file is not readable: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("identity file must be a regular file")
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
		return nil, errors.New("identity file contains no identities")
	}
	for index, identity := range identities {
		if err := validateIdentityType(validateIdentityTypeArgs{
			algorithm: args.Algorithm,
			identity:  identity,
			index:     index,
		}); err != nil {
			return nil, err
		}
	}

	return identities, nil
}

// ValidateIdentity checks a private age identity file without returning its
// identities.
func ValidateIdentity(args LoadIdentitiesArgs) error {
	_, err := LoadIdentities(args)
	return err
}

// validateIdentityTypeArgs holds the inputs for validateIdentityType.
type validateIdentityTypeArgs struct {
	algorithm domainConstants.EncryptionAlgorithm
	identity  agecrypto.Identity
	index     int
}

// validateIdentityType rejects identities that belong to another algorithm.
func validateIdentityType(args validateIdentityTypeArgs) error {
	switch args.identity.(type) {
	case *agecrypto.X25519Identity:
		if args.algorithm != domainConstants.EncryptionX25519 {
			return fmt.Errorf(
				"identity %d for algorithm %q is an x25519 key; mixing algorithms is not allowed",
				args.index,
				args.algorithm,
			)
		}
	case *agecrypto.HybridIdentity:
		if args.algorithm != domainConstants.EncryptionMLKEM768X25519 {
			return fmt.Errorf(
				"identity %d for algorithm %q is an ml-kem-768-x25519 key; mixing algorithms is not allowed",
				args.index,
				args.algorithm,
			)
		}
	default:
		return fmt.Errorf("identity %d has an unsupported type", args.index)
	}

	return nil
}
