//go:build e2e

package harness

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	postgresAdapter "github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/postgres"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
)

// SeedPlaintext holds the real dump bytes used to build synthetic runs.
type SeedPlaintext struct {
	Database []byte
	Globals  []byte
}

// DumpPlaintextArgs holds the inputs for DumpPlaintext.
type DumpPlaintextArgs struct {
	DatabaseURL    string
	IncludeGlobals bool
	Compression    constants.Compression
}

// DumpPlaintext produces a real pg_dump archive and optional globals script.
func DumpPlaintext(ctx context.Context, args DumpPlaintextArgs) (SeedPlaintext, string, error) {
	compression := args.Compression
	if compression == "" {
		compression = constants.CompressionGzip
	}

	dumper := postgresAdapter.NewDumper()
	version, err := dumper.Version(ctx)
	if err != nil {
		return SeedPlaintext{}, "", err
	}

	database, err := readDumpStream(ctx, readDumpStreamArgs{
		Dumper: dumper,
		Request: definitions.DumpRequest{
			DatabaseURL: args.DatabaseURL,
			Compression: compression,
		},
	})
	if err != nil {
		return SeedPlaintext{}, "", fmt.Errorf("dump database: %w", err)
	}

	result := SeedPlaintext{Database: database}
	if args.IncludeGlobals {
		globals, err := readGlobalsStream(ctx, readGlobalsStreamArgs{
			Dumper:      dumper,
			DatabaseURL: args.DatabaseURL,
		})
		if err != nil {
			return SeedPlaintext{}, "", fmt.Errorf("dump globals: %w", err)
		}
		result.Globals = globals
	}

	return result, version, nil
}

type readDumpStreamArgs struct {
	Dumper  *postgresAdapter.Dumper
	Request definitions.DumpRequest
}

func readDumpStream(ctx context.Context, args readDumpStreamArgs) ([]byte, error) {
	stream, err := args.Dumper.Dump(ctx, args.Request)
	if err != nil {
		return nil, err
	}
	return readAndWait(stream)
}

type readGlobalsStreamArgs struct {
	Dumper      *postgresAdapter.Dumper
	DatabaseURL string
}

func readGlobalsStream(ctx context.Context, args readGlobalsStreamArgs) ([]byte, error) {
	stream, err := args.Dumper.DumpGlobals(ctx, definitions.DumpGlobalsRequest{
		DatabaseURL: args.DatabaseURL,
	})
	if err != nil {
		return nil, err
	}
	return readAndWait(stream)
}

func readAndWait(stream definitions.DumpStream) ([]byte, error) {
	data, readErr := io.ReadAll(stream.Reader())
	if readErr != nil {
		_ = stream.Close()
		return nil, readErr
	}
	if err := stream.Wait(); err != nil {
		_ = stream.Close()
		return nil, err
	}
	return data, nil
}

// SeedRunArgs holds the inputs for SeedRun.
type SeedRunArgs struct {
	Provider        config.StorageProvider
	Bucket          string
	Prefix          string
	RunID           string
	CreatedAt       time.Time
	Identity        *Identity
	Compression     constants.Compression
	Plaintext       SeedPlaintext
	PGDumpVersion   string
	Encryptor       definitions.Encryptor
	MissingManifest bool
}

// SeedRunResult describes the synthetic committed run.
type SeedRunResult struct {
	RunID          string
	Keys           domainManifest.ObjectKeys
	Manifest       domainManifest.Manifest
	ManifestSHA256 string
}

