//go:build e2e

package harness

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"filippo.io/age"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// Identity is one generated encryption identity for the selected algorithm.
type Identity struct {
	Algorithm constants.EncryptionAlgorithm
	Recipient string
	File      string
}

// NewIdentityArgs holds the inputs for NewIdentity.
type NewIdentityArgs struct {
	Algorithm constants.EncryptionAlgorithm
	Directory string
	Name      string
}

// NewIdentity generates an identity file with mode 0600.
func (e *Environment) NewIdentity(ctx context.Context, args NewIdentityArgs) (*Identity, error) {
	var privateKey string
	var recipient string
	switch args.Algorithm {
	case constants.EncryptionX25519:
		identity, err := age.GenerateX25519Identity()
		if err != nil {
			return nil, err
		}
		privateKey = identity.String()
		recipient = identity.Recipient().String()
	case constants.EncryptionMLKEM768X25519:
		identity, err := age.GenerateHybridIdentity()
		if err != nil {
			return nil, err
		}
		privateKey = identity.String()
		recipient = identity.Recipient().String()
	default:
		return nil, fmt.Errorf("unsupported identity algorithm %q", args.Algorithm)
	}

	name := args.Name
	if name == "" {
		name = "identity-" + randomHex()
	}
	file := filepath.Join(args.Directory, name+".key")
	if err := os.WriteFile(file, []byte(privateKey+"\n"), 0o600); err != nil {
		return nil, err
	}

	return &Identity{
		Algorithm: args.Algorithm,
		Recipient: recipient,
		File:      file,
	}, nil
}

// Env returns the CLI environment for this identity.
func (i *Identity) Env() (map[string]string, error) {
	recipientKey, identityKey, err := identityEnvKeys(i.Algorithm)
	if err != nil {
		return nil, err
	}
	return map[string]string{
		"ENCRYPTION": string(i.Algorithm),
		recipientKey: i.Recipient,
		identityKey:  i.File,
	}, nil
}

func identityEnvKeys(algorithm constants.EncryptionAlgorithm) (string, string, error) {
	switch algorithm {
	case constants.EncryptionX25519:
		return "X25519_RECIPIENTS", "X25519_IDENTITY_FILE", nil
	case constants.EncryptionMLKEM768X25519:
		return "ML_KEM_768_X25519_RECIPIENTS", "ML_KEM_768_X25519_IDENTITY_FILE", nil
	default:
		return "", "", fmt.Errorf("unsupported identity algorithm %q", algorithm)
	}
}
