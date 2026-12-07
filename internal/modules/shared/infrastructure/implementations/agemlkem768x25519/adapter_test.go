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
	hybridRecipient, hybridIdentity := newHybridIdentity(t)
	x25519Recipient, _ := newX25519Identity(t)

	tests := []struct {
		name        string
		recipients  []string
		destination io.Writer
	}{
		{
			name:        "nil destination",
			recipients:  []string{hybridRecipient},
			destination: nil,
		},
		{
			name:        "empty recipients",
			recipients:  nil,
			destination: &bytes.Buffer{},
		},
		{
			name:        "private identity as recipient",
			recipients:  []string{hybridIdentity},
			destination: &bytes.Buffer{},
		},
		{
			name:        "x25519 recipient",
			recipients:  []string{x25519Recipient},
			destination: &bytes.Buffer{},
		},
		{
			name:        "invalid recipient",
			recipients:  []string{"not-a-recipient"},
			destination: &bytes.Buffer{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := agemlkem768x25519.NewEncryptor().Encrypt(context.Background(), sharedDefinitions.EncryptRequest{
				Algorithm:   sharedConstants.EncryptionMLKEM768X25519,
				Recipients:  test.recipients,
				Destination: test.destination,
			})
			if err == nil {
				t.Fatal("Encrypt() error = nil, want an error")
			}
		})
	}
}

// TestEncryptDecryptRoundTrip verifies streaming encrypt/decrypt round-trips.
func TestEncryptDecryptRoundTrip(t *testing.T) {
	recipient, identity := newHybridIdentity(t)
	path := writeIdentity(t, identity+"\n", 0o600)
	payload := []byte("postgres backup payload")

	var ciphertext bytes.Buffer
	writer, err := agemlkem768x25519.NewEncryptor().Encrypt(context.Background(), sharedDefinitions.EncryptRequest{
		Algorithm:   sharedConstants.EncryptionMLKEM768X25519,
		Recipients:  []string{recipient},
		Destination: &ciphertext,
	})
	if err != nil {
		t.Fatalf("Encrypt() error = %v, want nil", err)
	}
	if _, err := writer.Write(payload); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if err := writer.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	var plaintext bytes.Buffer
	if err := agemlkem768x25519.NewDecryptor().Decrypt(context.Background(), sharedDefinitions.DecryptRequest{
		Algorithm:    sharedConstants.EncryptionMLKEM768X25519,
		IdentityFile: path,
		Source:       &ciphertext,
		Destination:  &plaintext,
	}); err != nil {
		t.Fatalf("Decrypt() error = %v", err)
	}
	if !bytes.Equal(plaintext.Bytes(), payload) {
		t.Fatalf("plaintext = %q, want %q", plaintext.String(), payload)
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

// TestValidateIdentity verifies identity file guardrails for the algorithm.
func TestValidateIdentity(t *testing.T) {
	_, identity := newHybridIdentity(t)
	x25519, err := agecrypto.GenerateX25519Identity()
	if err != nil {
		t.Fatalf("generating x25519 identity: %v", err)
	}

	tests := []struct {
		name      string
		algorithm sharedConstants.EncryptionAlgorithm
		path      func(t *testing.T) string
		wantErr   bool
	}{
		{
			name:      "valid",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, identity+"\n", 0o600)
			},
		},
		{
			name:      "wrong algorithm",
			algorithm: sharedConstants.EncryptionX25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, identity+"\n", 0o600)
			},
			wantErr: true,
		},
		{
			name:      "non-private permissions",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, identity+"\n", 0o644)
			},
			wantErr: true,
		},
		{
			name:      "wrong identity type",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, x25519.String()+"\n", 0o600)
			},
			wantErr: true,
		},
		{
			name:      "missing file",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "missing")
			},
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := agemlkem768x25519.NewDecryptor().ValidateIdentity(sharedDefinitions.IdentityRequest{
				Algorithm:    test.algorithm,
				IdentityFile: test.path(t),
			})
			if test.wantErr {
				if err == nil {
					t.Fatal("ValidateIdentity() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ValidateIdentity() error = %v", err)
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

// newX25519Identity returns a generated X25519 recipient and its private identity.
func newX25519Identity(t *testing.T) (string, string) {
	t.Helper()

	identity, err := agecrypto.GenerateX25519Identity()
	if err != nil {
		t.Fatalf("GenerateX25519Identity() error = %v", err)
	}

	return identity.Recipient().String(), identity.String()
}
