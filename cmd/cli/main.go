// Package main is the postgres-backups entry point.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"

	backupCLI "github.com/PChaparro/postgres-backups/internal/modules/backup/infrastructure/cli"
	decryptCLI "github.com/PChaparro/postgres-backups/internal/modules/decrypt/infrastructure/cli"
	restoreCLI "github.com/PChaparro/postgres-backups/internal/modules/restore/infrastructure/cli"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedCLI "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/cli"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	ageAdapter "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/age"
	postgresAdapter "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/postgres"
	s3Adapter "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/s3"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/logging"
	verifyCLI "github.com/PChaparro/postgres-backups/internal/modules/verify/infrastructure/cli"
	"go.uber.org/zap"
)

var version = "dev"

// main wires concrete adapters and executes the CLI.
func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	newStore := func(target config.StorageTarget) (sharedDefinitions.ObjectStore, error) {
		return s3Adapter.NewStore(s3Adapter.Config{
			Name:            target.Name,
			Bucket:          target.Bucket,
			Region:          target.Region,
			Endpoint:        target.Endpoint,
			ForcePathStyle:  target.ForcePathStyle,
			AccessKeyID:     target.AccessKeyID,
			SecretAccessKey: target.SecretAccessKey,
		})
	}
	newDecryptor := func() sharedDefinitions.Decryptor {
		return ageAdapter.NewDecryptor()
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
			NewEncryptor: func() sharedDefinitions.Encryptor {
				return ageAdapter.NewEncryptor()
			},
			NewStore: newStore,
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
