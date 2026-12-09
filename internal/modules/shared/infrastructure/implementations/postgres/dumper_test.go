package postgres

import (
	"fmt"
	"strings"
	"testing"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

func TestParseDatabaseURL(t *testing.T) {
	tests := []struct {
		name     string
		raw      string
		expected connectionSettings
		wantErr  bool
	}{
		{
			name: "postgres URL with all fields",
			raw:  "postgres://backup:secret@db.example.com:5433/backups?sslmode=require",
			expected: connectionSettings{
				host:     "db.example.com",
				port:     "5433",
				database: "backups",
				user:     "backup",
				password: "secret",
				sslMode:  "require",
			},
		},
		{
			name: "postgresql URL without optional fields",
			raw:  "postgresql://backup@localhost/app",
			expected: connectionSettings{
				host:     "localhost",
				database: "app",
				user:     "backup",
			},
		},
		{
			name: "percent-encoded credentials",
			raw:  "postgres://back%40up:p%40ss%3Aword@host:5432/db",
			expected: connectionSettings{
				host:     "host",
				port:     "5432",
				database: "db",
				user:     "back@up",
				password: "p@ss:word",
			},
		},
		{
			name: "IPv6 host",
			raw:  "postgres://backup:secret@[::1]:5432/db",
			expected: connectionSettings{
				host:     "::1",
				port:     "5432",
				database: "db",
				user:     "backup",
				password: "secret",
			},
		},
		{
			name:    "empty URL",
			raw:     "",
			wantErr: true,
		},
		{
			name:    "unsupported scheme",
			raw:     "mysql://backup:secret@host/db",
			wantErr: true,
		},
		{
			name:    "missing host",
			raw:     "postgres://backup:secret@/db",
			wantErr: true,
		},
		{
			name:    "missing database",
			raw:     "postgres://backup:secret@host:5432/",
			wantErr: true,
		},
		{
			name:    "malformed port",
			raw:     "postgres://backup:secret@host:bad/db",
			wantErr: true,
		},
		{
			name:    "malformed escape in password",
			raw:     "postgres://backup:se%zzcret@host/db",
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			settings, err := parseDatabaseURL(test.raw)
			if test.wantErr {
				if err == nil {
					t.Fatalf("parseDatabaseURL(%q) expected error", test.raw)
				}
				for _, secret := range []string{"secret", "se%zzcret", "backup:secret"} {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("parseDatabaseURL error leaked credentials: %q", err.Error())
					}
				}
				return
			}
			if err != nil {
				t.Fatalf("parseDatabaseURL(%q) returned error: %v", test.raw, err)
			}
			if settings != test.expected {
				t.Fatalf("parseDatabaseURL(%q) = %+v, want %+v", test.raw, settings, test.expected)
			}
		})
	}
}

func TestBuildChildEnv(t *testing.T) {
	parent := []string{
		"PATH=/usr/bin",
		"HOME=/home/backup",
		"TMPDIR=/tmp/backup",
		"TZ=UTC",
		"LANG=en_US.UTF-8",
		"SSL_CERT_FILE=/etc/ssl/certs/ca-certificates.crt",
		"PGSSLROOTCERT=/etc/ssl/root.crt",
		"PGSSLCERT=/etc/ssl/client.crt",
		"PGSSLKEY=/etc/ssl/client.key",
		"AWS_REGION=us-east-1",
		"CI_JOB_TOKEN=ci-secret",
		"PGHOST=inherited",
		"PGPORT=9999",
		"PGDATABASE=inherited",
		"PGUSER=inherited",
		"PGPASSWORD=inherited",
		"PGPASSFILE=/inherited",
		"PGSSLMODE=disable",
		"PGAPPNAME=inherited",
	}

	tests := []struct {
		name         string
		settings     connectionSettings
		passfilePath string
		expected     map[string]string
		absent       []string
	}{
		{
			name: "keeps allowlisted keys and replaces inherited libpq variables",
			settings: connectionSettings{
				host:     "db.example.com",
				port:     "5432",
				database: "app",
				user:     "backup",
				password: "secret",
				sslMode:  "require",
			},
			passfilePath: "/tmp/pgpass",
			expected: map[string]string{
				"PATH":          "/usr/bin",
				"HOME":          "/home/backup",
				"TMPDIR":        "/tmp/backup",
				"TZ":            "UTC",
				"LANG":          "en_US.UTF-8",
				"SSL_CERT_FILE": "/etc/ssl/certs/ca-certificates.crt",
				"PGHOST":        "db.example.com",
				"PGPORT":        "5432",
				"PGDATABASE":    "app",
				"PGUSER":        "backup",
				"PGSSLMODE":     "require",
				"PGPASSFILE":    "/tmp/pgpass",
			},
			absent: []string{"AWS_REGION", "CI_JOB_TOKEN", "PGPASSWORD", "PGAPPNAME"},
		},
		{
			name: "omits empty optional variables",
			settings: connectionSettings{
				host:     "db.example.com",
				database: "app",
				user:     "backup",
			},
			passfilePath: "/tmp/pgpass",
			expected: map[string]string{
				"PGHOST":     "db.example.com",
				"PGDATABASE": "app",
				"PGUSER":     "backup",
				"PGPASSFILE": "/tmp/pgpass",
			},
			absent: []string{"PGPORT", "PGSSLMODE", "PGPASSWORD", "AWS_REGION", "CI_JOB_TOKEN"},
		},
		{
			name: "preserves allowlisted client certificate keys",
			settings: connectionSettings{
				host:     "db.example.com",
				database: "app",
				user:     "backup",
			},
			passfilePath: "/tmp/pgpass",
			expected: map[string]string{
				"PGSSLROOTCERT": "/etc/ssl/root.crt",
				"PGSSLCERT":     "/etc/ssl/client.crt",
				"PGSSLKEY":      "/etc/ssl/client.key",
			},
			absent: []string{"PGPASSWORD", "PGAPPNAME"},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			entries := buildChildEnv(buildChildEnvArgs{
				parent:       parent,
				settings:     test.settings,
				passfilePath: test.passfilePath,
			})
			got, err := envMap(entries)
			if err != nil {
				t.Fatal(err)
			}

			for key, want := range test.expected {
				if got[key] != want {
					t.Errorf("environment %s = %q, want %q", key, got[key], want)
				}
			}
			for _, key := range test.absent {
				if value, ok := got[key]; ok {
					t.Errorf("environment contains unexpected %s=%q", key, value)
				}
			}
		})
	}
}

