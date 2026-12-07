package manifest

import (
	"strings"
	"testing"
	"time"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
)

const testRunID = "20261205T030000Z-a1b2c3d4"

func validManifest() domainManifest.Manifest {
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: "prod/app",
		RunID:  testRunID,
	})

	return domainManifest.Manifest{
		SchemaVersion:         domainManifest.SchemaVersion,
		RunID:                 testRunID,
		CreatedAt:             time.Date(2026, 12, 5, 3, 0, 0, 0, time.UTC),
		ToolVersion:           "1.0.0",
		PGDumpVersion:         "pg_dump (PostgreSQL) 18.0",
		DumpFormat:            domainManifest.DumpFormatCustom,
		Compression:           sharedConstants.CompressionGzip,
		Encryption:            sharedConstants.EncryptionMLKEM768X25519,
		RecipientFingerprints: []string{"0123456789abcdef"},
		Objects: []domainManifest.ManifestObject{
			{
				Key:             keys.Database,
				Kind:            domainManifest.ObjectKindDatabase,
				PlaintextSize:   100,
				CiphertextSize:  120,
				PlaintextSHA256: strings.Repeat("a", 64),
			},
			{
				Key:             keys.Globals,
				Kind:            domainManifest.ObjectKindGlobals,
				PlaintextSize:   20,
				CiphertextSize:  30,
				PlaintextSHA256: strings.Repeat("b", 64),
			},
		},
	}
}

func TestValidateManifest(t *testing.T) {
	valid := validManifest()
	keys := domainManifest.NewObjectKeys(domainManifest.NewObjectKeysArgs{
		Prefix: "prod/app",
		RunID:  testRunID,
	})

	tests := []struct {
		name     string
		manifest domainManifest.Manifest
		wantErr  bool
	}{
		{name: "database and globals", manifest: valid},
		{
			name: "database only",
			manifest: func() domainManifest.Manifest {
				copy := valid
				copy.Objects = copy.Objects[:1]
				return copy
			}(),
		},
		{
			name: "unsupported schema",
			manifest: func() domainManifest.Manifest {
				copy := valid
				copy.SchemaVersion = 2
				return copy
			}(),
			wantErr: true,
		},
		{
			name: "different run",
			manifest: func() domainManifest.Manifest {
				copy := valid
				copy.RunID = "20261205T030000Z-deadbeef"
				return copy
			}(),
			wantErr: true,
		},
		{
			name: "different algorithm",
			manifest: func() domainManifest.Manifest {
				copy := valid
				copy.Encryption = sharedConstants.EncryptionX25519
				return copy
			}(),
			wantErr: true,
		},
		{
			name: "no fingerprints",
			manifest: func() domainManifest.Manifest {
				copy := valid
				copy.RecipientFingerprints = nil
				return copy
			}(),
			wantErr: true,
		},
		{
			name: "duplicate kind",
			manifest: func() domainManifest.Manifest {
				copy := valid
				copy.Objects = append(copy.Objects, copy.Objects[0])
				return copy
			}(),
			wantErr: true,
		},
		{
			name: "unexpected key",
			manifest: func() domainManifest.Manifest {
				copy := valid
				copy.Objects = append([]domainManifest.ManifestObject(nil), valid.Objects...)
				copy.Objects[0].Key = "prod/app/other/database.dump.enc"
				return copy
			}(),
			wantErr: true,
		},
		{
			name: "invalid digest",
			manifest: func() domainManifest.Manifest {
				copy := valid
				copy.Objects = append([]domainManifest.ManifestObject(nil), valid.Objects...)
				copy.Objects[0].PlaintextSHA256 = strings.Repeat("A", 64)
				return copy
			}(),
			wantErr: true,
		},
		{
			name: "negative size",
			manifest: func() domainManifest.Manifest {
				copy := valid
				copy.Objects = append([]domainManifest.ManifestObject(nil), valid.Objects...)
				copy.Objects[0].PlaintextSize = -1
				return copy
			}(),
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateManifest(validateManifestArgs{
				Manifest:  test.manifest,
				Keys:      keys,
				RunID:     testRunID,
				Algorithm: sharedConstants.EncryptionMLKEM768X25519,
			})
			if test.wantErr && err == nil {
				t.Fatal("validateManifest() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("validateManifest() error = %v", err)
			}
		})
	}
}

func TestValidateTrustRequest(t *testing.T) {
	valid := strings.Repeat("a", 64)

	tests := []struct {
		name        string
		digest      string
		allow       bool
		wantTrusted bool
		wantErr     bool
	}{
		{name: "trusted digest", digest: valid, wantTrusted: true},
		{name: "missing digest", wantErr: true},
		{name: "missing digest with override", allow: true},
		{name: "short digest", digest: "abc", wantErr: true},
		{name: "uppercase digest", digest: strings.Repeat("A", 64), wantErr: true},
		{name: "non-hex digest", digest: strings.Repeat("z", 64), wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			trusted, err := validateTrustRequest(trustRequestArgs{
				ExpectedSHA256: test.digest,
				AllowUntrusted: test.allow,
			})
			if test.wantErr {
				if err == nil {
					t.Fatal("validateTrustRequest() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("validateTrustRequest() error = %v", err)
			}
			if trusted != test.wantTrusted {
				t.Fatalf("trusted = %v, want %v", trusted, test.wantTrusted)
			}
		})
	}
}

func TestBoundedBuffer(t *testing.T) {
	buffer := &boundedBuffer{limit: 8}
	if _, err := buffer.Write([]byte("12345678")); err != nil {
		t.Fatalf("Write() error = %v", err)
	}
	if _, err := buffer.Write([]byte("9")); err == nil {
		t.Fatal("Write() error = nil, want an error")
	}
	if got := string(buffer.Bytes()); got != "12345678" {
		t.Fatalf("Bytes() = %q, want 12345678", got)
	}
}
