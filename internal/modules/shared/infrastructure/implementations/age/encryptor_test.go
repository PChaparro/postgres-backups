package age_test

import (
	"crypto/sha256"
	"encoding/hex"
	"regexp"
	"slices"
	"testing"

	agecrypto "filippo.io/age"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	ageimpl "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/age"
)

var fingerprintPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

// TestFingerprintsValidation verifies recipient and profile validation through
// the public Fingerprints entry point.
func TestFingerprintsValidation(t *testing.T) {
	pqRecipient, pqIdentity := newHybridIdentity(t)
	secondPQRecipient, _ := newHybridIdentity(t)
	x25519Recipient, x25519Identity := newX25519Identity(t)

	tests := []struct {
		name       string
		profile    sharedConstants.EncryptionProfile
		recipients []string
		wantErr    bool
	}{
		{
			name:       "valid pq recipient",
			profile:    sharedConstants.EncryptionAgePQ,
			recipients: []string{pqRecipient},
		},
		{
			name:       "valid multiple pq recipients",
			profile:    sharedConstants.EncryptionAgePQ,
			recipients: []string{pqRecipient, secondPQRecipient},
		},
		{
			name:       "valid x25519 recipient",
			profile:    sharedConstants.EncryptionAgeX25519,
			recipients: []string{x25519Recipient},
		},
		{
			name:       "unknown profile",
			profile:    "age-unknown",
			recipients: []string{pqRecipient},
			wantErr:    true,
		},
		{
			name:       "empty recipient list",
			profile:    sharedConstants.EncryptionAgePQ,
			recipients: nil,
			wantErr:    true,
		},
		{
			name:       "empty recipient value",
			profile:    sharedConstants.EncryptionAgePQ,
			recipients: []string{""},
			wantErr:    true,
		},
		{
			name:       "pq profile with x25519 recipient",
			profile:    sharedConstants.EncryptionAgePQ,
			recipients: []string{pqRecipient, x25519Recipient},
			wantErr:    true,
		},
		{
			name:       "x25519 profile with pq recipient",
			profile:    sharedConstants.EncryptionAgeX25519,
			recipients: []string{x25519Recipient, pqRecipient},
			wantErr:    true,
		},
		{
			name:       "pq private identity",
			profile:    sharedConstants.EncryptionAgePQ,
			recipients: []string{pqIdentity},
			wantErr:    true,
		},
		{
			name:       "x25519 private identity",
			profile:    sharedConstants.EncryptionAgeX25519,
			recipients: []string{x25519Identity},
			wantErr:    true,
		},
		{
			name:       "invalid recipient",
			profile:    sharedConstants.EncryptionAgePQ,
			recipients: []string{"not-a-recipient"},
			wantErr:    true,
		},
	}

	encryptor := ageimpl.NewEncryptor()
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := encryptor.Fingerprints(sharedDefinitions.FingerprintRequest{Profile: test.profile, Recipients: test.recipients})
			if test.wantErr && err == nil {
				t.Fatal("Fingerprints() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("Fingerprints() error = %v, want nil", err)
			}
		})
	}
}

// TestFingerprintsPreserveOrderAndAreStable verifies fingerprint order,
// stability, format, and that fingerprints never equal the full recipient.
func TestFingerprintsPreserveOrderAndAreStable(t *testing.T) {
	firstRecipient, _ := newHybridIdentity(t)
	secondRecipient, _ := newHybridIdentity(t)
	recipients := []string{firstRecipient, secondRecipient}

	encryptor := ageimpl.NewEncryptor()
	got, err := encryptor.Fingerprints(sharedDefinitions.FingerprintRequest{Profile: sharedConstants.EncryptionAgePQ, Recipients: recipients})
	if err != nil {
		t.Fatalf("Fingerprints() error = %v, want nil", err)
	}

	want := []string{expectedFingerprint(firstRecipient), expectedFingerprint(secondRecipient)}
	if !slices.Equal(got, want) {
		t.Fatalf("Fingerprints() = %v, want %v", got, want)
	}

	again, err := encryptor.Fingerprints(sharedDefinitions.FingerprintRequest{Profile: sharedConstants.EncryptionAgePQ, Recipients: recipients})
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
