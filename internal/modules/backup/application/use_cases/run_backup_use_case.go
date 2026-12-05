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

	backupDTO "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/dto"
	backupErrors "github.com/PChaparro/postgres-backups/internal/modules/backup/domain/errors"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
)

const copyBufferSize = 32 * 1024

// RunBackupUseCase orchestrates a streaming backup to one primary target.
type RunBackupUseCase struct {
	dumper    sharedDefinitions.Dumper
	encryptor sharedDefinitions.Encryptor
	store     sharedDefinitions.ObjectStore
	replicas  []ReplicaTarget
	now       func() time.Time
}

// NewRunBackupUseCaseArgs holds the boundaries for RunBackupUseCase.
type NewRunBackupUseCaseArgs struct {
	// Dumper produces the PostgreSQL dump streams.
	Dumper sharedDefinitions.Dumper

	// Encryptor encrypts the dump streams.
	Encryptor sharedDefinitions.Encryptor

	// Store receives the encrypted objects.
	Store sharedDefinitions.ObjectStore

	// Replicas receive copies after the primary manifest is committed.
	Replicas []ReplicaTarget
}

// NewRunBackupUseCase builds a backup use case from its boundaries.
func NewRunBackupUseCase(args NewRunBackupUseCaseArgs) *RunBackupUseCase {
	return &RunBackupUseCase{
		dumper:    args.Dumper,
		encryptor: args.Encryptor,
		store:     args.Store,
		replicas:  args.Replicas,
		now:       time.Now,
	}
}

// Execute performs the dumps, encryption, data uploads, and manifest commit.
func (useCase *RunBackupUseCase) Execute(
	ctx context.Context,
	request backupDTO.RunBackupRequest,
) (backupDTO.RunBackupResult, error) {
	startedAt := useCase.now().UTC()
	runID := runid.New(startedAt)
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: request.Prefix,
		RunID:  runID,
	})

	fingerprints, err := useCase.encryptor.Fingerprints(sharedDefinitions.FingerprintRequest{
		Profile:    request.Encryption,
		Recipients: request.Recipients,
	})
	if err != nil {
		return useCase.cleanupFailure(cleanupFailureArgs{Context: ctx, Keys: keys, Err: fmt.Errorf(
			"%w: validating recipients: %w",
			backupErrors.ErrBackupFailed,
			err,
		)})
	}

	pgDumpVersion, err := useCase.dumper.Version(ctx)
	if err != nil {
		return useCase.cleanupFailure(cleanupFailureArgs{Context: ctx, Keys: keys, Err: fmt.Errorf(
			"%w: reading pg_dump version: %w",
			backupErrors.ErrBackupFailed,
			err,
		)})
	}

	databaseStream, err := useCase.dumper.Dump(ctx, sharedDefinitions.DumpRequest{
		DatabaseURL: request.DatabaseURL,
		Compression: request.Compression,
	})
	if err != nil {
		return useCase.cleanupFailure(cleanupFailureArgs{Context: ctx, Keys: keys, Err: fmt.Errorf(
			"%w: starting pg_dump: %w",
			backupErrors.ErrBackupFailed,
			err,
		)})
	}

	databaseResult, err := useCase.streamObject(ctx, streamObjectArgs{
		Request:    request,
		RunID:      runID,
		Key:        keys.Database,
		Kind:       domainManifest.ObjectKindDatabase,
		DumpStream: databaseStream,
	})
	if err != nil {
		return useCase.cleanupFailure(cleanupFailureArgs{Context: ctx, Keys: keys, Err: err})
	}

	objects := []backupObject{{
		Key:    keys.Database,
		Kind:   domainManifest.ObjectKindDatabase,
		Result: databaseResult,
	}}

	if request.IncludeGlobals {
		globalsStream, err := useCase.dumper.DumpGlobals(ctx, sharedDefinitions.DumpGlobalsRequest{
			DatabaseURL: request.DatabaseURL,
		})
		if err != nil {
			return useCase.cleanupFailure(cleanupFailureArgs{Context: ctx, Keys: keys, Err: fmt.Errorf(
				"%w: starting pg_dumpall: %w",
				backupErrors.ErrBackupFailed,
				err,
			)})
		}

		globalsResult, err := useCase.streamObject(ctx, streamObjectArgs{
			Request:    request,
			RunID:      runID,
			Key:        keys.Globals,
			Kind:       domainManifest.ObjectKindGlobals,
			DumpStream: globalsStream,
		})
		if err != nil {
			return useCase.cleanupFailure(cleanupFailureArgs{Context: ctx, Keys: keys, Err: err})
		}

		objects = append(objects, backupObject{
			Key:    keys.Globals,
			Kind:   domainManifest.ObjectKindGlobals,
			Result: globalsResult,
		})
	}

	manifest := useCase.buildManifest(buildManifestArgs{
		Request:       request,
		RunID:         runID,
		CreatedAt:     startedAt,
		PGDumpVersion: pgDumpVersion,
		Fingerprints:  fingerprints,
		Objects:       objects,
	})
	committed, err := useCase.commitManifest(ctx, commitManifestArgs{
		Request:  request,
		Keys:     keys,
		Manifest: manifest,
	})
	if err != nil {
		return useCase.cleanupFailure(cleanupFailureArgs{Context: ctx, Keys: keys, Err: err})
	}

	replicaResults := useCase.replicateReplicas(ctx, replicateReplicasArgs{
		Request: request,
		RunID:   runID,
	})

	results := make([]backupDTO.BackupObjectResult, 0, len(objects))
	for _, object := range objects {
		results = append(results, backupDTO.BackupObjectResult{
			Kind:           object.Kind,
			Key:            object.Key,
			PlaintextSize:  object.Result.plaintextSize,
			CiphertextSize: object.Result.ciphertextSize,
		})
	}

	return backupDTO.RunBackupResult{
		RunID:          runID,
		Keys:           keys,
		Objects:        results,
		Replicas:       replicaResults,
		ManifestSHA256: committed.sha256,
		Duration:       useCase.now().Sub(startedAt),
	}, nil
}

