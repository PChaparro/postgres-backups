package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	agecrypto "filippo.io/age"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// backupRequirements declares the configuration consumed by the backup command.
func backupRequirements() Requirements {
	return Requirements{Backup: true, Database: true, Recipients: true}
}

const validTargetsJSON = `{"version":1,"targets":[{"name":"primary","role":"primary","provider":"s3","bucket":"backups","region":"us-east-1","access_key_id":"access","secret_access_key":"secret"}]}`

var (
	testPQRecipient      = mustHybridRecipient()
	testPQRecipientTwo   = mustHybridRecipient()
	testX25519Recipient  = mustX25519Recipient()
	testX25519Recipient2 = mustX25519Recipient()
)

func validRawConfig() rawConfig {
	return rawConfig{
		Environment:       "test",
		DatabaseURL:       "postgres://user:password@localhost:5432/app",
		StorageTargetsRaw: validTargetsJSON,
		Encryption:        "age-pq",
		AgePQRecipients:   testPQRecipient,
		Compression:       "gzip",
		RunTimeout:        "6h",
		LogLevel:          "info",
		LogFormat:         "json",
	}
}

func mustHybridRecipient() string {
	identity, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		panic(err)
	}
	return identity.Recipient().String()
}

func mustX25519Recipient() string {
	identity, err := agecrypto.GenerateX25519Identity()
	if err != nil {
		panic(err)
	}
	return identity.Recipient().String()
}

// writeIdentityFile stores identity text in a temporary file with mode 0600.
func writeIdentityFile(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "identity.txt")
	if err := os.WriteFile(path, []byte(content+"\n"), 0o600); err != nil {
		t.Fatalf("writing identity file: %v", err)
	}

	return path
}

func TestBuildConfig(t *testing.T) {
	t.Run("valid configuration", func(t *testing.T) {
		cfg, err := buildConfig(buildConfigArgs{Raw: validRawConfig(), Requirements: backupRequirements()})
		if err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}

		if cfg.Primary.Name != "primary" {
			t.Fatalf("Primary.Name = %q, want primary", cfg.Primary.Name)
		}
		if cfg.Encryption != "age-pq" {
			t.Fatalf("Encryption = %q, want age-pq", cfg.Encryption)
		}
		if !slices.Equal(cfg.Recipients, []string{testPQRecipient}) {
			t.Fatalf("Recipients = %v, want [%s]", cfg.Recipients, testPQRecipient)
		}
		if cfg.RunTimeout != 6*time.Hour {
			t.Fatalf("RunTimeout = %v, want 6h", cfg.RunTimeout)
		}
	})

	t.Run("non-selected recipient family produces a warning", func(t *testing.T) {
		raw := validRawConfig()
		raw.AgeX25519Raw = testX25519Recipient

		cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: backupRequirements()})
		if err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
		if len(cfg.Warnings) != 1 {
			t.Fatalf("len(Warnings) = %d, want 1", len(cfg.Warnings))
		}
		if !strings.Contains(cfg.Warnings[0], "AGE_X25519_RECIPIENTS") {
			t.Fatalf("warning = %q, want AGE_X25519_RECIPIENTS", cfg.Warnings[0])
		}
	})
}

