package config

import (
	"os"
	"path/filepath"
	"runtime"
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

const gcsTargetsJSON = `{"version":1,"targets":[{"name":"gcs","role":"primary","provider":"gcs","bucket":"backups","credentials_adc":true}]}`

const testSFTPHostKey = `ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAILp4fqiiDOfSSyKMr1soPLX0K/2O2GFv2gSnMBKoRT4E sftp-config-test`

const testSFTPHostCertificate = `ssh-ed25519-cert-v01@openssh.com AAAAIHNzaC1lZDI1NTE5LWNlcnQtdjAxQG9wZW5zc2guY29tAAAAIEnuOf7WJVwdtnQB/Wn+WTRPvOWs80q3dpK3ai2jDBWRAAAAILp4fqiiDOfSSyKMr1soPLX0K/2O2GFv2gSnMBKoRT4EAAAAAAAAAAAAAAACAAAACXNmdHAtdGVzdAAAAA0AAAAJbG9jYWxob3N0AAAAAGscIUgAAAAAaxwvrQAAAAAAAAAAAAAAAAAAADMAAAALc3NoLWVkMjU1MTkAAAAgfEnMzZxpvalX+JdUHo2Ec13zdQkQ+8fmWQhp+CvqIc8AAABTAAAAC3NzaC1lZDI1NTE5AAAAQJXR6ATGuC2ga5s4tr8eBFy+zp+j73lvzGGW71S1hVR9gMuV6TJpNWTDJPxgCpNYaZcnRr9zo5CEQmCm7EaWZwU= sftp-config-test`

var (
	testMLKEM768X25519Recipient    = mustMLKEM768X25519Recipient()
	testMLKEM768X25519RecipientTwo = mustMLKEM768X25519Recipient()
	testX25519Recipient            = mustX25519Recipient()
	testX25519Recipient2           = mustX25519Recipient()
)

func validRawConfig() rawConfig {
	return rawConfig{
		Environment:              "test",
		DatabaseURL:              "postgres://user:password@localhost:5432/app?sslmode=require",
		StorageTargetsRaw:        validTargetsJSON,
		Encryption:               "ml-kem-768-x25519",
		MLKEM768X25519Recipients: testMLKEM768X25519Recipient,
		Compression:              "gzip",
		RunTimeout:               "6h",
		LogLevel:                 "info",
		LogFormat:                "json",
	}
}

func mustMLKEM768X25519Recipient() string {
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

		if cfg.Primary.Name() != "primary" {
			t.Fatalf("Primary.Name() = %q, want primary", cfg.Primary.Name())
		}
		if cfg.Encryption != "ml-kem-768-x25519" {
			t.Fatalf("Encryption = %q, want ml-kem-768-x25519", cfg.Encryption)
		}
		if !slices.Equal(cfg.Recipients, []string{testMLKEM768X25519Recipient}) {
			t.Fatalf("Recipients = %v, want [%s]", cfg.Recipients, testMLKEM768X25519Recipient)
		}
		if cfg.RunTimeout != 6*time.Hour {
			t.Fatalf("RunTimeout = %v, want 6h", cfg.RunTimeout)
		}
	})

	t.Run("rejects an insecure storage endpoint by default", func(t *testing.T) {
		raw := validRawConfig()
		raw.StorageTargetsRaw = strings.Replace(
			validTargetsJSON,
			`"bucket":"backups"`,
			`"bucket":"backups","endpoint":"http://s3.example"`,
			1,
		)

		if _, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: backupRequirements()}); err == nil {
			t.Fatal("buildConfig() error = nil, want an error")
		}
	})

	t.Run("allows an insecure storage endpoint with opt-in", func(t *testing.T) {
		raw := validRawConfig()
		raw.AllowInsecureTransport = true
		raw.StorageTargetsRaw = strings.Replace(
			validTargetsJSON,
			`"bucket":"backups"`,
			`"bucket":"backups","endpoint":"http://s3.example"`,
			1,
		)

		cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: backupRequirements()})
		if err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
		if !cfg.AllowInsecureTransport {
			t.Fatal("AllowInsecureTransport = false, want true")
		}
		if len(cfg.Warnings) != 1 || !strings.Contains(cfg.Warnings[0], "ALLOW_INSECURE_TRANSPORT") {
			t.Fatalf("Warnings = %v, want an ALLOW_INSECURE_TRANSPORT warning", cfg.Warnings)
		}
	})

	t.Run("non-selected recipient family produces a warning", func(t *testing.T) {
		raw := validRawConfig()
		raw.X25519Recipients = testX25519Recipient

		cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: backupRequirements()})
		if err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
		if len(cfg.Warnings) != 1 {
			t.Fatalf("len(Warnings) = %d, want 1", len(cfg.Warnings))
		}
		if !strings.HasPrefix(cfg.Warnings[0], "X25519_RECIPIENTS") {
			t.Fatalf("warning = %q, want X25519_RECIPIENTS", cfg.Warnings[0])
		}
	})

	t.Run("rejects the GCS emulator outside the test environment", func(t *testing.T) {
		t.Setenv("STORAGE_EMULATOR_HOST", "http://127.0.0.1:4443")
		raw := validRawConfig()
		raw.Environment = "production"
		raw.StorageTargetsRaw = gcsTargetsJSON

		_, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: backupRequirements()})
		if err == nil {
			t.Fatal("buildConfig() error = nil, want an error")
		}
		if !strings.Contains(err.Error(), "STORAGE_EMULATOR_HOST") {
			t.Fatalf("buildConfig() error = %q, want STORAGE_EMULATOR_HOST", err)
		}
	})

	t.Run("allows the GCS emulator in the test environment", func(t *testing.T) {
		t.Setenv("STORAGE_EMULATOR_HOST", "http://127.0.0.1:4443")
		raw := validRawConfig()
		raw.StorageTargetsRaw = gcsTargetsJSON

		if _, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: backupRequirements()}); err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
	})
}

