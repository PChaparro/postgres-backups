package ageidentity

import (
	"os"
	"path/filepath"
	"testing"

	agecrypto "filippo.io/age"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// writeIdentity stores identity text with the requested permissions.
func writeIdentity(t *testing.T, content string, mode os.FileMode) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "identity.txt")
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatalf("writing identity file: %v", err)
	}

	return path
}

func TestLoad(t *testing.T) {
	hybrid, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generating hybrid identity: %v", err)
	}
	hybridTwo, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generating second hybrid identity: %v", err)
	}
	x25519, err := agecrypto.GenerateX25519Identity()
	if err != nil {
		t.Fatalf("generating x25519 identity: %v", err)
	}

	tests := []struct {
		name    string
		profile domainConstants.EncryptionProfile
		path    func(t *testing.T) string
		want    int
		wantErr bool
	}{
		{
			name:    "post-quantum identity",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n", 0o600)
			},
			want: 1,
		},
		{
			name:    "classical identity",
			profile: domainConstants.EncryptionAgeX25519,
			path: func(t *testing.T) string {
				return writeIdentity(t, x25519.String()+"\n", 0o600)
			},
			want: 1,
		},
		{
			name:    "multiple matching identities",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n"+hybridTwo.String()+"\n", 0o600)
			},
			want: 2,
		},
		{
			name:    "empty path",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return ""
			},
			wantErr: true,
		},
		{
			name:    "unknown profile",
			profile: "age-unknown",
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n", 0o600)
			},
			wantErr: true,
		},
		{
			name:    "missing file",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return filepath.Join(t.TempDir(), "missing")
			},
			wantErr: true,
		},
		{
			name:    "directory",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return t.TempDir()
			},
			wantErr: true,
		},
		{
			name:    "non-private permissions",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n", 0o644)
			},
			wantErr: true,
		},
		{
			name:    "empty file",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return writeIdentity(t, "", 0o600)
			},
			wantErr: true,
		},
		{
			name:    "invalid identity",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return writeIdentity(t, "not an identity\n", 0o600)
			},
			wantErr: true,
		},
		{
			name:    "wrong identity family",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return writeIdentity(t, x25519.String()+"\n", 0o600)
			},
			wantErr: true,
		},
		{
			name:    "mixed families",
			profile: domainConstants.EncryptionAgePQ,
			path: func(t *testing.T) string {
				return writeIdentity(t, hybrid.String()+"\n"+x25519.String()+"\n", 0o600)
			},
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			identities, err := Load(LoadArgs{Profile: test.profile, Path: test.path(t)})
			if test.wantErr {
				if err == nil {
					t.Fatal("Load() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Load() error = %v", err)
			}
			if len(identities) != test.want {
				t.Fatalf("len(identities) = %d, want %d", len(identities), test.want)
			}
		})
	}
}

func TestValidate(t *testing.T) {
	identity, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generating hybrid identity: %v", err)
	}
	path := writeIdentity(t, identity.String()+"\n", 0o600)

	if err := Validate(LoadArgs{Profile: domainConstants.EncryptionAgePQ, Path: path}); err != nil {
		t.Fatalf("Validate() error = %v", err)
	}
}
