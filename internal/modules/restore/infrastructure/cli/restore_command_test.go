package cli

import (
	"context"
	"errors"
	"testing"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	sharedLogging "github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
)

const (
	testStorageTargets = `{"version":1,"targets":[{"name":"primary","role":"primary","provider":"s3","bucket":"backups","region":"us-east-1","access_key_id":"access","secret_access_key":"secret"}]}`
	testRunID          = "20261205T030000Z-a1b2c3d4"
)

// setRestoreEnv configures the process environment required by the restore command.
func setRestoreEnv(t *testing.T) {
	t.Helper()
	sharedLogging.ResetForTests()
	t.Setenv("ENVIRONMENT", "test")
	t.Setenv("STORAGE_TARGETS", testStorageTargets)
	t.Setenv("ENCRYPTION", string(sharedConstants.EncryptionMLKEM768X25519))
	t.Setenv("ML_KEM_768_X25519_IDENTITY_FILE", "/tmp/test-identity.txt")
	t.Setenv("RESTORE_DATABASE_URL", "postgres://user:password@localhost:5432/restore")
}

// stubDecryptor implements sharedDefinitions.Decryptor for command tests.
type stubDecryptor struct {
	validateErr error
}

// Decrypt reports no decryption work; command tests fail before this runs.
func (stub stubDecryptor) Decrypt(_ context.Context, _ sharedDefinitions.DecryptRequest) error {
	return nil
}

// ValidateIdentity returns the configured identity validation error.
func (stub stubDecryptor) ValidateIdentity(_ sharedDefinitions.IdentityRequest) error {
	return stub.validateErr
}

// runRestoreCommand executes the restore command with the given dependencies.
func runRestoreCommand(t *testing.T, dependencies Dependencies) error {
	t.Helper()
	command := NewRestoreCommand(dependencies)
	command.SilenceUsage = true
	command.SilenceErrors = true
	command.SetArgs([]string{"--run-id", testRunID, "--yes", "--allow-untrusted-manifest"})
	return command.Execute()
}

func TestRunRestoreDecryptorError(t *testing.T) {
	setRestoreEnv(t)

	storeCreated := false
	decryptorCalled := false
	err := runRestoreCommand(t, Dependencies{
		NewDecryptor: func(sharedConstants.EncryptionAlgorithm) (sharedDefinitions.Decryptor, error) {
			decryptorCalled = true
			return nil, errors.New("unsupported encryption algorithm")
		},
		NewStore: func(config.StorageTarget) (sharedDefinitions.ObjectStore, error) {
			storeCreated = true
			return nil, nil
		},
	})

	if err == nil {
		t.Fatal("restore command error = nil, want an error")
	}
	if got := sharedCLI.Code(err); got != 1 {
		t.Fatalf("exit code = %d, want 1", got)
	}
	if !decryptorCalled {
		t.Fatal("NewDecryptor() was not called")
	}
	if storeCreated {
		t.Fatal("NewStore() was called before the decryptor failed")
	}
}

func TestRunRestoreIdentityValidationError(t *testing.T) {
	setRestoreEnv(t)

	storeCreated := false
	decryptorCalled := false
	err := runRestoreCommand(t, Dependencies{
		NewDecryptor: func(sharedConstants.EncryptionAlgorithm) (sharedDefinitions.Decryptor, error) {
			decryptorCalled = true
			return stubDecryptor{validateErr: errors.New("identity does not match algorithm")}, nil
		},
		NewStore: func(config.StorageTarget) (sharedDefinitions.ObjectStore, error) {
			storeCreated = true
			return nil, nil
		},
	})

	if err == nil {
		t.Fatal("restore command error = nil, want an error")
	}
	if got := sharedCLI.Code(err); got != 1 {
		t.Fatalf("exit code = %d, want 1", got)
	}
	if !decryptorCalled {
		t.Fatal("NewDecryptor() was not called")
	}
	if storeCreated {
		t.Fatal("NewStore() was called before identity validation failed")
	}
}
