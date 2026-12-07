// Package manifest reads, authenticates, and validates encrypted backup manifests.
package manifest

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	sharedDefinitions "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/definitions"
	sharedErrors "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/errors"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/runid"
)

const maxManifestSize = 4 << 20

var errManifestTooLarge = errors.New("manifest exceeds size limit")

// Reader retrieves and authenticates backup manifests.
type Reader struct {
	store     sharedDefinitions.ObjectStore
	decryptor sharedDefinitions.Decryptor
}

// NewReaderArgs holds the boundaries for Reader.
type NewReaderArgs struct {
	Store     sharedDefinitions.ObjectStore
	Decryptor sharedDefinitions.Decryptor
}

// NewReader builds a manifest reader.
func NewReader(args NewReaderArgs) *Reader {
	return &Reader{
		store:     args.Store,
		decryptor: args.Decryptor,
	}
}

// ReadRequest identifies one encrypted manifest and its trust anchor.
type ReadRequest struct {
	Prefix         string
	RunID          string
	Algorithm      sharedConstants.EncryptionAlgorithm
	IdentityFile   string
	ExpectedSHA256 string
	AllowUntrusted bool
}

// ReadResult contains a validated manifest and its provenance metadata.
type ReadResult struct {
	Manifest domainManifest.Manifest
	SHA256   string
	Trusted  bool
}

// RawManifest contains an authenticated manifest exactly as decrypted.
type RawManifest struct {
	Bytes   []byte
	SHA256  string
	Trusted bool
}

// Read downloads, authenticates, decodes, and validates one manifest.
func (reader *Reader) Read(ctx context.Context, request ReadRequest) (ReadResult, error) {
	raw, err := reader.ReadRaw(ctx, request)
	if err != nil {
		return ReadResult{}, err
	}

	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: request.Prefix,
		RunID:  request.RunID,
	})

	var decoded domainManifest.Manifest
	if err := json.Unmarshal(raw.Bytes, &decoded); err != nil {
		return ReadResult{}, fmt.Errorf(
			"%w: decoding manifest for run %q: %w",
			sharedErrors.ErrInvalidManifest,
			request.RunID,
			err,
		)
	}

	if err := validateManifest(validateManifestArgs{
		Manifest:  decoded,
		Keys:      keys,
		RunID:     request.RunID,
		Algorithm: request.Algorithm,
	}); err != nil {
		return ReadResult{}, fmt.Errorf(
			"%w: manifest for run %q: %w",
			sharedErrors.ErrInvalidManifest,
			request.RunID,
			err,
		)
	}

	return ReadResult{
		Manifest: decoded,
		SHA256:   raw.SHA256,
		Trusted:  raw.Trusted,
	}, nil
}

// ReadRaw downloads and authenticates a manifest without decoding it.
func (reader *Reader) ReadRaw(
	ctx context.Context,
	request ReadRequest,
) (result RawManifest, err error) {
	if err := runid.Validate(request.RunID); err != nil {
		return RawManifest{}, fmt.Errorf("%w: run ID: %w", sharedErrors.ErrInvalidManifest, err)
	}

	trusted, err := validateTrustRequest(trustRequestArgs{
		ExpectedSHA256: request.ExpectedSHA256,
		AllowUntrusted: request.AllowUntrusted,
	})
	if err != nil {
		return RawManifest{}, err
	}

	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: request.Prefix,
		RunID:  request.RunID,
	})

	object, err := reader.store.Get(ctx, sharedDefinitions.GetRequest{Key: keys.Manifest})
	if err != nil {
		return RawManifest{}, fmt.Errorf(
			"%w: reading manifest for run %q: %w",
			sharedErrors.ErrInvalidManifest,
			request.RunID,
			err,
		)
	}
	defer func() {
		if closeErr := object.Body.Close(); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("closing manifest object: %w", closeErr))
		}
	}()

	decrypted := &boundedBuffer{limit: maxManifestSize}
	if err := reader.decryptor.Decrypt(ctx, sharedDefinitions.DecryptRequest{
		Algorithm:    request.Algorithm,
		IdentityFile: request.IdentityFile,
		Source:       object.Body,
		Destination:  decrypted,
	}); err != nil {
		return RawManifest{}, fmt.Errorf(
			"%w: authenticating manifest for run %q: %w",
			sharedErrors.ErrInvalidManifest,
			request.RunID,
			err,
		)
	}

	digest := sha256.Sum256(decrypted.Bytes())
	actualSHA256 := hex.EncodeToString(digest[:])

	if trusted && subtle.ConstantTimeCompare(
		[]byte(actualSHA256),
		[]byte(strings.TrimSpace(request.ExpectedSHA256)),
	) != 1 {
		return RawManifest{}, fmt.Errorf(
			"%w: manifest for run %q does not match the trusted SHA-256",
			sharedErrors.ErrManifestTrust,
			request.RunID,
		)
	}

	return RawManifest{
		Bytes:   decrypted.Bytes(),
		SHA256:  actualSHA256,
		Trusted: trusted,
	}, nil
}

