// Package manifest defines the encrypted backup manifest model and its object keys.
package manifest

import (
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

const (
	// SchemaVersion is the current encrypted manifest schema.
	SchemaVersion = 1

	// ObjectKindDatabase identifies the database dump object.
	ObjectKindDatabase = "database"

	// ObjectKindGlobals identifies the roles and tablespaces SQL object.
	ObjectKindGlobals = "globals"

	// ObjectKindManifest identifies the manifest object.
	ObjectKindManifest = "manifest"

	// ObjectKindOther identifies an object outside the canonical manifest kinds.
	ObjectKindOther = "object"

	// DumpFormatCustom identifies the pg_dump custom archive format.
	DumpFormatCustom = "custom"
)

// ManifestObject describes one encrypted object referenced by a manifest.
type ManifestObject struct {
	Key             string `json:"key"`
	Kind            string `json:"kind"`
	PlaintextSize   int64  `json:"plaintext_size"`
	CiphertextSize  int64  `json:"ciphertext_size"`
	PlaintextSHA256 string `json:"plaintext_sha256"`
}

// Manifest is the encrypted metadata document that commits a backup run.
type Manifest struct {
	SchemaVersion         int                                 `json:"schema_version"`
	RunID                 string                              `json:"run_id"`
	CreatedAt             time.Time                           `json:"created_at"`
	ToolVersion           string                              `json:"tool_version"`
	PGDumpVersion         string                              `json:"pg_dump_version"`
	DumpFormat            string                              `json:"dump_format"`
	Compression           domainConstants.Compression         `json:"compression"`
	Encryption            domainConstants.EncryptionAlgorithm `json:"encryption"`
	RecipientFingerprints []string                            `json:"recipient_fingerprints"`
	Objects               []ManifestObject                    `json:"objects"`
}

// FindObjectArgs holds the inputs for FindObject.
type FindObjectArgs struct {
	Objects []ManifestObject
	Kind    string
}

// FindObject locates one object by kind.
func FindObject(args FindObjectArgs) (ManifestObject, bool) {
	for _, object := range args.Objects {
		if object.Kind == args.Kind {
			return object, true
		}
	}
	return ManifestObject{}, false
}

// ValidateSHA256 validates a lowercase hexadecimal SHA-256 digest.
func ValidateSHA256(value string) error {
	if len(value) != 64 || strings.ToLower(value) != value {
		return fmt.Errorf("SHA-256 digest must be 64 lowercase hexadecimal characters")
	}
	if _, err := hex.DecodeString(value); err != nil {
		return fmt.Errorf("SHA-256 digest must be 64 lowercase hexadecimal characters")
	}
	return nil
}
