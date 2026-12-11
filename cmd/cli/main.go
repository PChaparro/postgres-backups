// Package main is the postgres-backups entry point.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	backupCLI "github.com/PChaparro/postgres-backups/internal/modules/backup/infrastructure/cli"
	decryptCLI "github.com/PChaparro/postgres-backups/internal/modules/decrypt/infrastructure/cli"
	restoreCLI "github.com/PChaparro/postgres-backups/internal/modules/restore/infrastructure/cli"
	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	agemlkem768x25519 "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/agemlkem768x25519"
	agex25519 "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/agex25519"
	azureAdapter "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/azure"
	gcsAdapter "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/gcs"
	postgresAdapter "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/postgres"
	s3Adapter "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/s3"
	sftpAdapter "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/sftp"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	verifyCLI "github.com/PChaparro/postgres-backups/internal/modules/verify/infrastructure/cli"
	"go.uber.org/zap"
)

var version = "dev"

// main wires concrete adapters and executes the CLI.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	newStore := func(ctx context.Context, target config.StorageTarget) (sharedDefinitions.ObjectStore, error) {
		switch typed := target.(type) {
		case *config.S3Target:
			return s3Adapter.NewStore(s3Adapter.Config{
				Name:            typed.Name(),
				Bucket:          typed.Bucket,
				Region:          typed.Region,
				Endpoint:        typed.EndpointURL,
				ForcePathStyle:  typed.ForcePathStyle,
				AccessKeyID:     typed.AccessKeyID,
				SecretAccessKey: typed.SecretAccessKey,
			})
		case *config.GCSTarget:
			return gcsAdapter.NewStore(ctx, gcsAdapter.Config{
				Name:            typed.Name(),
				Bucket:          typed.Bucket,
				Endpoint:        typed.EndpointURL,
				CredentialsFile: typed.CredentialsFile,
				CredentialsJSON: typed.CredentialsJSON,
				CredentialsADC:  typed.CredentialsADC,
			})
		case *config.AzureTarget:
			return azureAdapter.NewStore(ctx, azureAdapter.Config{
				Name:              typed.Name(),
				AccountName:       typed.AccountName,
				Container:         typed.Container,
				BlobEndpoint:      typed.BlobEndpoint,
				AccountKey:        typed.AccountKey,
				SASToken:          typed.SASToken,
				DefaultCredential: typed.DefaultCredential,
			})
		case *config.SFTPTarget:
			return sftpAdapter.NewStore(ctx, sftpAdapter.Config{
				Name:                 typed.Name(),
				Host:                 typed.Host,
				Port:                 typed.Port,
				User:                 typed.User,
				BasePath:             typed.BasePath,
				Password:             typed.Password,
				PrivateKey:           typed.PrivateKey,
				PrivateKeyFile:       typed.PrivateKeyFile,
				PrivateKeyPassphrase: typed.PrivateKeyPassphrase,
				KnownHosts:           typed.KnownHosts,
				HostKey:              typed.HostKey,
			})
		default:
			return nil, fmt.Errorf("unsupported storage provider %q", target.Provider())
		}
	}
	newEncryptor := func(algorithm sharedConstants.EncryptionAlgorithm) (sharedDefinitions.Encryptor, error) {
		switch algorithm {
		case sharedConstants.EncryptionX25519:
			return agex25519.NewEncryptor(), nil
		case sharedConstants.EncryptionMLKEM768X25519:
			return agemlkem768x25519.NewEncryptor(), nil
		default:
			return nil, fmt.Errorf("unsupported encryption algorithm %q", algorithm)
		}
	}
	newDecryptor := func(algorithm sharedConstants.EncryptionAlgorithm) (sharedDefinitions.Decryptor, error) {
		switch algorithm {
		case sharedConstants.EncryptionX25519:
			return agex25519.NewDecryptor(), nil
		case sharedConstants.EncryptionMLKEM768X25519:
			return agemlkem768x25519.NewDecryptor(), nil
		default:
			return nil, fmt.Errorf("unsupported encryption algorithm %q", algorithm)
		}
	}
	newRestorer := func() sharedDefinitions.Restorer {
		return postgresAdapter.NewRestorer()
	}

	root := sharedCLI.NewRootCommand(version)
	root.AddCommand(
		backupCLI.NewBackupCommand(backupCLI.Dependencies{
			Version: version,
			NewDumper: func() sharedDefinitions.Dumper {
				return postgresAdapter.NewDumper()
			},
			NewEncryptor: newEncryptor,
			NewStore:     newStore,
		}),
		backupCLI.NewReplicateCommand(backupCLI.ReplicationDependencies{
			NewStore: newStore,
		}),
		backupCLI.NewReconcileCommand(backupCLI.ReplicationDependencies{
			NewStore: newStore,
		}),
		verifyCLI.NewVerifyCommand(verifyCLI.Dependencies{
			Version:      version,
			NewStore:     newStore,
			NewDecryptor: newDecryptor,
			NewRestorer:  newRestorer,
		}),
		decryptCLI.NewDecryptCommand(decryptCLI.Dependencies{
			Version:      version,
			NewStore:     newStore,
			NewDecryptor: newDecryptor,
		}),
		restoreCLI.NewRestoreCommand(restoreCLI.Dependencies{
			Version:      version,
			NewStore:     newStore,
			NewDecryptor: newDecryptor,
			NewRestorer:  newRestorer,
		}),
	)

	root.SetArgs(os.Args[1:])
	if err := root.ExecuteContext(ctx); err != nil {
		logging.GetLogger().Error(
			"command failed",
			zap.String("outcome", "failed"),
			zap.Error(err),
		)
		os.Exit(sharedCLI.Code(err))
	}
}