func TestBuildConfigIdentity(t *testing.T) {
	hybridIdentity, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generating hybrid identity: %v", err)
	}
	x25519Identity, err := agecrypto.GenerateX25519Identity()
	if err != nil {
		t.Fatalf("generating x25519 identity: %v", err)
	}

	t.Run("loads the selected identity", func(t *testing.T) {
		raw := validRawConfig()
		raw.AgePQIdentityFile = writeIdentityFile(t, hybridIdentity.String())

		cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: Requirements{Identity: true}})
		if err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
		if cfg.IdentityFile != raw.AgePQIdentityFile {
			t.Fatalf("IdentityFile = %q, want %q", cfg.IdentityFile, raw.AgePQIdentityFile)
		}
	})

	t.Run("requires an identity", func(t *testing.T) {
		if _, err := buildConfig(buildConfigArgs{Raw: validRawConfig(), Requirements: Requirements{Identity: true}}); err == nil {
			t.Fatal("buildConfig() error = nil, want an error")
		}
	})

	t.Run("rejects non-private permissions", func(t *testing.T) {
		raw := validRawConfig()
		raw.AgePQIdentityFile = writeIdentityFile(t, hybridIdentity.String())
		if err := os.Chmod(raw.AgePQIdentityFile, 0o644); err != nil {
			t.Fatalf("changing identity mode: %v", err)
		}

		if _, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: Requirements{Identity: true}}); err == nil {
			t.Fatal("buildConfig() error = nil, want an error")
		}
	})

	t.Run("rejects an identity from another profile", func(t *testing.T) {
		raw := validRawConfig()
		raw.AgePQIdentityFile = writeIdentityFile(t, x25519Identity.String())

		if _, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: Requirements{Identity: true}}); err == nil {
			t.Fatal("buildConfig() error = nil, want an error")
		}
	})

	t.Run("ignores identity settings when not required", func(t *testing.T) {
		raw := validRawConfig()
		raw.AgePQIdentityFile = filepath.Join(t.TempDir(), "missing")

		cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: backupRequirements()})
		if err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
		if cfg.IdentityFile != "" {
			t.Fatalf("IdentityFile = %q, want empty", cfg.IdentityFile)
		}
	})

	t.Run("does not require DATABASE_URL for identity-only commands", func(t *testing.T) {
		raw := validRawConfig()
		raw.DatabaseURL = ""
		raw.AgePQIdentityFile = writeIdentityFile(t, hybridIdentity.String())

		if _, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: Requirements{Identity: true}}); err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
	})

	t.Run("accepts INCLUDE_GLOBALS", func(t *testing.T) {
		raw := validRawConfig()
		raw.IncludeGlobals = true

		cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: backupRequirements()})
		if err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
		if !cfg.IncludeGlobals {
			t.Fatal("IncludeGlobals = false, want true")
		}
	})
}

func TestBuildConfigRestoreTarget(t *testing.T) {
	t.Run("loads an explicit target", func(t *testing.T) {
		raw := validRawConfig()
		raw.DatabaseURL = ""
		raw.RestoreDatabaseURL = "postgres://user:password@restore-host:5432/restored"

		cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: Requirements{RestoreTarget: true}})
		if err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
		if cfg.RestoreDatabaseURL != raw.RestoreDatabaseURL {
			t.Fatalf("RestoreDatabaseURL = %q, want %q", cfg.RestoreDatabaseURL, raw.RestoreDatabaseURL)
		}
	})

	t.Run("requires an explicit target", func(t *testing.T) {
		raw := validRawConfig()
		raw.DatabaseURL = ""

		if _, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: Requirements{RestoreTarget: true}}); err == nil {
			t.Fatal("buildConfig() error = nil, want an error")
		}
	})

	t.Run("rejects the backup source database", func(t *testing.T) {
		raw := validRawConfig()
		raw.RestoreDatabaseURL = raw.DatabaseURL

		if _, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: Requirements{RestoreTarget: true}}); err == nil {
			t.Fatal("buildConfig() error = nil, want an error")
		}
	})

	t.Run("ignores unused restore settings", func(t *testing.T) {
		raw := validRawConfig()
		raw.RestoreDatabaseURL = "not-a-url"

		if _, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: backupRequirements()}); err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
	})
}

func TestValidateEnvironment(t *testing.T) {
	for _, environment := range []sharedConstants.Environment{sharedConstants.EnvironmentDevelopment, sharedConstants.EnvironmentProduction, sharedConstants.EnvironmentTest} {
		t.Run(string(environment), func(t *testing.T) {
			if err := validateEnvironment(environment); err != nil {
				t.Fatalf("validateEnvironment() error = %v", err)
			}
		})
	}

	if err := validateEnvironment("staging"); err == nil {
		t.Fatal("validateEnvironment() error = nil, want an error")
	}
}

func TestApplyOverrides(t *testing.T) {
	encryption := "age-x25519"
	compression := "zstd"
	raw := validRawConfig()

	applyOverrides(applyOverridesArgs{
		Raw: &raw,
		Overrides: Overrides{
			Encryption:  &encryption,
			Compression: &compression,
		},
	})

	if raw.Encryption != encryption {
		t.Fatalf("Encryption = %q, want %q", raw.Encryption, encryption)
	}
	if raw.Compression != compression {
		t.Fatalf("Compression = %q, want %q", raw.Compression, compression)
	}
}

