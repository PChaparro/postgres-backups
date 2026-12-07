package agecommon_test

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"testing"

	agecrypto "filippo.io/age"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/agecommon"
)

var fingerprintPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// TestParseRecipients verifies per-algorithm recipient validation.
func TestParseRecipients(t *testing.T) {
	x25519Recipient, x25519Identity := newX25519Identity(t)
	hybridRecipient, hybridIdentity := newHybridIdentity(t)
	secondHybridRecipient, _ := newHybridIdentity(t)

	tests := []struct {
		name       string
		algorithm  sharedConstants.EncryptionAlgorithm
		recipients []string
		want       int
		wantErr    bool
	}{
		{
			name:       "valid x25519 recipient",
			algorithm:  sharedConstants.EncryptionX25519,
			recipients: []string{x25519Recipient},
			want:       1,
		},
		{
			name:       "valid hybrid recipient",
			algorithm:  sharedConstants.EncryptionMLKEM768X25519,
			recipients: []string{hybridRecipient},
			want:       1,
		},
		{
			name:       "valid multiple hybrid recipients",
			algorithm:  sharedConstants.EncryptionMLKEM768X25519,
			recipients: []string{hybridRecipient, secondHybridRecipient},
			want:       2,
		},
		{
			name:       "unknown algorithm",
			algorithm:  "age-unknown",
			recipients: []string{hybridRecipient},
			wantErr:    true,
		},
		{
			name:       "empty recipient list",
			algorithm:  sharedConstants.EncryptionMLKEM768X25519,
			recipients: nil,
			wantErr:    true,
		},
		{
			name:       "empty recipient value",
			algorithm:  sharedConstants.EncryptionMLKEM768X25519,
			recipients: []string{""},
			wantErr:    true,
		},
		{
			name:       "hybrid algorithm with x25519 recipient",
			algorithm:  sharedConstants.EncryptionMLKEM768X25519,
			recipients: []string{x25519Recipient},
			wantErr:    true,
		},
		{
			name:       "x25519 algorithm with hybrid recipient",
			algorithm:  sharedConstants.EncryptionX25519,
			recipients: []string{hybridRecipient},
			wantErr:    true,
		},
		{
			name:       "mixed recipients",
			algorithm:  sharedConstants.EncryptionMLKEM768X25519,
			recipients: []string{hybridRecipient, x25519Recipient},
			wantErr:    true,
		},
		{
			name:       "x25519 private identity as recipient",
			algorithm:  sharedConstants.EncryptionX25519,
			recipients: []string{x25519Identity},
			wantErr:    true,
		},
		{
			name:       "hybrid private identity as recipient",
			algorithm:  sharedConstants.EncryptionMLKEM768X25519,
			recipients: []string{hybridIdentity},
			wantErr:    true,
		},
		{
			name:       "invalid recipient",
			algorithm:  sharedConstants.EncryptionMLKEM768X25519,
			recipients: []string{"not-a-recipient"},
			wantErr:    true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recipients, err := agecommon.ParseRecipients(agecommon.ParseRecipientsArgs{
				Algorithm:  test.algorithm,
				Recipients: test.recipients,
			})
			if test.wantErr {
				if err == nil {
					t.Fatal("ParseRecipients() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseRecipients() error = %v", err)
			}
			if len(recipients) != test.want {
				t.Fatalf("len(recipients) = %d, want %d", len(recipients), test.want)
			}
		})
	}
}

// TestFingerprints verifies fingerprint order, stability, format, and that
// fingerprints never equal the full recipient.
func TestFingerprints(t *testing.T) {
	firstRecipient, _ := newHybridIdentity(t)
	secondRecipient, _ := newHybridIdentity(t)
	recipients := []string{firstRecipient, secondRecipient}

	got, err := agecommon.Fingerprints(agecommon.FingerprintsArgs{
		Algorithm:  sharedConstants.EncryptionMLKEM768X25519,
		Recipients: recipients,
	})
	if err != nil {
		t.Fatalf("Fingerprints() error = %v, want nil", err)
	}

	want := []string{expectedFingerprint(firstRecipient), expectedFingerprint(secondRecipient)}
	if !slices.Equal(got, want) {
		t.Fatalf("Fingerprints() = %v, want %v", got, want)
	}

	again, err := agecommon.Fingerprints(agecommon.FingerprintsArgs{
		Algorithm:  sharedConstants.EncryptionMLKEM768X25519,
		Recipients: recipients,
	})
	if err != nil {
		t.Fatalf("Fingerprints() second call error = %v, want nil", err)
	}
	if !slices.Equal(got, again) {
		t.Fatalf("Fingerprints() is not stable: first = %v, second = %v", got, again)
	}

	for index, value := range got {
		if !fingerprintPattern.MatchString(value) {
			t.Fatalf("fingerprint %d = %q, want 16 lowercase hexadecimal characters", index, value)
		}
		if value == recipients[index] {
			t.Fatalf("fingerprint %d equals the full recipient", index)
		}
	}
}

