package agemlkem768x25519_test

import (
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"

	agecrypto "filippo.io/age"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/agemlkem768x25519"
)

// TestEncryptRejectsWrongAlgorithm verifies the encryptor is algorithm-specific.
func TestEncryptRejectsWrongAlgorithm(t *testing.T) {
	recipient, _ := newHybridIdentity(t)

	_, err := agemlkem768x25519.NewEncryptor().Encrypt(context.Background(), sharedDefinitions.EncryptRequest{
		Algorithm:   sharedConstants.EncryptionX25519,
		Recipients:  []string{recipient},
		Destination: &bytes.Buffer{},
	})
	if err == nil {
		t.Fatal("Encrypt() error = nil, want an error")
	}
}

// TestFingerprintsRejectsWrongAlgorithm verifies fingerprinting is
// algorithm-specific.
func TestFingerprintsRejectsWrongAlgorithm(t *testing.T) {
	recipient, _ := newHybridIdentity(t)

	_, err := agemlkem768x25519.NewEncryptor().Fingerprints(sharedDefinitions.FingerprintRequest{
		Algorithm:  sharedConstants.EncryptionX25519,
		Recipients: []string{recipient},
	})
	if err == nil {
		t.Fatal("Fingerprints() error = nil, want an error")
	}
}

// TestEncryptRejectsInvalidRequests verifies encrypt request guardrails.
func TestEncryptRejectsInvalidRequests(t *testing.T) {
	hybridRecipient, _ := newHybridIdentity(t)

	_, err := agemlkem768x25519.NewEncryptor().Encrypt(context.Background(), sharedDefinitions.EncryptRequest{
		Algorithm:   sharedConstants.EncryptionMLKEM768X25519,
		Recipients:  []string{hybridRecipient},
		Destination: nil,
	})
	if err == nil {
		t.Fatal("Encrypt() error = nil, want an error")
	}
}

// TestDecryptRejectsWrongAlgorithm verifies the decryptor is algorithm-specific.
func TestDecryptRejectsWrongAlgorithm(t *testing.T) {
	_, identity := newHybridIdentity(t)
	path := writeIdentity(t, identity+"\n", 0o600)

	err := agemlkem768x25519.NewDecryptor().Decrypt(context.Background(), sharedDefinitions.DecryptRequest{
		Algorithm:    sharedConstants.EncryptionX25519,
		IdentityFile: path,
		Source:       &bytes.Buffer{},
		Destination:  &bytes.Buffer{},
	})
	if err == nil {
		t.Fatal("Decrypt() error = nil, want an error")
	}
}

// TestDecryptRejectsNilStreams verifies source and destination are required.
func TestDecryptRejectsNilStreams(t *testing.T) {
	_, identity := newHybridIdentity(t)
	path := writeIdentity(t, identity+"\n", 0o600)

	decryptor := agemlkem768x25519.NewDecryptor()
	tests := []struct {
		name        string
		source      io.Reader
		destination io.Writer
	}{
		{name: "nil source", source: nil, destination: &bytes.Buffer{}},
		{name: "nil destination", source: &bytes.Buffer{}, destination: nil},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := decryptor.Decrypt(context.Background(), sharedDefinitions.DecryptRequest{
				Algorithm:    sharedConstants.EncryptionMLKEM768X25519,
				IdentityFile: path,
				Source:       test.source,
				Destination:  test.destination,
			})
			if err == nil {
				t.Fatal("Decrypt() error = nil, want an error")
			}
		})
	}
}

// writeIdentity stores identity text with the requested permissions.
func writeIdentity(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "identity.txt")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("writing identity file: %v", err)
	}

	return path
}

// newHybridIdentity returns a generated hybrid recipient and its private identity.
func newHybridIdentity(t *testing.T) (string, string) {
	t.Helper()

	identity, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("GenerateHybridIdentity() error = %v", err)
	}

	return identity.Recipient().String(), identity.String()
}
