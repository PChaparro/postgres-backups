package cli

import (
	"errors"
	"testing"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	sharedLogging "github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
)

const testStorageTargets = `{"version":1,"targets":[{"name":"primary","role":"primary","provider":"s3","bucket":"backups","region":"us-east-1","access_key_id":"access","secret_access_key":"secret"}]}`

// setBackupEnv configures the process environment required by the backup command.
func setBackupEnv(t *testing.T) {
	t.Helper()
	sharedLogging.ResetForTests()
	t.Setenv("ENVIRONMENT", "test")
	t.Setenv("STORAGE_TARGETS", testStorageTargets)
	t.Setenv("DATABASE_URL", "postgres://user:password@localhost:5432/app")
	t.Setenv("ENCRYPTION", string(sharedConstants.EncryptionMLKEM768X25519))
	t.Setenv("ML_KEM_768_X25519_RECIPIENTS", "age1testrecipient")
}

func TestRunBackupEncryptorError(t *testing.T) {
	setBackupEnv(t)

	var received sharedConstants.EncryptionAlgorithm
	storeCreated := false

	command := NewBackupCommand(Dependencies{
		NewEncryptor: func(algorithm sharedConstants.EncryptionAlgorithm) (sharedDefinitions.Encryptor, error) {
			received = algorithm
			return nil, errors.New("unsupported encryption algorithm")
		},
		NewStore: func(config.StorageTarget) (sharedDefinitions.ObjectStore, error) {
			storeCreated = true
			return nil, nil
		},
	})
	command.SilenceUsage = true
	command.SilenceErrors = true
	command.SetArgs(nil)

	err := command.Execute()
	if err == nil {
		t.Fatal("backup command error = nil, want an error")
	}
	if got := sharedCLI.Code(err); got != 1 {
		t.Fatalf("exit code = %d, want 1", got)
	}
	if received != sharedConstants.EncryptionMLKEM768X25519 {
		t.Fatalf("NewEncryptor() algorithm = %q, want %q", received, sharedConstants.EncryptionMLKEM768X25519)
	}
	if storeCreated {
		t.Fatal("NewStore() was called before the encryptor failed")
	}
}
