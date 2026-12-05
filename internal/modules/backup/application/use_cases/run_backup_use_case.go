// Package use_cases implements backup application flows.
package use_cases

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/backup/domain/constants"
	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
	"github.com/PChaparro/postgres-backups/internal/modules/backup/domain/entities"
	backupErrors "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/errors"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
)

const copyBufferSize = 32 * 1024

// RunBackupUseCase orchestrates a streaming backup to one primary target.
type RunBackupUseCase struct {
	dumper    sharedDefinitions.Dumper
	encryptor sharedDefinitions.Encryptor
	store     sharedDefinitions.ObjectStore
	now       func() time.Time
}

// NewRunBackupUseCaseArgs holds the boundaries for RunBackupUseCase.
type NewRunBackupUseCaseArgs struct {
	// Dumper produces the PostgreSQL dump stream.
	Dumper sharedDefinitions.Dumper

	// Encryptor encrypts the dump stream.
	Encryptor sharedDefinitions.Encryptor

	// Store receives the encrypted objects.
	Store sharedDefinitions.ObjectStore
}

// NewRunBackupUseCase builds a backup use case from its boundaries.
func NewRunBackupUseCase(args NewRunBackupUseCaseArgs) *RunBackupUseCase {
	return &RunBackupUseCase{
		dumper:    args.Dumper,
		encryptor: args.Encryptor,
		store:     args.Store,
		now:       time.Now,
	}
}

// Execute performs the dump, encryption, data upload, and manifest commit.
func (useCase *RunBackupUseCase) Execute(
	ctx context.Context,
	request backupDTO.RunBackupRequest,
) (backupDTO.RunBackupResult, error) {
	startedAt := useCase.now().UTC()
	runID := runid.New(startedAt)
	keys := entities.NewObjectKeys(entities.NewObjectKeysArgs{
		Prefix: request.Prefix,
		RunID:  runID,
	})

	fingerprints, err := useCase.encryptor.Fingerprints(sharedDefinitions.FingerprintRequest{
		Profile:    request.Encryption,
		Recipients: request.Recipients,
	})
	if err != nil {
		return backupDTO.RunBackupResult{}, fmt.Errorf(
			"%w: validating recipients: %w",
			backupErrors.ErrBackupFailed,
			err,
		)
	}

	pgDumpVersion, err := useCase.dumper.Version(ctx)
	if err != nil {
		return backupDTO.RunBackupResult{}, fmt.Errorf(
			"%w: reading pg_dump version: %w",
			backupErrors.ErrBackupFailed,
			err,
		)
	}

	dumpStream, err := useCase.dumper.Dump(ctx, sharedDefinitions.DumpRequest{
		DatabaseURL: request.DatabaseURL,
		Compression: request.Compression,
	})
	if err != nil {
		return backupDTO.RunBackupResult{}, fmt.Errorf(
			"%w: starting pg_dump: %w",
			backupErrors.ErrBackupFailed,
			err,
		)
	}

	databaseResult, err := useCase.streamDatabase(ctx, streamDatabaseArgs{
		Request:    request,
		RunID:      runID,
		Keys:       keys,
		DumpStream: dumpStream,
	})
	if err != nil {
		return backupDTO.RunBackupResult{}, err
	}

	manifest := useCase.buildManifest(buildManifestArgs{
		Request:       request,
		Keys:          keys,
		RunID:         runID,
		CreatedAt:     startedAt,
		PGDumpVersion: pgDumpVersion,
		Fingerprints:  fingerprints,
		Database:      databaseResult,
	})
	if err := useCase.commitManifest(ctx, commitManifestArgs{
		Request:  request,
		Keys:     keys,
		Manifest: manifest,
	}); err != nil {
		cleanupErr := useCase.cleanup(ctx, cleanupArgs{Keys: keys})
		return backupDTO.RunBackupResult{}, joinCleanupError(err, cleanupErr)
	}

	return backupDTO.RunBackupResult{
		RunID:          runID,
		Keys:           keys,
		PlaintextSize:  databaseResult.plaintextSize,
		CiphertextSize: databaseResult.ciphertextSize,
		Duration:       useCase.now().Sub(startedAt),
	}, nil
}

type databaseUploadResult struct {
	plaintextSize  int64
	ciphertextSize int64
	sha256         string
}

type putOutcome struct {
	result sharedDefinitions.PutResult
	err    error
}

// streamDatabaseArgs holds the inputs for streamDatabase.
type streamDatabaseArgs struct {
	Request    backupDTO.RunBackupRequest
	RunID      string
	Keys       entities.ObjectKeys
	DumpStream sharedDefinitions.DumpStream
}

