package cli

import (
	"strings"
	"testing"
)

func TestResolveManifestTrust(t *testing.T) {
	valid := strings.Repeat("a", 64)

	tests := []struct {
		name       string
		digest     string
		allow      bool
		wantTrust  bool
		wantDigest string
		wantErr    bool
	}{
		{name: "valid digest", digest: valid, wantTrust: true, wantDigest: valid},
		{name: "missing digest", wantErr: true},
		{name: "missing digest allowed", allow: true},
		{name: "invalid digest", digest: "abc", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			trust, err := ResolveManifestTrust(ManifestTrustArgs{
				ExpectedSHA256: test.digest,
				AllowUntrusted: test.allow,
			})
			if test.wantErr {
				if err == nil {
					t.Fatal("ResolveManifestTrust() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ResolveManifestTrust() error = %v", err)
			}
			if trust.AllowUntrusted != !test.wantTrust {
				t.Fatalf("AllowUntrusted = %v, want %v", trust.AllowUntrusted, !test.wantTrust)
			}
			if trust.ExpectedSHA256 != test.wantDigest {
				t.Fatalf("ExpectedSHA256 = %q, want %q", trust.ExpectedSHA256, test.wantDigest)
			}
		})
	}
}