func TestPassfileLine(t *testing.T) {
	tests := []struct {
		name     string
		settings connectionSettings
		want     string
		wantErr  bool
	}{
		{
			name: "simple fields",
			settings: connectionSettings{
				host:     "db.example.com",
				port:     "5432",
				database: "app",
				user:     "backup",
				password: "secret",
			},
			want: "db.example.com:5432:app:backup:secret\n",
		},
		{
			name: "escapes backslashes and colons",
			settings: connectionSettings{
				host:     `db\host`,
				port:     "5432",
				database: "app:prod",
				user:     `back\up`,
				password: `se:cr\et`,
			},
			want: `db\\host:5432:app\:prod:back\\up:se\:cr\\et` + "\n",
		},
		{
			name: "rejects newline in password",
			settings: connectionSettings{
				host:     "host",
				port:     "5432",
				database: "app",
				user:     "backup",
				password: "secret\ninjected",
			},
			wantErr: true,
		},
		{
			name: "rejects carriage return in host",
			settings: connectionSettings{
				host:     "host\r",
				port:     "5432",
				database: "app",
				user:     "backup",
				password: "secret",
			},
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			line, err := passfileLine(test.settings)
			if test.wantErr {
				if err == nil {
					t.Fatal("passfileLine expected error")
				}
				return
			}
			if err != nil {
				t.Fatalf("passfileLine returned error: %v", err)
			}
			if line != test.want {
				t.Fatalf("passfileLine = %q, want %q", line, test.want)
			}
		})
	}
}

func TestCompressionArgument(t *testing.T) {
	tests := []struct {
		compression sharedConstants.Compression
		want        string
		wantErr     bool
	}{
		{compression: sharedConstants.CompressionGzip, want: "gzip:6"},
		{compression: sharedConstants.CompressionZstd, want: "zstd:3"},
		{compression: sharedConstants.CompressionNone, want: "none"},
		{compression: "", wantErr: true},
		{compression: "lz4", wantErr: true},
	}

	for _, test := range tests {
		t.Run(string(test.compression), func(t *testing.T) {
			got, err := compressionArgument(test.compression)
			if test.wantErr {
				if err == nil {
					t.Fatalf("compressionArgument(%q) expected error", test.compression)
				}
				return
			}
			if err != nil {
				t.Fatalf("compressionArgument(%q) returned error: %v", test.compression, err)
			}
			if got != test.want {
				t.Fatalf("compressionArgument(%q) = %q, want %q", test.compression, got, test.want)
			}
		})
	}
}

// envMap converts a list of key=value entries into a map.
func envMap(entries []string) (map[string]string, error) {
	result := make(map[string]string, len(entries))
	for _, entry := range entries {
		key, value, ok := strings.Cut(entry, "=")
		if !ok {
			return nil, fmt.Errorf("malformed environment entry %q", entry)
		}
		result[key] = value
	}

	return result, nil
}