// streamDatabase pipes pg_dump through age into the primary object store.
func (useCase *RunBackupUseCase) streamDatabase(
	ctx context.Context,
	args streamDatabaseArgs,
) (result databaseUploadResult, err error) {
	reader, writer := io.Pipe()
	uploadResult := make(chan putOutcome, 1)

	defer func() {
		if err == nil {
			return
		}
		cleanupErr := useCase.cleanup(ctx, cleanupArgs{Keys: args.Keys})
		err = joinCleanupError(err, cleanupErr)
	}()

	go useCase.uploadDatabase(ctx, uploadDatabaseArgs{
		Request: args.Request,
		RunID:   args.RunID,
		Keys:    args.Keys,
		Reader:  reader,
		Result:  uploadResult,
	})

	encryptedWriter, err := useCase.encryptor.Encrypt(ctx, sharedDefinitions.EncryptRequest{
		Profile:     args.Request.Encryption,
		Recipients:  args.Request.Recipients,
		Destination: writer,
	})
	if err != nil {
		useCase.abortStream(abortStreamArgs{
			DumpStream: args.DumpStream,
			Reader:     reader,
			Writer:     writer,
		})
		<-uploadResult
		return databaseUploadResult{}, fmt.Errorf(
			"%w: starting encryption: %w",
			backupErrors.ErrBackupFailed,
			err,
		)
	}

	hash := sha256.New()
	counter := &countingWriter{}
	copyErr := copyWithContext(ctx, copyWithContextArgs{
		Destination: io.MultiWriter(encryptedWriter, hash, counter),
		Source:      args.DumpStream.Reader(),
	})
	if copyErr != nil {
		useCase.abortStream(abortStreamArgs{
			DumpStream:      args.DumpStream,
			Reader:          reader,
			Writer:          writer,
			EncryptedWriter: encryptedWriter,
		})
		<-uploadResult
		return databaseUploadResult{}, fmt.Errorf(
			"%w: streaming dump: %w",
			backupErrors.ErrBackupFailed,
			copyErr,
		)
	}

	if err := encryptedWriter.Close(); err != nil {
		useCase.abortStream(abortStreamArgs{
			DumpStream: args.DumpStream,
			Reader:     reader,
			Writer:     writer,
		})
		<-uploadResult
		return databaseUploadResult{}, fmt.Errorf(
			"%w: closing encryption: %w",
			backupErrors.ErrBackupFailed,
			err,
		)
	}

	if err := writer.Close(); err != nil {
		useCase.abortStream(abortStreamArgs{
			DumpStream: args.DumpStream,
			Reader:     reader,
			Writer:     writer,
		})
		<-uploadResult
		return databaseUploadResult{}, fmt.Errorf(
			"%w: closing upload stream: %w",
			backupErrors.ErrBackupFailed,
			err,
		)
	}

	upload := <-uploadResult
	if upload.err != nil {
		_ = args.DumpStream.Close()
		return databaseUploadResult{}, fmt.Errorf(
			"%w: uploading dump: %w",
			backupErrors.ErrBackupFailed,
			upload.err,
		)
	}

	if err := args.DumpStream.Wait(); err != nil {
		return databaseUploadResult{}, fmt.Errorf(
			"%w: pg_dump failed: %w",
			backupErrors.ErrBackupFailed,
			err,
		)
	}

	return databaseUploadResult{
		plaintextSize:  counter.written,
		ciphertextSize: upload.result.Size,
		sha256:         hex.EncodeToString(hash.Sum(nil)),
	}, nil
}

// uploadDatabaseArgs holds the inputs for uploadDatabase.
type uploadDatabaseArgs struct {
	Request backupDTO.RunBackupRequest
	RunID   string
	Keys    entities.ObjectKeys
	Reader  io.Reader
	Result  chan<- putOutcome
}

// uploadDatabase uploads the encrypted stream and closes the read side on error
// so a stalled writer cannot deadlock the backup.
func (useCase *RunBackupUseCase) uploadDatabase(
	ctx context.Context,
	args uploadDatabaseArgs,
) {
	upload, err := useCase.store.Put(ctx, sharedDefinitions.PutRequest{
		Key:  args.Keys.Database,
		Body: args.Reader,
		Metadata: map[string]string{
			"run-id":       args.RunID,
			"encryption":   string(args.Request.Encryption),
			"compression":  string(args.Request.Compression),
			"tool-version": args.Request.ToolVersion,
		},
	})
	if err != nil {
		if closer, ok := args.Reader.(io.Closer); ok {
			_ = closer.Close()
		}
		args.Result <- putOutcome{err: err}
		return
	}

	args.Result <- putOutcome{result: upload}
}

// abortStreamArgs holds the resources closed after a streaming failure.
type abortStreamArgs struct {
	DumpStream      sharedDefinitions.DumpStream
	Reader          *io.PipeReader
	Writer          *io.PipeWriter
	EncryptedWriter io.WriteCloser
}

// abortStream closes all pipeline resources after a failure.
func (useCase *RunBackupUseCase) abortStream(args abortStreamArgs) {
	if args.EncryptedWriter != nil {
		_ = args.EncryptedWriter.Close()
	}
	_ = args.Writer.CloseWithError(io.ErrClosedPipe)
	_ = args.Reader.CloseWithError(io.ErrClosedPipe)
	_ = args.DumpStream.Close()
}

// buildManifestArgs holds the inputs for buildManifest.
type buildManifestArgs struct {
	Request       backupDTO.RunBackupRequest
	Keys          entities.ObjectKeys
	RunID         string
	CreatedAt     time.Time
	PGDumpVersion string
	Fingerprints  []string
	Database      databaseUploadResult
}

