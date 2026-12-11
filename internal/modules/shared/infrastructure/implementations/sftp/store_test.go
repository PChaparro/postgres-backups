package sftp

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"slices"
	"strings"
	"testing"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/implementations/objectstorecommon"
	"golang.org/x/crypto/ssh"
)

func TestRemotePath(t *testing.T) {
	tests := []struct {
		name     string
		basePath string
		key      string
		want     string
		wantErr  bool
	}{
		{name: "joins base path", basePath: "/srv/backups", key: "run/database.dump.enc", want: "/srv/backups/run/database.dump.enc"},
		{name: "empty base path", key: "run/database.dump.enc", want: "run/database.dump.enc"},
		{name: "rejects empty key", wantErr: true},
		{name: "rejects absolute key", basePath: "/srv/backups", key: "/run/database.dump.enc", wantErr: true},
		{name: "rejects parent segment", basePath: "/srv/backups", key: "run/../../escape", wantErr: true},
		{name: "rejects current segment", basePath: "/srv/backups", key: "run/./database.dump.enc", wantErr: true},
		{name: "rejects empty segment", basePath: "/srv/backups", key: "run//database.dump.enc", wantErr: true},
		{name: "rejects backslash", basePath: "/srv/backups", key: `run\database.dump.enc`, wantErr: true},
		{name: "rejects NUL", basePath: "/srv/backups", key: "run/\x00database", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &Store{basePath: test.basePath}
			got, err := store.remotePath(test.key)
			if test.wantErr {
				if err == nil {
					t.Fatalf("remotePath(%q) = %q, want error", test.key, got)
				}

				return
			}
			if err != nil {
				t.Fatalf("remotePath(%q) error = %v", test.key, err)
			}
			if got != test.want {
				t.Fatalf("remotePath(%q) = %q, want %q", test.key, got, test.want)
			}
		})
	}
}

func TestKeyFromRemote(t *testing.T) {
	tests := []struct {
		name       string
		basePath   string
		remotePath string
		want       string
		wantErr    bool
	}{
		{name: "strips base path", basePath: "/srv/backups", remotePath: "/srv/backups/run/database.dump.enc", want: "run/database.dump.enc"},
		{name: "empty base path", remotePath: "run/database.dump.enc", want: "run/database.dump.enc"},
		{name: "rejects base path itself", basePath: "/srv/backups", remotePath: "/srv/backups", wantErr: true},
		{name: "rejects sibling prefix", basePath: "/srv/backups", remotePath: "/srv/backups-old/run/database.dump.enc", wantErr: true},
		{name: "rejects outside path", basePath: "/srv/backups", remotePath: "/srv/other/run/database.dump.enc", wantErr: true},
		{name: "rejects absolute path without base", remotePath: "/run/database.dump.enc", wantErr: true},
		{name: "rejects parent path without base", remotePath: "../run/database.dump.enc", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			store := &Store{basePath: test.basePath}
			got, err := store.keyFromRemote(test.remotePath)
			if test.wantErr {
				if err == nil {
					t.Fatalf("keyFromRemote(%q) = %q, want error", test.remotePath, got)
				}

				return
			}
			if err != nil {
				t.Fatalf("keyFromRemote(%q) error = %v", test.remotePath, err)
			}
			if got != test.want {
				t.Fatalf("keyFromRemote(%q) = %q, want %q", test.remotePath, got, test.want)
			}
		})
	}
}

func TestNormalizeBasePath(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		want    string
		wantErr bool
	}{
		{name: "empty", want: ""},
		{name: "cleans trailing slash", input: "/srv/backups/", want: "/srv/backups"},
		{name: "relative path", input: "srv/backups", want: "srv/backups"},
		{name: "dot becomes empty", input: ".", want: ""},
		{name: "rejects parent segment", input: "/srv/../etc", wantErr: true},
		{name: "rejects backslash", input: `srv\backups`, wantErr: true},
		{name: "rejects NUL", input: "srv/\x00backups", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := normalizeBasePathE(test.input)
			if test.wantErr {
				if err == nil {
					t.Fatalf("normalizeBasePathE(%q) = %q, want error", test.input, got)
				}

				return
			}
			if err != nil {
				t.Fatalf("normalizeBasePathE(%q) error = %v", test.input, err)
			}
			if got != test.want {
				t.Fatalf("normalizeBasePathE(%q) = %q, want %q", test.input, got, test.want)
			}
		})
	}
}

func TestListCollector(t *testing.T) {
	tests := []struct {
		name       string
		maxKeys    int
		prefix     string
		startAfter string
		add        []string
		wantKeys   []string
		wantToken  string
	}{
		{
			name:       "filters prefix and start after",
			maxKeys:    10,
			prefix:     "run/",
			startAfter: "run/a",
			add:        []string{"other/file", "run/a", "run/b", "run/c"},
			wantKeys:   []string{"run/b", "run/c"},
		},
		{
			name:      "reports next token when page is full",
			maxKeys:   2,
			prefix:    "run/",
			add:       []string{"run/a", "run/b", "run/c"},
			wantKeys:  []string{"run/a", "run/b"},
			wantToken: "run/b",
		},
		{
			name:     "no token when page is exactly full",
			maxKeys:  2,
			prefix:   "run/",
			add:      []string{"run/a", "run/b"},
			wantKeys: []string{"run/a", "run/b"},
		},
		{
			name:     "no token when page has room",
			maxKeys:  3,
			prefix:   "run/",
			add:      []string{"run/a"},
			wantKeys: []string{"run/a"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			collector := &listCollector{
				maxKeys:    test.maxKeys,
				prefix:     test.prefix,
				startAfter: test.startAfter,
			}
			for _, key := range test.add {
				collector.add(listCollectorAddArgs{
					Key:  key,
					Size: int64(len(key)),
				})
			}

			result := collector.result()
			if len(result.Objects) != len(test.wantKeys) {
				t.Fatalf("got %d objects, want %d", len(result.Objects), len(test.wantKeys))
			}
			for index, key := range test.wantKeys {
				if result.Objects[index].Key != key {
					t.Fatalf("object %d = %q, want %q", index, result.Objects[index].Key, key)
				}
			}
			if result.NextToken != test.wantToken {
				t.Fatalf("NextToken = %q, want %q", result.NextToken, test.wantToken)
			}
		})
	}
}