func TestValidateDatabaseURL(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{name: "postgres scheme", raw: "postgres://user:pass@localhost:5432/app"},
		{name: "postgresql scheme", raw: "postgresql://user:pass@localhost/app"},
		{name: "missing scheme", raw: "localhost:5432/app", wantErr: true},
		{name: "unsupported scheme", raw: "mysql://user:pass@localhost/app", wantErr: true},
		{name: "missing host", raw: "postgres:///app", wantErr: true},
		{name: "missing database", raw: "postgres://user:pass@localhost", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateDatabaseURL(validateDatabaseURLArgs{Setting: "DATABASE_URL", Raw: test.raw})
			if test.wantErr && err == nil {
				t.Fatal("validateDatabaseURL() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("validateDatabaseURL() error = %v", err)
			}
		})
	}
}

func TestParseStorageTargets(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{name: "valid", raw: validTargetsJSON},
		{name: "invalid JSON", raw: `{`, wantErr: true},
		{name: "unsupported version", raw: `{"version":2,"targets":[]}`, wantErr: true},
		{name: "empty targets", raw: `{"version":1,"targets":[]}`, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			_, err := parseStorageTargets(test.raw)
			if test.wantErr && err == nil {
				t.Fatal("parseStorageTargets() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("parseStorageTargets() error = %v", err)
			}
		})
	}
}