// TestFingerprintsRejectsInvalidRequests verifies validation guardrails.
func TestFingerprintsRejectsInvalidRequests(t *testing.T) {
	recipient, _ := newX25519Identity(t)

	tests := []struct {
		name       string
		algorithm  sharedConstants.EncryptionAlgorithm
		recipients []string
	}{
		{
			name:       "unknown algorithm",
			algorithm:  "age-unknown",
			recipients: []string{recipient},
		},
		{
			name:       "wrong recipient algorithm",
			algorithm:  sharedConstants.EncryptionMLKEM768X25519,
			recipients: []string{recipient},
		},
		{
			name:       "empty recipients",
			algorithm:  sharedConstants.EncryptionX25519,
			recipients: nil,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if _, err := agecommon.Fingerprints(agecommon.FingerprintsArgs{
				Algorithm:  test.algorithm,
				Recipients: test.recipients,
			}); err == nil {
				t.Fatal("Fingerprints() error = nil, want an error")
			}
		})
	}
}

// TestLoadIdentities verifies identity file validation and parsing.
func TestLoadIdentities(t *testing.T) {
	hybrid, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generating hybrid identity: %v", err)
	}
	hybridTwo, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generating second hybrid identity: %v", err)
	}
	x25519, err := agecrypto.GenerateX25519Identity()
	if err != nil {
		t.Fatalf("generating x25519 identity: %v", err)
	}

	tests := []struct {
		name      string
		algorithm sharedConstants.EncryptionAlgorithm
		path      func(t *testing.T) string
		want      int
		wantErr   bool
	}{
		{
			name:      "hybrid identity",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n", 0o600)
			},
			want: 1,
		},
		{
			name:      "x25519 identity",
			algorithm: sharedConstants.EncryptionX25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, x25519.String()+"\n", 0o600)
			},
			want: 1,
		},
		{
			name:      "multiple matching identities",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n"+hybridTwo.String()+"\n", 0o600)
			},
			want: 2,
		},
		{
			name:      "empty path",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return ""
			},
			wantErr: true,
		},
		{
			name:      "unknown algorithm",
			algorithm: "age-unknown",
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n", 0o600)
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
		{
			name:      "directory",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return t.TempDir()
			},
			wantErr: true,
		},
		{
			name:      "non-private permissions",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n", 0o644)
			},
			wantErr: true,
		},
		{
			name:      "empty file",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, "", 0o600)
			},
			wantErr: true,
		},
		{
			name:      "invalid identity",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, "not an identity\n", 0o600)
			},
			wantErr: true,
		},
		{
			name:      "wrong identity family",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, x25519.String()+"\n", 0o600)
			},
			wantErr: true,
		},
		{
			name:      "mixed families",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n"+x25519.String()+"\n", 0o600)
			},
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			identities, err := agecommon.LoadIdentities(agecommon.LoadIdentitiesArgs{
				Algorithm: test.algorithm,
				Path:      test.path(t),
			})
			if test.wantErr {
				if err == nil {
					t.Fatal("LoadIdentities() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("LoadIdentities() error = %v", err)
			}
			if len(identities) != test.want {
				t.Fatalf("len(identities) = %d, want %d", len(identities), test.want)
			}
		})
	}
}

// TestValidateIdentity verifies a valid identity file passes validation.
func TestValidateIdentity(t *testing.T) {
	identity, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generating hybrid identity: %v", err)
	}
	path := writeIdentity(t, identity.String()+"\n", 0o600)

	if err := agecommon.ValidateIdentity(agecommon.LoadIdentitiesArgs{
		Algorithm: sharedConstants.EncryptionMLKEM768X25519,
		Path:      path,
	}); err != nil {
		t.Fatalf("ValidateIdentity() error = %v", err)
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

// expectedFingerprint returns the first 16 lowercase hexadecimal characters of
// the SHA-256 digest of recipient.
func expectedFingerprint(recipient string) string {
	digest := sha256.Sum256([]byte(recipient))
	return hex.EncodeToString(digest[:])[:16]
}
