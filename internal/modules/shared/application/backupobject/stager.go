// Package backupobject stages and validates encrypted backup objects.
package backupobject

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"math"
	"os"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/securefile"
)

const copyBufferSize = 32 * 1024

// Stager downloads, decrypts, and validates encrypted backup objects.
type Stager struct {
	store     sharedDefinitions.ObjectStore
	decryptor sharedDefinitions.Decryptor
}

// NewStagerArgs holds the boundaries for Stager.
type NewStagerArgs struct {
	Store     sharedDefinitions.ObjectStore
	Decryptor sharedDefinitions.Decryptor
}

// NewStager builds an object stager.
func NewStager(args NewStagerArgs) *Stager {
	return &Stager{
		store:     args.Store,
		decryptor: args.Decryptor,
	}
}

// StageRequest identifies one encrypted object and its manifest metadata.
type StageRequest struct {
	Key          string
	Algorithm    sharedConstants.EncryptionAlgorithm
	IdentityFile string
	Object       domainManifest.ManifestObject
}

// StagedObject is a validated plaintext file owned by the caller.
type StagedObject struct {
	Path           string
	PlaintextSize  int64
	CiphertextSize int64
	SHA256         string
}

// Stage downloads, authenticates, and validates one object into a 0600 file.
func (stager *Stager) Stage(
	ctx context.Context,
	request StageRequest,
) (result StagedObject, err error) {
	if request.Key == "" {
		return StagedObject{}, fmt.Errorf("object key is required")
	}
	if request.Object.CiphertextSize < 0 {
		return StagedObject{}, fmt.Errorf(
			"object %q manifest ciphertext size %d is invalid",
			request.Key,
			request.Object.CiphertextSize,
		)
	}
	// The download is bounded by the declared size plus one byte, so the
	// increment must not overflow.
	if request.Object.CiphertextSize >= math.MaxInt64 {
		return StagedObject{}, fmt.Errorf(
			"object %q manifest ciphertext size %d is invalid",
			request.Key,
			request.Object.CiphertextSize,
		)
	}

	var plaintextPath string
	published := false
	defer func() {
		if err == nil || !published || plaintextPath == "" {
			return
		}
		if removeErr := os.Remove(plaintextPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("removing plaintext after cleanup failure: %w", removeErr))
		}
		result = StagedObject{}
	}()

	object, err := stager.store.Get(ctx, sharedDefinitions.GetRequest{Key: request.Key})
	if err != nil {
		return StagedObject{}, fmt.Errorf("reading object %q: %w", request.Key, err)
	}
	defer func() {
		_ = object.Body.Close()
	}()

	// When the store reports a size, reject a mismatch before reserving disk
	// space for a body that cannot match the manifest.
	if object.Size >= 0 && object.Size != request.Object.CiphertextSize {
		return StagedObject{}, fmt.Errorf(
			"object %q store reports %d ciphertext bytes, manifest declares %d",
			request.Key,
			object.Size,
			request.Object.CiphertextSize,
		)
	}

	ciphertextFile, err := securefile.CreateTemp(securefile.CreateTempArgs{
		Pattern: "postgres-backups-ciphertext-*",
	})
	if err != nil {
		return StagedObject{}, fmt.Errorf("creating ciphertext temporary file: %w", err)
	}
	ciphertextPath := ciphertextFile.Name()
	ciphertextClosed := false
	defer func() {
		if !ciphertextClosed {
			closeErr := ciphertextFile.Close()
			if closeErr != nil {
				err = errors.Join(err, fmt.Errorf("closing ciphertext temporary file: %w", closeErr))
			}
		}
		if removeErr := os.Remove(ciphertextPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
			err = errors.Join(err, fmt.Errorf("removing ciphertext temporary file: %w", removeErr))
		}
	}()

	ciphertextSize, err := copyWithContext(copyWithContextArgs{
		Context: ctx,
		Source: io.LimitReader(
			object.Body,
			request.Object.CiphertextSize+1,
		),
		Destination: ciphertextFile,
	})
	if err != nil {
		return StagedObject{}, fmt.Errorf("staging object %q: %w", request.Key, err)
	}
	if ciphertextSize != request.Object.CiphertextSize {
		return StagedObject{}, fmt.Errorf(
			"object %q ciphertext size is %d, manifest declares %d",
			request.Key,
			ciphertextSize,
			request.Object.CiphertextSize,
		)
	}
	if err := ciphertextFile.Sync(); err != nil {
		return StagedObject{}, fmt.Errorf("syncing ciphertext temporary file: %w", err)
	}
	if err := ciphertextFile.Close(); err != nil {
		return StagedObject{}, fmt.Errorf("closing ciphertext temporary file: %w", err)
	}
	ciphertextClosed = true

	ciphertextInput, err := os.Open(ciphertextPath)
	if err != nil {
		return StagedObject{}, fmt.Errorf("opening ciphertext temporary file: %w", err)
	}
	ciphertextInputClosed := false
	defer func() {
		if !ciphertextInputClosed {
			closeErr := ciphertextInput.Close()
			if closeErr != nil {
				err = errors.Join(err, fmt.Errorf("closing ciphertext input: %w", closeErr))
			}
		}
	}()

	plaintextFile, err := securefile.CreateTemp(securefile.CreateTempArgs{
		Pattern: "postgres-backups-plaintext-*",
	})
	if err != nil {
		return StagedObject{}, fmt.Errorf("creating plaintext temporary file: %w", err)
	}
	plaintextPath = plaintextFile.Name()
	plaintextClosed := false
	defer func() {
		if !published {
			if !plaintextClosed {
				closeErr := plaintextFile.Close()
				if closeErr != nil {
					err = errors.Join(err, fmt.Errorf("closing plaintext temporary file: %w", closeErr))
				}
			}
			if removeErr := os.Remove(plaintextPath); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				err = errors.Join(err, fmt.Errorf("removing plaintext temporary file: %w", removeErr))
			}
		}
	}()

	hasher := sha256.New()
	counter := &countingWriter{}
	if err := stager.decryptor.Decrypt(ctx, sharedDefinitions.DecryptRequest{
		Algorithm:    request.Algorithm,
		IdentityFile: request.IdentityFile,
		Source:       ciphertextInput,
		Destination:  io.MultiWriter(plaintextFile, hasher, counter),
	}); err != nil {
		return StagedObject{}, fmt.Errorf("authenticating object %q: %w", request.Key, err)
	}
	if counter.count != request.Object.PlaintextSize {
		return StagedObject{}, fmt.Errorf(
			"object %q plaintext size is %d, manifest declares %d",
			request.Key,
			counter.count,
			request.Object.PlaintextSize,
		)
	}
	actualSHA256 := hex.EncodeToString(hasher.Sum(nil))
	if actualSHA256 != request.Object.PlaintextSHA256 {
		return StagedObject{}, fmt.Errorf(
			"object %q plaintext SHA-256 does not match the manifest",
			request.Key,
		)
	}
	if err := plaintextFile.Sync(); err != nil {
		return StagedObject{}, fmt.Errorf("syncing plaintext temporary file: %w", err)
	}
	if err := plaintextFile.Close(); err != nil {
		return StagedObject{}, fmt.Errorf("closing plaintext temporary file: %w", err)
	}
	plaintextClosed = true
	published = true

	return StagedObject{
		Path:           plaintextPath,
		PlaintextSize:  counter.count,
		CiphertextSize: ciphertextSize,
		SHA256:         actualSHA256,
	}, nil
}