func TestValidateTargets(t *testing.T) {
	primary := StorageTarget{
		Name:            "primary",
		Role:            sharedConstants.StorageRolePrimary,
		Provider:        sharedConstants.StorageProviderS3,
		Bucket:          "backups",
		Region:          "us-east-1",
		AccessKeyID:     "access",
		SecretAccessKey: "secret",
	}

	tests := []struct {
		name         string
		targets      []StorageTarget
		wantReplicas int
		wantErr      bool
	}{
		{name: "one primary", targets: []StorageTarget{primary}},
		{name: "one replica", targets: []StorageTarget{primary, {Name: "replica", Role: sharedConstants.StorageRoleReplica, Provider: sharedConstants.StorageProviderS3, Bucket: "b", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"}}, wantReplicas: 1},
		{name: "two replicas", targets: []StorageTarget{primary, {Name: "replica-a", Role: sharedConstants.StorageRoleReplica, Provider: sharedConstants.StorageProviderS3, Bucket: "b", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"}, {Name: "replica-b", Role: sharedConstants.StorageRoleReplica, Provider: sharedConstants.StorageProviderS3, Bucket: "b2", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"}}, wantReplicas: 2},
		{name: "same destination as primary", targets: []StorageTarget{primary, {Name: "replica", Role: sharedConstants.StorageRoleReplica, Provider: sharedConstants.StorageProviderS3, Bucket: "backups", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"}}, wantErr: true},
		{name: "same normalized destination", targets: []StorageTarget{{Name: "primary", Role: sharedConstants.StorageRolePrimary, Provider: sharedConstants.StorageProviderS3, Bucket: "backups", Region: "us-east-1", Endpoint: "https://s3.example/", Prefix: "/prod/app/", AccessKeyID: "access", SecretAccessKey: "secret"}, {Name: "replica", Role: sharedConstants.StorageRoleReplica, Provider: sharedConstants.StorageProviderS3, Bucket: "backups", Region: "r", Endpoint: "https://s3.example", Prefix: "prod/app", AccessKeyID: "a", SecretAccessKey: "s"}}, wantErr: true},
		{name: "same bucket different prefix", targets: []StorageTarget{{Name: "primary", Role: sharedConstants.StorageRolePrimary, Provider: sharedConstants.StorageProviderS3, Bucket: "backups", Region: "us-east-1", Prefix: "prod-a", AccessKeyID: "access", SecretAccessKey: "secret"}, {Name: "replica", Role: sharedConstants.StorageRoleReplica, Provider: sharedConstants.StorageProviderS3, Bucket: "backups", Region: "r", Prefix: "prod-b", AccessKeyID: "a", SecretAccessKey: "s"}}, wantReplicas: 1},
		{name: "duplicate name", targets: []StorageTarget{primary, primary}, wantErr: true},
		{name: "no primary", targets: []StorageTarget{{Name: "replica", Role: sharedConstants.StorageRoleReplica, Provider: sharedConstants.StorageProviderS3, Bucket: "b", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"}}, wantErr: true},
		{name: "multiple primaries", targets: []StorageTarget{primary, primary}, wantErr: true},
		{name: "invalid role", targets: []StorageTarget{{Name: "other", Role: "other", Provider: sharedConstants.StorageProviderS3, Bucket: "b", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"}}, wantErr: true},
		{name: "unsupported provider", targets: []StorageTarget{{Name: "primary", Role: sharedConstants.StorageRolePrimary, Provider: "gcs", Bucket: "b", Region: "r", AccessKeyID: "a", SecretAccessKey: "s"}}, wantErr: true},
		{name: "missing bucket", targets: []StorageTarget{{Name: "primary", Role: sharedConstants.StorageRolePrimary, Provider: sharedConstants.StorageProviderS3, Region: "r", AccessKeyID: "a", SecretAccessKey: "s"}}, wantErr: true},
		{name: "invalid endpoint", targets: []StorageTarget{{Name: "primary", Role: sharedConstants.StorageRolePrimary, Provider: sharedConstants.StorageProviderS3, Bucket: "b", Region: "r", Endpoint: "http://", AccessKeyID: "a", SecretAccessKey: "s"}}, wantErr: true},
		{name: "prefix escapes namespace", targets: []StorageTarget{{Name: "primary", Role: sharedConstants.StorageRolePrimary, Provider: sharedConstants.StorageProviderS3, Bucket: "b", Region: "r", Prefix: "prod/../other", AccessKeyID: "a", SecretAccessKey: "s"}}, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			selection, err := validateTargets(StorageTargets{Version: StorageTargetsVersion, Targets: test.targets})
			if test.wantErr && err == nil {
				t.Fatal("validateTargets() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("validateTargets() error = %v", err)
			}
			if !test.wantErr && len(selection.Replicas) != test.wantReplicas {
				t.Fatalf("replicas = %d, want %d", len(selection.Replicas), test.wantReplicas)
			}
		})
	}
}

func TestValidatePrefix(t *testing.T) {
	tests := []struct {
		name    string
		prefix  string
		wantErr bool
	}{
		{name: "empty", prefix: ""},
		{name: "simple", prefix: "prod/app"},
		{name: "leading and trailing slash", prefix: "/prod/app/"},
		{name: "parent segment", prefix: "../escape", wantErr: true},
		{name: "nested parent segment", prefix: "prod/../escape", wantErr: true},
		{name: "backslash", prefix: `prod\app`, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validatePrefix(test.prefix)
			if test.wantErr && err == nil {
				t.Fatal("validatePrefix() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("validatePrefix() error = %v", err)
			}
		})
	}
}

func TestSelectRecipients(t *testing.T) {
	tests := []struct {
		name       string
		encryption sharedConstants.EncryptionProfile
		pqRaw      string
		x25519Raw  string
		want       []string
		wantWarn   bool
		wantErr    bool
	}{
		{
			name:       "post-quantum profile",
			encryption: sharedConstants.EncryptionAgePQ,
			pqRaw:      testPQRecipient + ", " + testPQRecipientTwo,
			want:       []string{testPQRecipient, testPQRecipientTwo},
		},
		{
			name:       "classical profile",
			encryption: sharedConstants.EncryptionAgeX25519,
			x25519Raw:  testX25519Recipient + " " + testX25519Recipient2,
			want:       []string{testX25519Recipient, testX25519Recipient2},
		},
		{
			name:       "duplicates removed",
			encryption: sharedConstants.EncryptionAgePQ,
			pqRaw:      testPQRecipient + ", " + testPQRecipient,
			want:       []string{testPQRecipient},
		},
		{
			name:       "ignored family warns",
			encryption: sharedConstants.EncryptionAgePQ,
			pqRaw:      testPQRecipient,
			x25519Raw:  testX25519Recipient,
			want:       []string{testPQRecipient},
			wantWarn:   true,
		},
		{
			name:       "missing selected family",
			encryption: sharedConstants.EncryptionAgePQ,
			x25519Raw:  testX25519Recipient,
			wantErr:    true,
		},
		{
			name:       "unknown profile",
			encryption: "aes",
			pqRaw:      testPQRecipient,
			wantErr:    true,
		},
		{
			name:       "invalid recipient syntax",
			encryption: sharedConstants.EncryptionAgePQ,
			pqRaw:      "not-a-recipient",
			wantErr:    true,
		},
		{
			name:       "wrong recipient family",
			encryption: sharedConstants.EncryptionAgePQ,
			pqRaw:      testX25519Recipient,
			wantErr:    true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recipients, warnings, err := selectRecipients(selectRecipientsArgs{
				Encryption: test.encryption,
				PQRaw:      test.pqRaw,
				X25519Raw:  test.x25519Raw,
			})
			if test.wantErr {
				if err == nil {
					t.Fatal("selectRecipients() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("selectRecipients() error = %v", err)
			}
			if !slices.Equal(recipients, test.want) {
				t.Fatalf("recipients = %v, want %v", recipients, test.want)
			}
			if test.wantWarn && len(warnings) == 0 {
				t.Fatal("warnings = empty, want at least one")
			}
			if !test.wantWarn && len(warnings) != 0 {
				t.Fatalf("warnings = %v, want none", warnings)
			}
		})
	}
}

func TestValidateCompression(t *testing.T) {
	for _, compression := range []string{"gzip", "zstd", "none"} {
		t.Run(compression, func(t *testing.T) {
			if err := validateCompression(compression); err != nil {
				t.Fatalf("validateCompression() error = %v", err)
			}
		})
	}

	if err := validateCompression("lz4"); err == nil {
		t.Fatal("validateCompression() error = nil, want an error")
	}
}

func TestParseRunTimeout(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{name: "hours", raw: "6h", want: 6 * time.Hour},
		{name: "minutes", raw: "90m", want: 90 * time.Minute},
		{name: "zero", raw: "0s", wantErr: true},
		{name: "negative", raw: "-1h", wantErr: true},
		{name: "invalid", raw: "soon", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseRunTimeout(test.raw)
			if test.wantErr {
				if err == nil {
					t.Fatal("parseRunTimeout() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("parseRunTimeout() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("parseRunTimeout() = %v, want %v", got, test.want)
			}
		})
	}
}

func TestValidateLogSettings(t *testing.T) {
	for _, level := range []string{"debug", "info", "warn", "error"} {
		t.Run("level "+level, func(t *testing.T) {
			if _, err := validateLogLevel(level); err != nil {
				t.Fatalf("validateLogLevel() error = %v", err)
			}
		})
	}
	if _, err := validateLogLevel("trace"); err == nil {
		t.Fatal("validateLogLevel() error = nil, want an error")
	}

	for _, format := range []string{"json", "text"} {
		t.Run("format "+format, func(t *testing.T) {
			if _, err := validateLogFormat(format); err != nil {
				t.Fatalf("validateLogFormat() error = %v", err)
			}
		})
	}
	if _, err := validateLogFormat("xml"); err == nil {
		t.Fatal("validateLogFormat() error = nil, want an error")
	}
}

func TestBuildConfigValidatesBackupSettingsOnly(t *testing.T) {
	raw := validRawConfig()
	raw.Compression = "lz4"
	raw.IncludeGlobals = true

	cfg, err := buildConfig(buildConfigArgs{
		Raw:          raw,
		Requirements: Requirements{},
	})
	if err != nil {
		t.Fatalf("buildConfig() error = %v", err)
	}
	if cfg.Compression != "" {
		t.Fatalf("Compression = %q, want empty for recovery", cfg.Compression)
	}
	if cfg.IncludeGlobals {
		t.Fatal("IncludeGlobals = true, want false for recovery")
	}

	if _, err := buildConfig(buildConfigArgs{
		Raw:          raw,
		Requirements: backupRequirements(),
	}); err == nil {
		t.Fatal("buildConfig() error = nil, want backup compression error")
	}
}

func TestBuildConfigManifestTrust(t *testing.T) {
	raw := validRawConfig()
	raw.TrustedManifestSHA256 = strings.Repeat("a", 64)
	raw.AllowUntrustedManifest = true

	cfg, err := buildConfig(buildConfigArgs{
		Raw:          raw,
		Requirements: Requirements{},
	})
	if err != nil {
		t.Fatalf("buildConfig() error = %v", err)
	}
	if cfg.TrustedManifestSHA256 != raw.TrustedManifestSHA256 {
		t.Fatalf("TrustedManifestSHA256 = %q, want %q", cfg.TrustedManifestSHA256, raw.TrustedManifestSHA256)
	}
	if !cfg.AllowUntrustedManifest {
		t.Fatal("AllowUntrustedManifest = false, want true")
	}

	raw.TrustedManifestSHA256 = strings.Repeat("A", 64)
	if _, err := buildConfig(buildConfigArgs{
		Raw:          raw,
		Requirements: Requirements{},
	}); err != nil {
		t.Fatalf("buildConfig() rejected environment digest before CLI override: %v", err)
	}

	if _, err := buildConfig(buildConfigArgs{
		Raw:          raw,
		Requirements: backupRequirements(),
	}); err != nil {
		t.Fatalf("buildConfig() ignored backup-only trust error: %v", err)
	}
}

func TestBuildConfigRetention(t *testing.T) {
	tests := []struct {
		name         string
		requirements Requirements
		mutate       func(*rawConfig)
		want         Retention
		wantErr      bool
	}{
		{
			name:         "enabled defaults",
			requirements: Requirements{Retention: true},
			mutate: func(raw *rawConfig) {
				raw.RetentionEnabled = true
				raw.RetentionDays = 30
				raw.RetentionMinCount = 7
			},
			want: Retention{Enabled: true, Days: 30, MinCount: 7},
		},
		{
			name:         "disabled ignores limits",
			requirements: Requirements{Retention: true},
			mutate: func(raw *rawConfig) {
				raw.RetentionEnabled = false
				raw.RetentionDays = 0
				raw.RetentionMinCount = 0
			},
			want: Retention{Enabled: false},
		},
		{
			name:         "enabled accepts maximum days",
			requirements: Requirements{Retention: true},
			mutate: func(raw *rawConfig) {
				raw.RetentionEnabled = true
				raw.RetentionDays = sharedConstants.RetentionMaxDays
				raw.RetentionMinCount = 1
			},
			want: Retention{Enabled: true, Days: sharedConstants.RetentionMaxDays, MinCount: 1},
		},
		{
			name:         "enabled rejects days above maximum",
			requirements: Requirements{Retention: true},
			mutate: func(raw *rawConfig) {
				raw.RetentionEnabled = true
				raw.RetentionDays = sharedConstants.RetentionMaxDays + 1
				raw.RetentionMinCount = 1
			},
			wantErr: true,
		},
		{
			name:         "enabled requires days",
			requirements: Requirements{Retention: true},
			mutate: func(raw *rawConfig) {
				raw.RetentionEnabled = true
				raw.RetentionMinCount = 1
			},
			wantErr: true,
		},
		{
			name:         "enabled requires minimum count",
			requirements: Requirements{Retention: true},
			mutate: func(raw *rawConfig) {
				raw.RetentionEnabled = true
				raw.RetentionDays = 1
			},
			wantErr: true,
		},
		{
			name:         "requirements skip validation",
			requirements: Requirements{},
			mutate: func(raw *rawConfig) {
				raw.RetentionEnabled = true
				raw.RetentionDays = -1
				raw.RetentionMinCount = -1
			},
			want: Retention{},
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := validRawConfig()
			test.mutate(&raw)
			cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: test.requirements})
			if test.wantErr {
				if err == nil {
					t.Fatal("buildConfig() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("buildConfig() error = %v", err)
			}
			if cfg.Retention != test.want {
				t.Fatalf("Retention = %+v, want %+v", cfg.Retention, test.want)
			}
		})
	}
}

func TestBuildConfigNormalizesPrefixes(t *testing.T) {
	tests := []struct {
		name        string
		targets     string
		wantPrimary string
		wantReplica string
		wantErr     bool
	}{
		{
			name: "repeated and dot segments",
			targets: `{"version":1,"targets":[
				{"name":"primary","role":"primary","provider":"s3","bucket":"backups","region":"us-east-1","prefix":" prod//app/ ","access_key_id":"access","secret_access_key":"secret"},
				{"name":"replica","role":"replica","provider":"s3","bucket":"replica","region":"us-east-1","prefix":"replica/./app","access_key_id":"access","secret_access_key":"secret"}
			]}`,
			wantPrimary: "prod/app",
			wantReplica: "replica/app",
		},
		{
			name: "parent segment is rejected",
			targets: `{"version":1,"targets":[
				{"name":"primary","role":"primary","provider":"s3","bucket":"backups","region":"us-east-1","prefix":"prod/../app","access_key_id":"access","secret_access_key":"secret"}
			]}`,
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := validRawConfig()
			raw.StorageTargetsRaw = test.targets
			cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: Requirements{}})
			if test.wantErr {
				if err == nil {
					t.Fatal("buildConfig() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("buildConfig() error = %v", err)
			}
			if cfg.Primary.Prefix != test.wantPrimary {
				t.Fatalf("primary prefix = %q, want %q", cfg.Primary.Prefix, test.wantPrimary)
			}
			if len(cfg.Replicas) != 1 || cfg.Replicas[0].Prefix != test.wantReplica {
				t.Fatalf("replicas = %+v, want prefix %q", cfg.Replicas, test.wantReplica)
			}
		})
	}
}