func TestBuildConfigIdentity(t *testing.T) {
	hybridIdentity, err := agecrypto.GenerateHybridIdentity()
	if err != nil {
		t.Fatalf("generating hybrid identity: %v", err)
	}

	t.Run("loads the selected identity", func(t *testing.T) {
		raw := validRawConfig()
		raw.MLKEM768X25519IdentityFile = writeIdentityFile(t, hybridIdentity.String())

		cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: Requirements{Identity: true}})
		if err != nil {
			t.Fatalf("buildConfig() error = %v", err)
		}
		if cfg.IdentityFile != raw.MLKEM768X25519IdentityFile {
			t.Fatalf("IdentityFile = %q, want %q", cfg.IdentityFile, raw.MLKEM768X25519IdentityFile)
		}
	})

	t.Run("requires an identity", func(t *testing.T) {
		if _, err := buildConfig(buildConfigArgs{Raw: validRawConfig(), Requirements: Requirements{Identity: true}}); err == nil {
			t.Fatal("buildConfig() error = nil, want an error")
		}
	})

	t.Run("ignores identity settings when not required", func(t *testing.T) {
		raw := validRawConfig()
		raw.MLKEM768X25519IdentityFile = filepath.Join(t.TempDir(), "missing")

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
		raw.MLKEM768X25519IdentityFile = writeIdentityFile(t, hybridIdentity.String())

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
		raw.RestoreDatabaseURL = "postgres://user:password@restore-host:5432/restored?sslmode=require"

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

	t.Run("rejects an equivalent source database", func(t *testing.T) {
		raw := validRawConfig()
		raw.DatabaseURL = "postgres://user:pass@LOCALHOST:5432/app?sslmode=require"
		raw.RestoreDatabaseURL = "postgres://other:other@localhost/app/?sslmode=require"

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

func TestApplyOverrides(t *testing.T) {
	encryption := "x25519"
	compression := "zstd"
	allowInsecure := true
	includeGlobals := true
	runTimeout := "90m"
	retentionEnabled := false
	retentionDays := 14
	retentionMinCount := 3
	retentionDryRun := true
	raw := validRawConfig()

	applyOverrides(applyOverridesArgs{
		Raw: &raw,
		Overrides: Overrides{
			Encryption:             &encryption,
			Compression:            &compression,
			AllowInsecureTransport: &allowInsecure,
			IncludeGlobals:         &includeGlobals,
			RunTimeout:             &runTimeout,
			Retention: RetentionOverrides{
				Enabled:  &retentionEnabled,
				Days:     &retentionDays,
				MinCount: &retentionMinCount,
				DryRun:   &retentionDryRun,
			},
		},
	})

	if raw.Encryption != encryption {
		t.Fatalf("Encryption = %q, want %q", raw.Encryption, encryption)
	}
	if raw.Compression != compression {
		t.Fatalf("Compression = %q, want %q", raw.Compression, compression)
	}
	if !raw.AllowInsecureTransport {
		t.Fatal("AllowInsecureTransport = false, want true")
	}
	if !raw.IncludeGlobals {
		t.Fatal("IncludeGlobals = false, want true")
	}
	if raw.RunTimeout != runTimeout {
		t.Fatalf("RunTimeout = %q, want %q", raw.RunTimeout, runTimeout)
	}
	if raw.RetentionEnabled {
		t.Fatal("RetentionEnabled = true, want false")
	}
	if raw.RetentionDays != retentionDays {
		t.Fatalf("RetentionDays = %d, want %d", raw.RetentionDays, retentionDays)
	}
	if raw.RetentionMinCount != retentionMinCount {
		t.Fatalf("RetentionMinCount = %d, want %d", raw.RetentionMinCount, retentionMinCount)
	}
	if !raw.RetentionDryRun {
		t.Fatal("RetentionDryRun = false, want true")
	}
}

func TestValidateDatabaseURL(t *testing.T) {
	tests := []struct {
		name          string
		raw           string
		allowInsecure bool
		wantErr       bool
	}{
		{name: "postgres scheme with require", raw: "postgres://user:pass@localhost:5432/app?sslmode=require"},
		{name: "postgresql scheme with verify-full", raw: "postgresql://user:pass@localhost/app?sslmode=verify-full"},
		{name: "missing scheme", raw: "localhost:5432/app", wantErr: true},
		{name: "unsupported scheme", raw: "mysql://user:pass@localhost/app?sslmode=require", wantErr: true},
		{name: "missing host", raw: "postgres:///app?sslmode=require", wantErr: true},
		{name: "missing database", raw: "postgres://user:pass@localhost?sslmode=require", wantErr: true},
		{name: "missing sslmode", raw: "postgres://user:pass@localhost:5432/app", wantErr: true},
		{name: "insecure sslmode", raw: "postgres://user:pass@localhost:5432/app?sslmode=disable", wantErr: true},
		{name: "unsupported sslmode", raw: "postgres://user:pass@localhost:5432/app?sslmode=bogus", wantErr: true},
		{name: "insecure sslmode allowed", raw: "postgres://user:pass@localhost:5432/app?sslmode=disable", allowInsecure: true},
		{name: "missing sslmode allowed", raw: "postgres://user:pass@localhost:5432/app", allowInsecure: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateDatabaseURL(validateDatabaseURLArgs{
				Setting:                "DATABASE_URL",
				Raw:                    test.raw,
				AllowInsecureTransport: test.allowInsecure,
			})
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
		{
			name: "gcs with adc",
			raw: `{
				"version": 1,
				"targets": [
					{
						"name": "gcs",
						"role": "primary",
						"provider": "gcs",
						"bucket": "backups",
						"credentials_adc": true
					}
				]
			}`,
		},
		{
			name: "gcs with inline credentials",
			raw: `{
				"version": 1,
				"targets": [
					{
						"name": "gcs",
						"role": "primary",
						"provider": "gcs",
						"bucket": "backups",
						"credentials_json": "{\"type\":\"service_account\",\"project_id\":\"project\",\"client_email\":\"backup@project.iam.gserviceaccount.com\",\"private_key\":\"key\"}"
					}
				]
			}`,
		},
		{
			name: "gcs rejects s3 fields",
			raw: `{
				"version": 1,
				"targets": [
					{
						"name": "gcs",
						"role": "primary",
						"provider": "gcs",
						"bucket": "backups",
						"region": "us-east-1",
						"credentials_adc": true
					}
				]
			}`,
			wantErr: true,
		},
		{
			name: "azure with shared key",
			raw: `{
				"version": 1,
				"targets": [
					{
						"name": "azure",
						"role": "primary",
						"provider": "azure",
						"account_name": "backups",
						"container": "backups",
						"account_key": "dGVzdC1hY2NvdW50LWtleQ=="
					}
				]
			}`,
		},
		{
			name: "azure rejects s3 fields",
			raw: `{
				"version": 1,
				"targets": [
					{
						"name": "azure",
						"role": "primary",
						"provider": "azure",
						"account_name": "backups",
						"container": "backups",
						"account_key": "dGVzdC1hY2NvdW50LWtleQ==",
						"region": "us-east-1"
					}
				]
			}`,
			wantErr: true,
		},
		{
			name: "sftp with password and host key",
			raw: `{
				"version": 1,
				"targets": [
					{
						"name": "sftp",
						"role": "primary",
						"provider": "sftp",
						"host": "backup.example.com",
						"port": 2222,
						"user": "backup",
						"password": "secret",
						"host_key": "` + testSFTPHostKey + `"
					}
				]
			}`,
		},
		{
			name: "sftp with private key file and known hosts",
			raw: `{
				"version": 1,
				"targets": [
					{
						"name": "sftp",
						"role": "primary",
						"provider": "sftp",
						"host": "backup.example.com",
						"user": "backup",
						"base_path": "/srv/backups",
						"private_key_file": "/run/secrets/sftp_key",
						"known_hosts": "/run/secrets/known_hosts"
					}
				]
			}`,
		},
		{
			name: "sftp rejects s3 fields",
			raw: `{
				"version": 1,
				"targets": [
					{
						"name": "sftp",
						"role": "primary",
						"provider": "sftp",
						"host": "backup.example.com",
						"user": "backup",
						"password": "secret",
						"host_key": "` + testSFTPHostKey + `",
						"region": "us-east-1"
					}
				]
			}`,
			wantErr: true,
		},
		{
			name: "s3 rejects gcs fields",
			raw: `{
				"version": 1,
				"targets": [
					{
						"name": "primary",
						"role": "primary",
						"provider": "s3",
						"bucket": "backups",
						"region": "us-east-1",
						"access_key_id": "access",
						"secret_access_key": "secret",
						"credentials_adc": true
					}
				]
			}`,
			wantErr: true,
		},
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
	primary := &S3Target{
		TargetMeta: TargetMeta{
			TargetName:     "primary",
			TargetRole:     sharedConstants.StorageRolePrimary,
			TargetProvider: StorageProviderS3,
		},
		Bucket:          "backups",
		Region:          "us-east-1",
		AccessKeyID:     "access",
		SecretAccessKey: "secret",
	}
	type replicaTargetArgs struct {
		Name   string
		Bucket string
		Prefix string
	}

	replica := func(args replicaTargetArgs) *S3Target {
		return &S3Target{
			TargetMeta: TargetMeta{
				TargetName:     args.Name,
				TargetRole:     sharedConstants.StorageRoleReplica,
				TargetProvider: StorageProviderS3,
				TargetPrefix:   args.Prefix,
			},
			Bucket:          args.Bucket,
			Region:          "us-east-1",
			AccessKeyID:     "access",
			SecretAccessKey: "secret",
		}
	}

	type s3TargetArgs struct {
		Name     string
		Role     sharedConstants.StorageRole
		Bucket   string
		Region   string
		Endpoint string
		Prefix   string
	}

	s3Target := func(args s3TargetArgs) *S3Target {
		return &S3Target{
			TargetMeta: TargetMeta{
				TargetName:     args.Name,
				TargetRole:     args.Role,
				TargetProvider: StorageProviderS3,
				TargetPrefix:   args.Prefix,
			},
			Bucket:          args.Bucket,
			Region:          args.Region,
			EndpointURL:     args.Endpoint,
			AccessKeyID:     "access",
			SecretAccessKey: "secret",
		}
	}
	gcsReplica := &GCSTarget{
		TargetMeta: TargetMeta{
			TargetName:     "gcs-replica",
			TargetRole:     sharedConstants.StorageRoleReplica,
			TargetProvider: StorageProviderGCS,
		},
		Bucket:         "backups",
		CredentialsADC: true,
	}
	type azureTargetArgs struct {
		Name        string
		Role        sharedConstants.StorageRole
		AccountName string
		Container   string
		AccountKey  string
		SASToken    string
		DefaultCred bool
	}

	azureTarget := func(args azureTargetArgs) *AzureTarget {
		return &AzureTarget{
			TargetMeta: TargetMeta{
				TargetName:     args.Name,
				TargetRole:     args.Role,
				TargetProvider: StorageProviderAzure,
			},
			AccountName:       args.AccountName,
			Container:         args.Container,
			AccountKey:        args.AccountKey,
			SASToken:          args.SASToken,
			DefaultCredential: args.DefaultCred,
		}
	}

	type sftpTargetArgs struct {
		Name       string
		Role       sharedConstants.StorageRole
		Host       string
		Port       int
		User       string
		BasePath   string
		Password   string
		PrivateKey string
		Passphrase string
		KnownHosts string
		HostKey    string
	}

	sftpTarget := func(args sftpTargetArgs) *SFTPTarget {
		return &SFTPTarget{
			TargetMeta: TargetMeta{
				TargetName:     args.Name,
				TargetRole:     args.Role,
				TargetProvider: StorageProviderSFTP,
			},
			Host:                 args.Host,
			Port:                 args.Port,
			User:                 args.User,
			BasePath:             args.BasePath,
			Password:             args.Password,
			PrivateKey:           args.PrivateKey,
			PrivateKeyPassphrase: args.Passphrase,
			KnownHosts:           args.KnownHosts,
			HostKey:              args.HostKey,
		}
	}

	tests := []struct {
		name         string
		targets      []StorageTarget
		wantReplicas int
		wantErr      bool
	}{
		{
			name: "one primary",
			targets: []StorageTarget{
				primary,
			},
		},
		{
			name: "one replica",
			targets: []StorageTarget{
				primary,
				replica(replicaTargetArgs{
					Name:   "replica",
					Bucket: "b",
					Prefix: "",
				}),
			},
			wantReplicas: 1,
		},
		{
			name: "two replicas",
			targets: []StorageTarget{
				primary,
				replica(replicaTargetArgs{
					Name:   "replica-a",
					Bucket: "b",
					Prefix: "",
				}),
				replica(replicaTargetArgs{
					Name:   "replica-b",
					Bucket: "b2",
					Prefix: "",
				}),
			},
			wantReplicas: 2,
		},
		{
			name: "gcs replica shares primary bucket",
			targets: []StorageTarget{
				primary,
				gcsReplica,
			},
			wantReplicas: 1,
		},
		{
			name: "same destination as primary",
			targets: []StorageTarget{
				primary,
				replica(replicaTargetArgs{
					Name:   "replica",
					Bucket: "backups",
					Prefix: "",
				}),
			},
			wantErr: true,
		},
		{
			name: "same normalized destination",
			targets: []StorageTarget{
				s3Target(s3TargetArgs{
					Name:     "primary",
					Role:     sharedConstants.StorageRolePrimary,
					Bucket:   "backups",
					Region:   "us-east-1",
					Endpoint: "https://s3.example/",
					Prefix:   "/prod/app/",
				}),
				s3Target(s3TargetArgs{
					Name:     "replica",
					Role:     sharedConstants.StorageRoleReplica,
					Bucket:   "backups",
					Region:   "r",
					Endpoint: "https://s3.example",
					Prefix:   "prod/app",
				}),
			},
			wantErr: true,
		},
		{
			name: "same bucket different prefix",
			targets: []StorageTarget{
				s3Target(s3TargetArgs{
					Name:     "primary",
					Role:     sharedConstants.StorageRolePrimary,
					Bucket:   "backups",
					Region:   "us-east-1",
					Endpoint: "",
					Prefix:   "prod-a",
				}),
				replica(replicaTargetArgs{
					Name:   "replica",
					Bucket: "backups",
					Prefix: "prod-b",
				}),
			},
			wantReplicas: 1,
		},
		{
			name: "duplicate name",
			targets: []StorageTarget{
				primary,
				primary,
			},
			wantErr: true,
		},
		{
			name: "two primaries",
			targets: []StorageTarget{
				s3Target(s3TargetArgs{
					Name:     "primary-a",
					Role:     sharedConstants.StorageRolePrimary,
					Bucket:   "backups-a",
					Region:   "us-east-1",
					Endpoint: "",
					Prefix:   "",
				}),
				s3Target(s3TargetArgs{
					Name:     "primary-b",
					Role:     sharedConstants.StorageRolePrimary,
					Bucket:   "backups-b",
					Region:   "us-east-1",
					Endpoint: "",
					Prefix:   "",
				}),
			},
			wantErr: true,
		},
		{
			name: "no primary",
			targets: []StorageTarget{
				replica(replicaTargetArgs{
					Name:   "replica",
					Bucket: "b",
					Prefix: "",
				}),
			},
			wantErr: true,
		},
		{
			name: "invalid role",
			targets: []StorageTarget{
				s3Target(s3TargetArgs{
					Name:     "other",
					Role:     "other",
					Bucket:   "b",
					Region:   "r",
					Endpoint: "",
					Prefix:   "",
				}),
			},
			wantErr: true,
		},
		{
			name: "unsupported provider",
			targets: []StorageTarget{
				&S3Target{
					TargetMeta: TargetMeta{
						TargetName:     "primary",
						TargetRole:     sharedConstants.StorageRolePrimary,
						TargetProvider: "other",
					},
					Bucket: "b",
				},
			},
			wantErr: true,
		},
		{
			name: "missing bucket",
			targets: []StorageTarget{
				s3Target(s3TargetArgs{
					Name:     "primary",
					Role:     sharedConstants.StorageRolePrimary,
					Bucket:   "",
					Region:   "r",
					Endpoint: "",
					Prefix:   "",
				}),
			},
			wantErr: true,
		},
		{
			name: "invalid endpoint",
			targets: []StorageTarget{
				s3Target(s3TargetArgs{
					Name:     "primary",
					Role:     sharedConstants.StorageRolePrimary,
					Bucket:   "b",
					Region:   "r",
					Endpoint: "http://",
					Prefix:   "",
				}),
			},
			wantErr: true,
		},
		{
			name: "prefix escapes namespace",
			targets: []StorageTarget{
				s3Target(s3TargetArgs{
					Name:     "primary",
					Role:     sharedConstants.StorageRolePrimary,
					Bucket:   "b",
					Region:   "r",
					Endpoint: "",
					Prefix:   "prod/../other",
				}),
			},
			wantErr: true,
		},
		{
			name: "gcs missing credentials",
			targets: []StorageTarget{
				&GCSTarget{
					TargetMeta: TargetMeta{
						TargetName:     "gcs",
						TargetRole:     sharedConstants.StorageRolePrimary,
						TargetProvider: StorageProviderGCS,
					},
					Bucket: "b",
				},
			},
			wantErr: true,
		},
		{
			name: "gcs with adc",
			targets: []StorageTarget{
				&GCSTarget{
					TargetMeta: TargetMeta{
						TargetName:     "gcs",
						TargetRole:     sharedConstants.StorageRolePrimary,
						TargetProvider: StorageProviderGCS,
					},
					Bucket:         "b",
					CredentialsADC: true,
				},
			},
		},
		{
			name: "gcs with inline credentials",
			targets: []StorageTarget{
				&GCSTarget{
					TargetMeta: TargetMeta{
						TargetName:     "gcs",
						TargetRole:     sharedConstants.StorageRolePrimary,
						TargetProvider: StorageProviderGCS,
					},
					Bucket:          "b",
					CredentialsJSON: `{"type":"service_account","project_id":"project","client_email":"backup@project.iam.gserviceaccount.com","private_key":"key"}`,
				},
			},
		},
		{
			name: "gcs with two credential modes",
			targets: []StorageTarget{
				&GCSTarget{
					TargetMeta: TargetMeta{
						TargetName:     "gcs",
						TargetRole:     sharedConstants.StorageRolePrimary,
						TargetProvider: StorageProviderGCS,
					},
					Bucket:          "b",
					CredentialsADC:  true,
					CredentialsJSON: `{"type":"service_account","project_id":"project","client_email":"backup@project.iam.gserviceaccount.com","private_key":"key"}`,
				},
			},
			wantErr: true,
		},
		{
			name: "gcs with incomplete inline credentials",
			targets: []StorageTarget{
				&GCSTarget{
					TargetMeta: TargetMeta{
						TargetName:     "gcs",
						TargetRole:     sharedConstants.StorageRolePrimary,
						TargetProvider: StorageProviderGCS,
					},
					Bucket:          "b",
					CredentialsJSON: `{"type":"service_account","project_id":"project"}`,
				},
			},
			wantErr: true,
		},
		{
			name: "azure with shared key",
			targets: []StorageTarget{
				azureTarget(azureTargetArgs{
					Name:        "azure",
					Role:        sharedConstants.StorageRolePrimary,
					AccountName: "backups",
					Container:   "backups",
					AccountKey:  "dGVzdC1hY2NvdW50LWtleQ==",
				}),
			},
		},
		{
			name: "azure with sas token",
			targets: []StorageTarget{
				azureTarget(azureTargetArgs{
					Name:        "azure",
					Role:        sharedConstants.StorageRolePrimary,
					AccountName: "backups",
					Container:   "backups",
					SASToken:    "?sv=2026-02-06&ss=b&srt=sco&sp=rw",
				}),
			},
		},
		{
			name: "azure with default credential",
			targets: []StorageTarget{
				azureTarget(azureTargetArgs{
					Name:        "azure",
					Role:        sharedConstants.StorageRolePrimary,
					AccountName: "backups",
					Container:   "backups",
					DefaultCred: true,
				}),
			},
		},
		{
			name: "azure with two credential modes",
			targets: []StorageTarget{
				azureTarget(azureTargetArgs{
					Name:        "azure",
					Role:        sharedConstants.StorageRolePrimary,
					AccountName: "backups",
					Container:   "backups",
					AccountKey:  "dGVzdC1hY2NvdW50LWtleQ==",
					DefaultCred: true,
				}),
			},
			wantErr: true,
		},
		{
			name: "azure with invalid account key",
			targets: []StorageTarget{
				azureTarget(azureTargetArgs{
					Name:        "azure",
					Role:        sharedConstants.StorageRolePrimary,
					AccountName: "backups",
					Container:   "backups",
					AccountKey:  "not base64!",
				}),
			},
			wantErr: true,
		},
		{
			name: "azure with invalid account name",
			targets: []StorageTarget{
				azureTarget(azureTargetArgs{
					Name:        "azure",
					Role:        sharedConstants.StorageRolePrimary,
					AccountName: "Backups",
					Container:   "backups",
					AccountKey:  "dGVzdC1hY2NvdW50LWtleQ==",
				}),
			},
			wantErr: true,
		},
		{
			name: "azure with invalid container name",
			targets: []StorageTarget{
				azureTarget(azureTargetArgs{
					Name:        "azure",
					Role:        sharedConstants.StorageRolePrimary,
					AccountName: "backups",
					Container:   "backups--prod",
					AccountKey:  "dGVzdC1hY2NvdW50LWtleQ==",
				}),
			},
			wantErr: true,
		},
		{
			name: "same azure container in different accounts",
			targets: []StorageTarget{
				azureTarget(azureTargetArgs{
					Name:        "azure-primary",
					Role:        sharedConstants.StorageRolePrimary,
					AccountName: "accounta",
					Container:   "backups",
					AccountKey:  "dGVzdC1hY2NvdW50LWtleQ==",
				}),
				azureTarget(azureTargetArgs{
					Name:        "azure-replica",
					Role:        sharedConstants.StorageRoleReplica,
					AccountName: "accountb",
					Container:   "backups",
					AccountKey:  "dGVzdC1hY2NvdW50LWtleQ==",
				}),
			},
			wantReplicas: 1,
		},
		{
			name: "same azure container in same account",
			targets: []StorageTarget{
				azureTarget(azureTargetArgs{
					Name:        "azure-primary",
					Role:        sharedConstants.StorageRolePrimary,
					AccountName: "backups",
					Container:   "backups",
					AccountKey:  "dGVzdC1hY2NvdW50LWtleQ==",
				}),
				azureTarget(azureTargetArgs{
					Name:        "azure-replica",
					Role:        sharedConstants.StorageRoleReplica,
					AccountName: "backups",
					Container:   "backups",
					AccountKey:  "dGVzdC1hY2NvdW50LWtleQ==",
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp with password and host key",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:     "sftp",
					Role:     sharedConstants.StorageRolePrimary,
					Host:     "backup.example.com",
					User:     "backup",
					Password: "secret",
					HostKey:  testSFTPHostKey,
				}),
			},
		},
		{
			name: "sftp with inline private key",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:       "sftp",
					Role:       sharedConstants.StorageRolePrimary,
					Host:       "backup.example.com",
					Port:       2222,
					User:       "backup",
					BasePath:   "/srv/backups",
					PrivateKey: "key",
					HostKey:    testSFTPHostKey,
				}),
			},
		},
		{
			name: "same sftp host with different users",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:     "sftp-primary",
					Role:     sharedConstants.StorageRolePrimary,
					Host:     "backup.example.com",
					User:     "primary",
					Password: "secret",
					HostKey:  testSFTPHostKey,
				}),
				sftpTarget(sftpTargetArgs{
					Name:     "sftp-replica",
					Role:     sharedConstants.StorageRoleReplica,
					Host:     "backup.example.com",
					User:     "replica",
					Password: "secret",
					HostKey:  testSFTPHostKey,
				}),
			},
			wantReplicas: 1,
		},
		{
			name: "same sftp destination",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:     "sftp-primary",
					Role:     sharedConstants.StorageRolePrimary,
					Host:     "backup.example.com",
					User:     "backup",
					Password: "secret",
					HostKey:  testSFTPHostKey,
				}),
				sftpTarget(sftpTargetArgs{
					Name:     "sftp-replica",
					Role:     sharedConstants.StorageRoleReplica,
					Host:     "backup.example.com",
					User:     "backup",
					Password: "secret",
					HostKey:  testSFTPHostKey,
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp with two auth modes",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:       "sftp",
					Role:       sharedConstants.StorageRolePrimary,
					Host:       "backup.example.com",
					User:       "backup",
					Password:   "secret",
					PrivateKey: "key",
					HostKey:    testSFTPHostKey,
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp without auth",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:    "sftp",
					Role:    sharedConstants.StorageRolePrimary,
					Host:    "backup.example.com",
					User:    "backup",
					HostKey: testSFTPHostKey,
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp passphrase with password",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:       "sftp",
					Role:       sharedConstants.StorageRolePrimary,
					Host:       "backup.example.com",
					User:       "backup",
					Password:   "secret",
					Passphrase: "passphrase",
					HostKey:    testSFTPHostKey,
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp without host key",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:     "sftp",
					Role:     sharedConstants.StorageRolePrimary,
					Host:     "backup.example.com",
					User:     "backup",
					Password: "secret",
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp with two host key modes",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:       "sftp",
					Role:       sharedConstants.StorageRolePrimary,
					Host:       "backup.example.com",
					User:       "backup",
					Password:   "secret",
					KnownHosts: "known_hosts",
					HostKey:    testSFTPHostKey,
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp with invalid host",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:     "sftp",
					Role:     sharedConstants.StorageRolePrimary,
					Host:     "sftp://backup.example.com",
					User:     "backup",
					Password: "secret",
					HostKey:  testSFTPHostKey,
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp with invalid port",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:     "sftp",
					Role:     sharedConstants.StorageRolePrimary,
					Host:     "backup.example.com",
					Port:     70000,
					User:     "backup",
					Password: "secret",
					HostKey:  testSFTPHostKey,
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp with invalid user",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:     "sftp",
					Role:     sharedConstants.StorageRolePrimary,
					Host:     "backup.example.com",
					User:     "backup@example.com",
					Password: "secret",
					HostKey:  testSFTPHostKey,
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp with invalid base path",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:     "sftp",
					Role:     sharedConstants.StorageRolePrimary,
					Host:     "backup.example.com",
					User:     "backup",
					BasePath: "../escape",
					Password: "secret",
					HostKey:  testSFTPHostKey,
				}),
			},
			wantErr: true,
		},
		{
			name: "sftp with host certificate",
			targets: []StorageTarget{
				sftpTarget(sftpTargetArgs{
					Name:     "sftp",
					Role:     sharedConstants.StorageRolePrimary,
					Host:     "backup.example.com",
					User:     "backup",
					Password: "secret",
					HostKey:  testSFTPHostCertificate,
				}),
			},
			wantErr: true,
		},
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