// SeedRun creates a committed run with a controlled timestamp for retention
// and replication scenarios.
func (e *Environment) SeedRun(ctx context.Context, args SeedRunArgs) (SeedRunResult, error) {
	if args.Identity == nil {
		return SeedRunResult{}, fmt.Errorf("seed run requires an identity")
	}
	if len(args.Plaintext.Database) == 0 {
		return SeedRunResult{}, fmt.Errorf("seed run requires database plaintext")
	}

	compression := args.Compression
	if compression == "" {
		compression = constants.CompressionGzip
	}
	createdAt := args.CreatedAt.UTC()
	if createdAt.IsZero() {
		createdAt = time.Now().UTC()
	}
	version := args.PGDumpVersion
	if version == "" {
		version = "pg_dump (PostgreSQL) 18"
	}

	runID := args.RunID
	if runID == "" {
		runID = runid.New(createdAt)
	} else if err := runid.Validate(runID); err != nil {
		return SeedRunResult{}, fmt.Errorf("run ID: %w", err)
	}
	timestamp, err := runid.Timestamp(runID)
	if err != nil {
		return SeedRunResult{}, fmt.Errorf("run ID timestamp: %w", err)
	}
	createdAt = timestamp.UTC()
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: args.Prefix,
		RunID:  runID,
	})
	encryptor := args.Encryptor
	if encryptor == nil {
		encryptor, err = EncryptorFor(args.Identity.Algorithm)
		if err != nil {
			return SeedRunResult{}, err
		}
	}
	recipients := []string{args.Identity.Recipient}
	fingerprints, err := encryptor.Fingerprints(definitions.FingerprintRequest{
		Algorithm:  args.Identity.Algorithm,
		Recipients: recipients,
	})
	if err != nil {
		return SeedRunResult{}, err
	}

	bucket, err := e.seedBucket(args)
	if err != nil {
		return SeedRunResult{}, err
	}
	databaseCiphertext, databaseObject, err := encryptObject(ctx, encryptObjectArgs{
		Encryptor:  encryptor,
		Algorithm:  args.Identity.Algorithm,
		Recipients: recipients,
		Data:       args.Plaintext.Database,
		Key:        keys.Database,
		Kind:       domainManifest.ObjectKindDatabase,
	})
	if err != nil {
		return SeedRunResult{}, err
	}

	objects := []domainManifest.ManifestObject{databaseObject}
	if err := putEncryptedObject(ctx, putEncryptedObjectArgs{
		Bucket:      bucket,
		Key:         keys.Database,
		Data:        databaseCiphertext,
		RunID:       runID,
		Kind:        domainManifest.ObjectKindDatabase,
		Algorithm:   args.Identity.Algorithm,
		Compression: compression,
	}); err != nil {
		return SeedRunResult{}, err
	}

	if len(args.Plaintext.Globals) > 0 {
		globalsCiphertext, globalsObject, err := encryptObject(ctx, encryptObjectArgs{
			Encryptor:  encryptor,
			Algorithm:  args.Identity.Algorithm,
			Recipients: recipients,
			Data:       args.Plaintext.Globals,
			Key:        keys.Globals,
			Kind:       domainManifest.ObjectKindGlobals,
		})
		if err != nil {
			return SeedRunResult{}, err
		}
		objects = append(objects, globalsObject)
		if err := putEncryptedObject(ctx, putEncryptedObjectArgs{
			Bucket:      bucket,
			Key:         keys.Globals,
			Data:        globalsCiphertext,
			RunID:       runID,
			Kind:        domainManifest.ObjectKindGlobals,
			Algorithm:   args.Identity.Algorithm,
			Compression: compression,
		}); err != nil {
			return SeedRunResult{}, err
		}
	}

	manifest := domainManifest.Manifest{
		SchemaVersion:         domainManifest.SchemaVersion,
		RunID:                 runID,
		CreatedAt:             createdAt,
		ToolVersion:           "e2e-seed",
		PGDumpVersion:         version,
		DumpFormat:            domainManifest.DumpFormatCustom,
		Compression:           compression,
		Encryption:            args.Identity.Algorithm,
		RecipientFingerprints: fingerprints,
		Objects:               objects,
	}
	manifestPayload, err := json.Marshal(manifest)
	if err != nil {
		return SeedRunResult{}, err
	}
	manifestDigest := sha256.Sum256(manifestPayload)
	manifestCiphertext, err := encryptBytes(ctx, encryptBytesArgs{
		Encryptor:  encryptor,
		Algorithm:  args.Identity.Algorithm,
		Recipients: recipients,
		Data:       manifestPayload,
	})
	if err != nil {
		return SeedRunResult{}, err
	}

	if !args.MissingManifest {
		err = bucket.PutObject(ctx, PutObjectArgs{
			Key:  keys.Manifest,
			Data: manifestCiphertext,
			Metadata: map[string]string{
				"run_id":     runID,
				"kind":       domainManifest.ObjectKindManifest,
				"encryption": string(args.Identity.Algorithm),
			},
		})
		if err != nil {
			return SeedRunResult{}, err
		}
	}
	return SeedRunResult{
		RunID:          runID,
		Keys:           keys,
		Manifest:       manifest,
		ManifestSHA256: hex.EncodeToString(manifestDigest[:]),
	}, nil
}