func TestRejectCertAuthority(t *testing.T) {
	const hostKey = "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAILp4fqiiDOfSSyKMr1soPLX0K/2O2GFv2gSnMBKoRT4E sftp-config-test"

	tests := []struct {
		name    string
		input   string
		wantErr bool
	}{
		{name: "plain host key", input: "example.com " + hostKey},
		{name: "revoked host key", input: "@revoked example.com " + hostKey},
		{name: "hashed host", input: "|1|abc|def " + hostKey},
		{name: "certificate authority", input: "@cert-authority *.example.com " + hostKey, wantErr: true},
		{name: "certificate authority after plain key", input: "example.com " + hostKey + "\n@cert-authority *.example.com " + hostKey, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := rejectCertAuthority([]byte(test.input))
			if test.wantErr && err == nil {
				t.Fatal("rejectCertAuthority() = nil, want error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("rejectCertAuthority() error = %v", err)
			}
		})
	}
}

func TestSanitizedErrorDoesNotExposeSFTPDetails(t *testing.T) {
	err := errorSanitizer.Sanitize(objectstorecommon.SanitizeErrorArgs{
		Operation: "open",
		Subject:   "run/database.dump.enc",
		Err:       &testSFTPError{message: "host=backup.example.com user=backup key=/secret/key"},
	})
	if strings.Contains(err.Error(), "backup.example.com") || strings.Contains(err.Error(), "/secret/key") {
		t.Fatalf("sanitized error exposes details: %v", err)
	}
}

func TestHostKeyAlgorithms(t *testing.T) {
	tests := []struct {
		name string
		key  ssh.PublicKey
		want []string
	}{
		{name: "ed25519", key: mustEd25519PublicKey(t), want: []string{ssh.KeyAlgoED25519}},
		{name: "ecdsa", key: mustECDSAPublicKey(t), want: []string{ssh.KeyAlgoECDSA256}},
		{
			name: "rsa",
			key:  mustRSAPublicKey(t),
			want: []string{ssh.KeyAlgoRSASHA512, ssh.KeyAlgoRSASHA256, ssh.KeyAlgoRSA},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got := hostKeyAlgorithms(test.key)
			if !slices.Equal(got, test.want) {
				t.Fatalf("hostKeyAlgorithms() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestKnownHostKeyAlgorithms(t *testing.T) {
	ed25519Key := mustEd25519PublicKey(t)
	ecdsaKey := mustECDSAPublicKey(t)
	rsaKey := mustRSAPublicKey(t)

	tests := []struct {
		name    string
		input   string
		want    []string
		wantErr bool
	}{
		{
			name: "deduplicates and expands rsa",
			input: strings.Join([]string{
				"example.com " + authorizedKey(ed25519Key),
				"example.com " + authorizedKey(ecdsaKey),
				"@revoked example.com " + authorizedKey(rsaKey),
				"example.com " + authorizedKey(ed25519Key),
			}, "\n"),
			want: []string{
				ssh.KeyAlgoED25519,
				ssh.KeyAlgoECDSA256,
				ssh.KeyAlgoRSASHA512,
				ssh.KeyAlgoRSASHA256,
				ssh.KeyAlgoRSA,
			},
		},
		{name: "no host keys", input: "# comment\n\n", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := knownHostKeyAlgorithms([]byte(test.input))
			if test.wantErr {
				if err == nil {
					t.Fatal("knownHostKeyAlgorithms() = nil, want error")
				}
				if !strings.Contains(err.Error(), "known_hosts") {
					t.Fatalf("knownHostKeyAlgorithms() error = %v, want known_hosts context", err)
				}

				return
			}
			if err != nil {
				t.Fatalf("knownHostKeyAlgorithms() error = %v", err)
			}
			if !slices.Equal(got, test.want) {
				t.Fatalf("knownHostKeyAlgorithms() = %v, want %v", got, test.want)
			}
		})
	}
}

func mustEd25519PublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	publicKey, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatalf("generate ed25519 key: %v", err)
	}
	key, err := ssh.NewPublicKey(publicKey)
	if err != nil {
		t.Fatalf("build ed25519 public key: %v", err)
	}

	return key
}

func mustECDSAPublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	privateKey, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate ecdsa key: %v", err)
	}
	key, err := ssh.NewPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatalf("build ecdsa public key: %v", err)
	}

	return key
}

func mustRSAPublicKey(t *testing.T) ssh.PublicKey {
	t.Helper()
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate rsa key: %v", err)
	}
	key, err := ssh.NewPublicKey(&privateKey.PublicKey)
	if err != nil {
		t.Fatalf("build rsa public key: %v", err)
	}

	return key
}

func authorizedKey(key ssh.PublicKey) string {
	return strings.TrimSpace(string(ssh.MarshalAuthorizedKey(key)))
}

type testSFTPError struct {
	message string
}

func (err *testSFTPError) Error() string {
	return err.message
}