// replicateReplicasArgs holds the inputs for replicateReplicas.
type replicateReplicasArgs struct {
	Request backupDTO.RunBackupRequest
	RunID   string
}

// replicateReplicas copies a committed run to every replica and converts a
// top-level failure into per-target failures so the primary stays committed.
func (useCase *RunBackupUseCase) replicateReplicas(
	ctx context.Context,
	args replicateReplicasArgs,
) []backupDTO.ReplicaTargetResult {
	if len(useCase.replicas) == 0 {
		return nil
	}

	result, err := ReplicateRun(ctx, ReplicateRunArgs{
		RunID:        args.RunID,
		SourcePrefix: args.Request.Prefix,
		Source:       useCase.store,
		Targets:      useCase.replicas,
		Concurrency:  defaultReplicaConcurrency,
	})
	if err == nil {
		return result.Targets
	}

	failed := make([]backupDTO.ReplicaTargetResult, 0, len(useCase.replicas))
	for _, target := range useCase.replicas {
		failed = append(failed, backupDTO.ReplicaTargetResult{
			Target: target.Name,
			Status: backupDTO.ReplicaStatusFailed,
			Error:  err.Error(),
		})
	}

	return failed
}

// objectUploadResult contains the measured sizes and digest of one object.
type objectUploadResult struct {
	plaintextSize  int64
	ciphertextSize int64
	sha256         string
}

// backupObject associates a manifest entry with its upload result.
type backupObject struct {
	Key    string
	Kind   string
	Result objectUploadResult
}

type putOutcome struct {
	result sharedDefinitions.PutResult
	err    error
}

// streamObjectArgs holds the inputs for streamObject.
type streamObjectArgs struct {
	Request    backupDTO.RunBackupRequest
	RunID      string
	Key        string
	Kind       string
	DumpStream sharedDefinitions.DumpStream
}