type encryptObjectArgs struct {
	Encryptor  definitions.Encryptor
	Algorithm  constants.EncryptionAlgorithm
	Recipients []string
	Data       []byte
	Key        string
	Kind       string
}

func encryptObject(
	ctx context.Context,
	args encryptObjectArgs,
) ([]byte, domainManifest.ManifestObject, error) {
	ciphertext, err := encryptBytes(ctx, encryptBytesArgs{
		Encryptor:  args.Encryptor,
		Algorithm:  args.Algorithm,
		Recipients: args.Recipients,
		Data:       args.Data,
	})
	if err != nil {
		return nil, domainManifest.ManifestObject{}, err
	}
	return ciphertext, domainManifest.ManifestObject{
		Key:             args.Key,
		Kind:            args.Kind,
		PlaintextSize:   int64(len(args.Data)),
		CiphertextSize:  int64(len(ciphertext)),
		PlaintextSHA256: sha256Hex(args.Data),
	}, nil
}

type encryptBytesArgs struct {
	Encryptor  definitions.Encryptor
	Algorithm  constants.EncryptionAlgorithm
	Recipients []string
	Data       []byte
}

func encryptBytes(ctx context.Context, args encryptBytesArgs) ([]byte, error) {
	var destination bytes.Buffer
	writer, err := args.Encryptor.Encrypt(ctx, definitions.EncryptRequest{
		Algorithm:   args.Algorithm,
		Recipients:  args.Recipients,
		Destination: &destination,
	})
	if err != nil {
		return nil, err
	}
	if _, err := writer.Write(args.Data); err != nil {
		_ = writer.Close()
		return nil, err
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return destination.Bytes(), nil
}

type putEncryptedObjectArgs struct {
	Bucket      objectPutter
	Key         string
	Data        []byte
	RunID       string
	Kind        string
	Algorithm   constants.EncryptionAlgorithm
	Compression constants.Compression
}

// objectPutter is the subset of a bucket handle needed to seed objects. The
// S3, GCS, and Azure harness buckets implement it.
type objectPutter interface {
	PutObject(context.Context, PutObjectArgs) error
}

// seedBucket returns the bucket handle for the requested provider.
func (e *Environment) seedBucket(args SeedRunArgs) (objectPutter, error) {
	switch args.Provider {
	case "", config.StorageProviderS3:
		return e.Storage.Bucket(args.Bucket), nil
	case config.StorageProviderGCS:
		return e.GCS.Bucket(args.Bucket), nil
	case config.StorageProviderAzure:
		return e.Azure.Bucket(args.Bucket), nil
	case config.StorageProviderSFTP:
		return e.SFTP.Bucket(args.Bucket), nil
	default:
		return nil, fmt.Errorf("unsupported seed provider %q", args.Provider)
	}
}

func putEncryptedObject(ctx context.Context, args putEncryptedObjectArgs) error {
	metadata := map[string]string{
		"run_id":     args.RunID,
		"kind":       args.Kind,
		"encryption": string(args.Algorithm),
	}
	if args.Kind == domainManifest.ObjectKindDatabase {
		metadata["compression"] = string(args.Compression)
	}
	return args.Bucket.PutObject(ctx, PutObjectArgs{
		Key:      args.Key,
		Data:     args.Data,
		Metadata: metadata,
	})
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