func TestValidateCredentialsFile(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission checks are not enforced on Windows")
	}

	const validDocument = `{"type":"service_account","project_id":"project","client_email":"backup@project.iam.gserviceaccount.com","private_key":"key"}`

	tests := []struct {
		name       string
		mode       os.FileMode
		document   string
		wantWarn   bool
		wantErr    bool
		wantNoFile bool
	}{
		{
			name:     "owner only",
			mode:     0o600,
			document: validDocument,
		},
		{
			name:     "owner read only",
			mode:     0o400,
			document: validDocument,
		},
		{
			name:     "group and other readable",
			mode:     0o644,
			document: validDocument,
			wantWarn: true,
		},
		{
			name:     "group writable",
			mode:     0o620,
			document: validDocument,
			wantErr:  true,
		},
		{
			name:     "invalid JSON",
			mode:     0o600,
			document: `{`,
			wantErr:  true,
		},
		{
			name:       "missing file",
			mode:       0o600,
			wantErr:    true,
			wantNoFile: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "credentials.json")
			if !test.wantNoFile {
				if err := os.WriteFile(path, []byte(test.document), test.mode); err != nil {
					t.Fatalf("write credentials file: %v", err)
				}
				if err := os.Chmod(path, test.mode); err != nil {
					t.Fatalf("set credentials mode: %v", err)
				}
			}

			warnings, err := validateCredentialsFile(path)
			if test.wantErr {
				if err == nil {
					t.Fatal("validateCredentialsFile() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("validateCredentialsFile() error = %v", err)
			}
			if test.wantWarn && len(warnings) == 0 {
				t.Fatal("validateCredentialsFile() warnings = nil, want a warning")
			}
			if !test.wantWarn && len(warnings) != 0 {
				t.Fatalf("validateCredentialsFile() warnings = %v, want none", warnings)
			}
		})
	}
}