// trustRequestArgs holds the inputs for validateTrustRequest.
type trustRequestArgs struct {
	ExpectedSHA256 string
	AllowUntrusted bool
}

// validateTrustRequest validates the configured provenance policy.
func validateTrustRequest(args trustRequestArgs) (bool, error) {
	expected := strings.TrimSpace(args.ExpectedSHA256)
	if expected == "" {
		if args.AllowUntrusted {
			return false, nil
		}
		return false, fmt.Errorf(
			"%w: trusted manifest SHA-256 is required; provide --manifest-sha256 or TRUSTED_MANIFEST_SHA256, or explicitly allow an untrusted manifest",
			sharedErrors.ErrManifestTrust,
		)
	}
	if err := domainManifest.ValidateSHA256(expected); err != nil {
		return false, fmt.Errorf("%w: %w", sharedErrors.ErrManifestTrust, err)
	}
	return true, nil
}

// validateManifestArgs holds the inputs for validateManifest.
type validateManifestArgs struct {
	Manifest  domainManifest.Manifest
	Keys      domainManifest.ObjectKeys
	RunID     string
	Algorithm sharedConstants.EncryptionAlgorithm
}

// validateManifest rejects manifests that do not describe the requested run
// exactly and consistently.
func validateManifest(args validateManifestArgs) error {
	decoded := args.Manifest

	if decoded.SchemaVersion != domainManifest.SchemaVersion {
		return fmt.Errorf("unsupported schema version %d", decoded.SchemaVersion)
	}
	if decoded.RunID != args.RunID {
		return fmt.Errorf("run ID %q does not match %q", decoded.RunID, args.RunID)
	}
	if err := runid.Validate(decoded.RunID); err != nil {
		return fmt.Errorf("invalid run ID: %w", err)
	}
	if decoded.CreatedAt.IsZero() {
		return fmt.Errorf("created_at is required")
	}
	if strings.TrimSpace(decoded.ToolVersion) == "" {
		return fmt.Errorf("tool_version is required")
	}
	if strings.TrimSpace(decoded.PGDumpVersion) == "" {
		return fmt.Errorf("pg_dump_version is required")
	}
	if decoded.DumpFormat != domainManifest.DumpFormatCustom {
		return fmt.Errorf("unsupported dump format %q", decoded.DumpFormat)
	}
	if _, err := sharedConstants.ParseCompression(string(decoded.Compression)); err != nil {
		return fmt.Errorf("compression: %w", err)
	}
	if decoded.Encryption != args.Algorithm {
		return fmt.Errorf(
			"encryption algorithm %q does not match requested algorithm %q",
			decoded.Encryption,
			args.Algorithm,
		)
	}
	if len(decoded.RecipientFingerprints) == 0 {
		return fmt.Errorf("recipient_fingerprints is required")
	}
	for _, fingerprint := range decoded.RecipientFingerprints {
		if strings.TrimSpace(fingerprint) == "" {
			return fmt.Errorf("recipient_fingerprints contains an empty value")
		}
	}

	seenKinds := make(map[string]struct{}, len(decoded.Objects))
	for _, object := range decoded.Objects {
		if _, exists := seenKinds[object.Kind]; exists {
			return fmt.Errorf("duplicate object kind %q", object.Kind)
		}
		seenKinds[object.Kind] = struct{}{}

		var expectedKey string
		switch object.Kind {
		case domainManifest.ObjectKindDatabase:
			expectedKey = args.Keys.Database
		case domainManifest.ObjectKindGlobals:
			expectedKey = args.Keys.Globals
		default:
			return fmt.Errorf("unsupported object kind %q", object.Kind)
		}
		if object.Key != expectedKey {
			return fmt.Errorf("object %q has unexpected key %q", object.Kind, object.Key)
		}
		if object.PlaintextSize < 0 || object.CiphertextSize < 0 {
			return fmt.Errorf("object %q has a negative size", object.Kind)
		}
		if err := domainManifest.ValidateSHA256(object.PlaintextSHA256); err != nil {
			return fmt.Errorf("object %q has an invalid SHA-256 digest: %w", object.Kind, err)
		}
	}

	if _, exists := seenKinds[domainManifest.ObjectKindDatabase]; !exists {
		return fmt.Errorf("manifest must describe one database object")
	}

	return nil
}

// boundedBuffer stores up to a size limit and rejects larger payloads.
type boundedBuffer struct {
	buffer bytes.Buffer
	limit  int
}

// Write appends data unless the limit would be exceeded.
func (bounded *boundedBuffer) Write(data []byte) (int, error) {
	if bounded.buffer.Len()+len(data) > bounded.limit {
		return 0, errManifestTooLarge
	}

	return bounded.buffer.Write(data)
}

// Bytes returns the buffered payload.
func (bounded *boundedBuffer) Bytes() []byte {
	return bounded.buffer.Bytes()
}