// streamObject pipes one dump stream through age into the primary object store.
func (useCase *RunBackupUseCase) streamObject(
	ctx context.Context,
	args streamObjectArgs,
) (objectUploadResult, error) {
	reader, writer := io.Pipe()
	uploadResult := make(chan putOutcome, 1)

	go useCase.uploadObject(ctx, uploadObjectArgs{
		Request: args.Request,
		RunID:   args.RunID,
		Key:     args.Key,
		Kind:    args.Kind,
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
		return objectUploadResult{}, fmt.Errorf(
			"%w: starting %s encryption: %w",
			backupErrors.ErrBackupFailed,
			args.Kind,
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
		return objectUploadResult{}, fmt.Errorf(
			"%w: streaming %s dump: %w",
			backupErrors.ErrBackupFailed,
			args.Kind,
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
		return objectUploadResult{}, fmt.Errorf(
			"%w: closing %s encryption: %w",
			backupErrors.ErrBackupFailed,
			args.Kind,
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
		return objectUploadResult{}, fmt.Errorf(
			"%w: closing %s upload stream: %w",
			backupErrors.ErrBackupFailed,
			args.Kind,
			err,
		)
	}

	upload := <-uploadResult
	if upload.err != nil {
		_ = args.DumpStream.Close()
		return objectUploadResult{}, fmt.Errorf(
			"%w: uploading %s object: %w",
			backupErrors.ErrBackupFailed,
			args.Kind,
			upload.err,
		)
	}

	if err := args.DumpStream.Wait(); err != nil {
		return objectUploadResult{}, fmt.Errorf(
			"%w: %s dump failed: %w",
			backupErrors.ErrBackupFailed,
			args.Kind,
			err,
		)
	}

	return objectUploadResult{
		plaintextSize:  counter.written,
		ciphertextSize: upload.result.Size,
		sha256:         hex.EncodeToString(hash.Sum(nil)),
	}, nil
}

// uploadObjectArgs holds the inputs for uploadObject.
type uploadObjectArgs struct {
	Request backupDTO.RunBackupRequest
	RunID   string
	Key     string
	Kind    string
	Reader  io.Reader
	Result  chan<- putOutcome
}

// uploadObject uploads the encrypted stream and closes the read side on error
// so a stalled writer cannot deadlock the backup.
func (useCase *RunBackupUseCase) uploadObject(
	ctx context.Context,
	args uploadObjectArgs,
) {
	metadata := map[string]string{
		"run-id":       args.RunID,
		"kind":         args.Kind,
		"encryption":   string(args.Request.Encryption),
		"tool-version": args.Request.ToolVersion,
	}
	if args.Kind == domainManifest.ObjectKindDatabase {
		metadata["compression"] = string(args.Request.Compression)
	}

	upload, err := useCase.store.Put(ctx, sharedDefinitions.PutRequest{
		Key:      args.Key,
		Body:     args.Reader,
		Metadata: metadata,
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
	RunID         string
	CreatedAt     time.Time
	PGDumpVersion string
	Fingerprints  []string
	Objects       []backupObject
}

// buildManifest assembles the encrypted commit metadata.
func (useCase *RunBackupUseCase) buildManifest(args buildManifestArgs) domainManifest.Manifest {
	objects := make([]domainManifest.ManifestObject, 0, len(args.Objects))
	for _, object := range args.Objects {
		objects = append(objects, domainManifest.ManifestObject{
			Key:             object.Key,
			Kind:            object.Kind,
			PlaintextSize:   object.Result.plaintextSize,
			CiphertextSize:  object.Result.ciphertextSize,
			PlaintextSHA256: object.Result.sha256,
		})
	}

	return domainManifest.Manifest{
		SchemaVersion:         domainManifest.SchemaVersion,
		RunID:                 args.RunID,
		CreatedAt:             args.CreatedAt,
		ToolVersion:           args.Request.ToolVersion,
		PGDumpVersion:         args.PGDumpVersion,
		DumpFormat:            domainManifest.DumpFormatCustom,
		Compression:           args.Request.Compression,
		Encryption:            args.Request.Encryption,
		RecipientFingerprints: args.Fingerprints,
		Objects:               objects,
	}
}

// commitManifestArgs holds the inputs for commitManifest.
type commitManifestArgs struct {
	Request  backupDTO.RunBackupRequest
	Keys     domainManifest.ObjectKeys
	Manifest domainManifest.Manifest
}

// manifestCommitResult reports the plaintext manifest digest.
type manifestCommitResult struct {
	sha256 string
}

// commitManifest encrypts and uploads the manifest as the final commit marker.
func (useCase *RunBackupUseCase) commitManifest(
	ctx context.Context,
	args commitManifestArgs,
) (manifestCommitResult, error) {
	payload, err := json.Marshal(args.Manifest)
	if err != nil {
		return manifestCommitResult{}, fmt.Errorf("%w: encoding manifest: %w", backupErrors.ErrManifestCommit, err)
	}
	manifestDigest := sha256.Sum256(payload)

	var encrypted bytes.Buffer
	writer, err := useCase.encryptor.Encrypt(ctx, sharedDefinitions.EncryptRequest{
		Profile:     args.Request.Encryption,
		Recipients:  args.Request.Recipients,
		Destination: &encrypted,
	})
	if err != nil {
		return manifestCommitResult{}, fmt.Errorf("%w: starting manifest encryption: %w", backupErrors.ErrManifestCommit, err)
	}
	if _, err := writer.Write(payload); err != nil {
		_ = writer.Close()
		return manifestCommitResult{}, fmt.Errorf("%w: encrypting manifest: %w", backupErrors.ErrManifestCommit, err)
	}
	if err := writer.Close(); err != nil {
		return manifestCommitResult{}, fmt.Errorf("%w: closing manifest encryption: %w", backupErrors.ErrManifestCommit, err)
	}

	_, err = useCase.store.Put(ctx, sharedDefinitions.PutRequest{
		Key:  args.Keys.Manifest,
		Body: bytes.NewReader(encrypted.Bytes()),
		Metadata: map[string]string{
			"run-id":     args.Manifest.RunID,
			"kind":       domainManifest.ObjectKindManifest,
			"encryption": string(args.Manifest.Encryption),
		},
	})
	if err != nil {
		return manifestCommitResult{}, fmt.Errorf("%w: uploading manifest: %w", backupErrors.ErrManifestCommit, err)
	}

	return manifestCommitResult{sha256: hex.EncodeToString(manifestDigest[:])}, nil
}

// cleanupArgs holds the exact keys created by a failed run.
type cleanupArgs struct {
	Keys []string
}

// cleanup removes the exact keys created by a failed run and reports cleanup
// failures. Deletes are idempotent, so keys that were never committed are safe.
func (useCase *RunBackupUseCase) cleanup(ctx context.Context, args cleanupArgs) error {
	cleanupContext, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
	defer cancel()

	var failures []error
	for _, key := range args.Keys {
		if key == "" {
			continue
		}
		if err := useCase.store.Delete(cleanupContext, sharedDefinitions.DeleteRequest{Key: key}); err != nil {
			failures = append(failures, fmt.Errorf("delete %q: %w", key, err))
		}
	}

	return errors.Join(failures...)
}

// cleanupFailure preserves a backup failure and reports cleanup problems.
type cleanupFailureArgs struct {
	Context context.Context
	Keys    domainManifest.ObjectKeys
	Err     error
}

func (useCase *RunBackupUseCase) cleanupFailure(
	args cleanupFailureArgs,
) (backupDTO.RunBackupResult, error) {
	cleanupErr := useCase.cleanup(args.Context, cleanupArgs{Keys: []string{
		args.Keys.Manifest,
		args.Keys.Globals,
		args.Keys.Database,
	}})

	return backupDTO.RunBackupResult{}, joinCleanupError(joinCleanupErrorArgs{
		Err:        args.Err,
		CleanupErr: cleanupErr,
	})
}

// joinCleanupError preserves the original failure and adds cleanup context.
type joinCleanupErrorArgs struct {
	Err        error
	CleanupErr error
}

func joinCleanupError(args joinCleanupErrorArgs) error {
	if args.CleanupErr == nil {
		return args.Err
	}

	return errors.Join(args.Err, fmt.Errorf("cleaning up partial backup: %w", args.CleanupErr))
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
