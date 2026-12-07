package cli

import (
	"testing"

	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
)

const testRunID = "20261205T030000Z-a1b2c3d4"

func TestValidateDecryptArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    runDecryptArgs
		wantErr bool
	}{
		{
			name: "valid output",
			args: runDecryptArgs{
				RunID:  testRunID,
				Object: domainManifest.ObjectKindDatabase,
				Output: "/tmp/plaintext.dump",
			},
		},
		{
			name: "valid stdout",
			args: runDecryptArgs{
				RunID:  testRunID,
				Object: domainManifest.ObjectKindGlobals,
				Stdout: true,
			},
		},
		{
			name: "missing output and stdout",
			args: runDecryptArgs{
				RunID:  testRunID,
				Object: domainManifest.ObjectKindDatabase,
			},
			wantErr: true,
		},
		{
			name: "output and stdout",
			args: runDecryptArgs{
				RunID:  testRunID,
				Object: domainManifest.ObjectKindDatabase,
				Output: "/tmp/plaintext.dump",
				Stdout: true,
			},
			wantErr: true,
		},
		{
			name: "force without output",
			args: runDecryptArgs{
				RunID:  testRunID,
				Object: domainManifest.ObjectKindDatabase,
				Force:  true,
			},
			wantErr: true,
		},
		{
			name: "force with stdout",
			args: runDecryptArgs{
				RunID:  testRunID,
				Object: domainManifest.ObjectKindDatabase,
				Stdout: true,
				Force:  true,
			},
			wantErr: true,
		},
		{
			name: "invalid object",
			args: runDecryptArgs{
				RunID:  testRunID,
				Object: "invalid",
				Output: "/tmp/plaintext.dump",
			},
			wantErr: true,
		},
		{
			name: "invalid run ID",
			args: runDecryptArgs{
				RunID:  "invalid",
				Object: domainManifest.ObjectKindDatabase,
				Output: "/tmp/plaintext.dump",
			},
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateDecryptArgs(test.args)
			if test.wantErr && err == nil {
				t.Fatal("validateDecryptArgs() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("validateDecryptArgs() error = %v", err)
			}
		})
	}
}