func TestValidateSFTPFiles(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX permission checks are not enforced on Windows")
	}

	tests := []struct {
		name         string
		privateMode  os.FileMode
		knownMode    os.FileMode
		wantWarn     bool
		wantErr      bool
		missingKey   bool
		missingHosts bool
	}{
		{
			name:        "owner only",
			privateMode: 0o600,
			knownMode:   0o600,
		},
		{
			name:        "private key group readable",
			privateMode: 0o640,
			knownMode:   0o600,
			wantWarn:    true,
		},
		{
			name:        "private key group writable",
			privateMode: 0o620,
			knownMode:   0o600,
			wantErr:     true,
		},
		{
			name:        "missing private key",
			privateMode: 0o600,
			knownMode:   0o600,
			wantErr:     true,
			missingKey:  true,
		},
		{
			name:         "missing known hosts",
			privateMode:  0o600,
			knownMode:    0o600,
			wantErr:      true,
			missingHosts: true,
		},
		{
			name:        "known hosts group writable",
			privateMode: 0o600,
			knownMode:   0o620,
			wantErr:     true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			dir := t.TempDir()
			privateKeyPath := filepath.Join(dir, "id_ed25519")
			knownHostsPath := filepath.Join(dir, "known_hosts")
			if !test.missingKey {
				if err := os.WriteFile(privateKeyPath, []byte("key"), test.privateMode); err != nil {
					t.Fatalf("write private key: %v", err)
				}
				if err := os.Chmod(privateKeyPath, test.privateMode); err != nil {
					t.Fatalf("set private key mode: %v", err)
				}
			}
			if !test.missingHosts {
				if err := os.WriteFile(knownHostsPath, []byte("host ssh-ed25519 AAAA"), test.knownMode); err != nil {
					t.Fatalf("write known hosts: %v", err)
				}
				if err := os.Chmod(knownHostsPath, test.knownMode); err != nil {
					t.Fatalf("set known hosts mode: %v", err)
				}
			}

			target := &SFTPTarget{
				TargetMeta: TargetMeta{
					TargetName:     "sftp",
					TargetRole:     sharedConstants.StorageRolePrimary,
					TargetProvider: StorageProviderSFTP,
				},
				Host:           "backup.example.com",
				User:           "backup",
				PrivateKeyFile: privateKeyPath,
				KnownHosts:     knownHostsPath,
			}
			err := target.Validate()
			if test.wantErr {
				if err == nil {
					t.Fatal("Validate() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
			warnings := target.warningsList()
			if test.wantWarn && len(warnings) == 0 {
				t.Fatal("warnings = nil, want a warning")
			}
			if !test.wantWarn && len(warnings) != 0 {
				t.Fatalf("warnings = %v, want none", warnings)
			}
		})
	}
}

func TestSelectRecipients(t *testing.T) {
	tests := []struct {
		name      string
		algorithm sharedConstants.EncryptionAlgorithm
		mlkemRaw  string
		x25519Raw string
		want      []string
		wantWarn  bool
		wantErr   bool
	}{
		{
			name:      "post-quantum algorithm",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			mlkemRaw:  testMLKEM768X25519Recipient + ", " + testMLKEM768X25519RecipientTwo,
			want:      []string{testMLKEM768X25519Recipient, testMLKEM768X25519RecipientTwo},
		},
		{
			name:      "classical algorithm",
			algorithm: sharedConstants.EncryptionX25519,
			x25519Raw: testX25519Recipient + " " + testX25519Recipient2,
			want:      []string{testX25519Recipient, testX25519Recipient2},
		},
		{
			name:      "duplicates removed",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			mlkemRaw:  testMLKEM768X25519Recipient + ", " + testMLKEM768X25519Recipient,
			want:      []string{testMLKEM768X25519Recipient},
		},
		{
			name:      "ignored family warns",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			mlkemRaw:  testMLKEM768X25519Recipient,
			x25519Raw: testX25519Recipient,
			want:      []string{testMLKEM768X25519Recipient},
			wantWarn:  true,
		},
		{
			name:      "missing selected family",
			algorithm: sharedConstants.EncryptionMLKEM768X25519,
			x25519Raw: testX25519Recipient,
			wantErr:   true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			recipients, warnings, err := selectRecipients(selectRecipientsArgs{
				Algorithm:         test.algorithm,
				MLKEM768X25519Raw: test.mlkemRaw,
				X25519Raw:         test.x25519Raw,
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
	tests := []struct {
		name    string
		mutate  func(*rawConfig)
		wantErr bool
	}{
		{
			name:   "valid settings",
			mutate: func(raw *rawConfig) { raw.LogLevel, raw.LogFormat = "debug", "text" },
		},
		{
			name:    "unknown level",
			mutate:  func(raw *rawConfig) { raw.LogLevel = "trace" },
			wantErr: true,
		},
		{
			name:    "unknown format",
			mutate:  func(raw *rawConfig) { raw.LogFormat = "xml" },
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			raw := validRawConfig()
			test.mutate(&raw)

			if _, err := buildConfig(buildConfigArgs{Raw: raw}); test.wantErr != (err != nil) {
				t.Fatalf("buildConfig() error = %v, wantErr = %t", err, test.wantErr)
			}
		})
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
			if cfg.Primary.Prefix() != test.wantPrimary {
				t.Fatalf("primary prefix = %q, want %q", cfg.Primary.Prefix(), test.wantPrimary)
			}
			if len(cfg.Replicas) != 1 || cfg.Replicas[0].Prefix() != test.wantReplica {
				t.Fatalf("replicas = %+v, want prefix %q", cfg.Replicas, test.wantReplica)
			}
		})
	}
}