// buildManifest assembles the encrypted commit metadata.
func (useCase *RunBackupUseCase) buildManifest(args buildManifestArgs) entities.Manifest {
	return entities.Manifest{
		SchemaVersion:         constants.ManifestSchemaVersion,
		RunID:                 args.RunID,
		CreatedAt:             args.CreatedAt,
		ToolVersion:           args.Request.ToolVersion,
		PGDumpVersion:         args.PGDumpVersion,
		DumpFormat:            constants.DumpFormatCustom,
		Compression:           args.Request.Compression,
		Encryption:            args.Request.Encryption,
		RecipientFingerprints: args.Fingerprints,
		Objects: []entities.ManifestObject{{
			Key:             args.Keys.Database,
			Kind:            constants.ObjectKindDatabase,
			PlaintextSize:   args.Database.plaintextSize,
			CiphertextSize:  args.Database.ciphertextSize,
			PlaintextSHA256: args.Database.sha256,
		}},
	}
}

// commitManifestArgs holds the inputs for commitManifest.
type commitManifestArgs struct {
	Request  backupDTO.RunBackupRequest
	Keys     entities.ObjectKeys
	Manifest entities.Manifest
}

// commitManifest encrypts and uploads the manifest as the final commit marker.
func (useCase *RunBackupUseCase) commitManifest(
	ctx context.Context,
	args commitManifestArgs,
) error {
	payload, err := json.Marshal(args.Manifest)
	if err != nil {
		return fmt.Errorf("%w: encoding manifest: %w", backupErrors.ErrManifestCommit, err)
	}

	var encrypted bytes.Buffer
	writer, err := useCase.encryptor.Encrypt(ctx, sharedDefinitions.EncryptRequest{
		Profile:     args.Request.Encryption,
		Recipients:  args.Request.Recipients,
		Destination: &encrypted,
	})
	if err != nil {
		return fmt.Errorf("%w: starting manifest encryption: %w", backupErrors.ErrManifestCommit, err)
	}
	if _, err := writer.Write(payload); err != nil {
		_ = writer.Close()
		return fmt.Errorf("%w: encrypting manifest: %w", backupErrors.ErrManifestCommit, err)
	}
	if err := writer.Close(); err != nil {
		return fmt.Errorf("%w: closing manifest encryption: %w", backupErrors.ErrManifestCommit, err)
	}

	_, err = useCase.store.Put(ctx, sharedDefinitions.PutRequest{
		Key:  args.Keys.Manifest,
		Body: bytes.NewReader(encrypted.Bytes()),
		Metadata: map[string]string{
			"run-id":     args.Manifest.RunID,
			"encryption": string(args.Manifest.Encryption),
		},
	})
	if err != nil {
		return fmt.Errorf("%w: uploading manifest: %w", backupErrors.ErrManifestCommit, err)
	}

	return nil
}

// cleanupArgs holds the exact keys created by a failed run.
type cleanupArgs struct {
	Keys entities.ObjectKeys
}

// cleanup removes the exact keys created by a failed run and reports any
// cleanup failures.
func (useCase *RunBackupUseCase) cleanup(ctx context.Context, args cleanupArgs) error {
	cleanupContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	var failures []error
	if err := useCase.store.Delete(cleanupContext, sharedDefinitions.DeleteRequest{Key: args.Keys.Manifest}); err != nil {
		failures = append(failures, fmt.Errorf("delete manifest %q: %w", args.Keys.Manifest, err))
	}
	if err := useCase.store.Delete(cleanupContext, sharedDefinitions.DeleteRequest{Key: args.Keys.Database}); err != nil {
		failures = append(failures, fmt.Errorf("delete database object %q: %w", args.Keys.Database, err))
	}

	return errors.Join(failures...)
}

// joinCleanupError preserves the original failure and adds cleanup context.
func joinCleanupError(err error, cleanupErr error) error {
	if cleanupErr == nil {
		return err
	}

	return errors.Join(err, fmt.Errorf("cleaning up partial backup: %w", cleanupErr))
}

// countingWriter counts plaintext bytes written to it.
type countingWriter struct {
	written int64
}

// Write counts bytes and always succeeds.
func (counter *countingWriter) Write(data []byte) (int, error) {
	counter.written += int64(len(data))
	return len(data), nil
}

// copyWithContextArgs holds the inputs for copyWithContext.
type copyWithContextArgs struct {
	Destination io.Writer
	Source      io.Reader
}

// copyWithContext copies chunks while honoring context cancellation.
func copyWithContext(ctx context.Context, args copyWithContextArgs) error {
	buffer := make([]byte, copyBufferSize)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}

		read, readErr := args.Source.Read(buffer)
		if read > 0 {
			if _, writeErr := args.Destination.Write(buffer[:read]); writeErr != nil {
				return writeErr
			}
		}
		if readErr == io.EOF {
			return nil
		}
		if readErr != nil {
			return readErr
		}
	}
}