// Cleanup removes a staged plaintext file.
func (stager *Stager) Cleanup(staged StagedObject) error {
	if staged.Path == "" {
		return nil
	}
	if err := os.Remove(staged.Path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return fmt.Errorf("removing staged object: %w", err)
	}
	return nil
}

// copyWithContextArgs holds one context-aware copy operation.
type copyWithContextArgs struct {
	Context     context.Context
	Source      io.Reader
	Destination io.Writer
}

// copyWithContext copies data while honoring context cancellation.
func copyWithContext(args copyWithContextArgs) (int64, error) {
	buffer := make([]byte, copyBufferSize)
	var total int64

	for {
		if err := args.Context.Err(); err != nil {
			return total, err
		}
		read, readErr := args.Source.Read(buffer)
		if read > 0 {
			written, writeErr := args.Destination.Write(buffer[:read])
			if writeErr != nil {
				return total, writeErr
			}
			if written != read {
				return total, io.ErrShortWrite
			}
			total += int64(written)
		}
		if readErr != nil {
			if errors.Is(readErr, io.EOF) {
				return total, nil
			}
			return total, readErr
		}
	}
}

// countingWriter counts bytes written to it.
type countingWriter struct {
	count int64
}

// Write records the number of bytes written.
func (counter *countingWriter) Write(data []byte) (int, error) {
	counter.count += int64(len(data))
	return len(data), nil
}
