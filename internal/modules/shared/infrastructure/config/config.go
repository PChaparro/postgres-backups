// Package config loads and validates process configuration.
package config

import (
	"bytes"
	"cmp"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/url"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/endpoint"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/sensitivefile"
	"github.com/joho/godotenv"
	"github.com/kelseyhightower/envconfig"
	"golang.org/x/crypto/ssh"
)

const (
	// StorageTargetsVersion is the supported STORAGE_TARGETS schema version.
	StorageTargetsVersion = 1

	// maxCredentialsSize bounds credential documents to avoid loading an
	// unexpectedly large file or environment value.
	maxCredentialsSize = 1 << 20
)

// StorageProvider identifies a supported object storage provider.
type StorageProvider string

const (
	// StorageProviderS3 identifies an S3-compatible target.
	StorageProviderS3 StorageProvider = "s3"

	// StorageProviderGCS identifies a Google Cloud Storage target.
	StorageProviderGCS StorageProvider = "gcs"

	// StorageProviderAzure identifies an Azure Blob Storage target.
	StorageProviderAzure StorageProvider = "azure"

	// StorageProviderSFTP identifies an SFTP target.
	StorageProviderSFTP StorageProvider = "sftp"
)

// AllStorageProviders lists every supported storage provider.
var AllStorageProviders = []StorageProvider{
	StorageProviderS3,
	StorageProviderGCS,
	StorageProviderAzure,
	StorageProviderSFTP,
}

// StorageTarget describes one storage destination.
type StorageTarget interface {
	// Name identifies the target in diagnostics.
	Name() string

	// Role reports whether the target is the primary or a replica.
	Role() sharedConstants.StorageRole

	// Provider reports the target's storage provider.
	Provider() StorageProvider

	// Prefix is the normalized object key prefix.
	Prefix() string

	// Endpoint returns the configured endpoint override.
	Endpoint() string

	// Location returns the normalized effective destination used to detect
	// duplicate targets.
	Location() string

	// Validate checks the target's provider-specific configuration.
	Validate() error
}

// TargetMeta holds fields common to every storage target.
type TargetMeta struct {
	TargetName     string                      `json:"name"`
	TargetRole     sharedConstants.StorageRole `json:"role"`
	TargetProvider StorageProvider             `json:"provider"`
	TargetPrefix   string                      `json:"prefix"`
}

// Name returns the target name.
func (meta TargetMeta) Name() string { return meta.TargetName }

// Role returns the target role.
func (meta TargetMeta) Role() sharedConstants.StorageRole { return meta.TargetRole }

// Provider returns the target provider.
func (meta TargetMeta) Provider() StorageProvider { return meta.TargetProvider }

// Prefix returns the target prefix.
func (meta TargetMeta) Prefix() string { return meta.TargetPrefix }

// setPrefix stores the normalized prefix.
func (meta *TargetMeta) setPrefix(prefix string) { meta.TargetPrefix = prefix }

// S3Target describes an S3-compatible destination.
type S3Target struct {
	TargetMeta
	Bucket          string `json:"bucket"`
	Region          string `json:"region"`
	EndpointURL     string `json:"endpoint"`
	ForcePathStyle  bool   `json:"force_path_style"`
	AccessKeyID     string `json:"access_key_id"`
	SecretAccessKey string `json:"secret_access_key"`
}

// Endpoint returns the S3 endpoint override.
func (target *S3Target) Endpoint() string { return target.EndpointURL }

// Location returns the normalized effective S3 destination.
func (target *S3Target) Location() string {
	return storageLocation(storageLocationArgs{
		Provider: target.Provider(),
		Endpoint: target.EndpointURL,
		Bucket:   target.Bucket,
		Prefix:   target.Prefix(),
	})
}

// Validate checks the S3 target configuration.
func (target *S3Target) Validate() error {
	if err := validateTargetMeta(target.TargetMeta); err != nil {
		return err
	}
	name := target.Name()
	if strings.TrimSpace(target.Bucket) == "" {
		return fmt.Errorf("STORAGE_TARGETS target %q bucket is required", name)
	}
	if strings.TrimSpace(target.Region) == "" {
		return fmt.Errorf("STORAGE_TARGETS target %q region is required", name)
	}
	if strings.TrimSpace(target.AccessKeyID) == "" {
		return fmt.Errorf("STORAGE_TARGETS target %q access_key_id is required", name)
	}
	if strings.TrimSpace(target.SecretAccessKey) == "" {
		return fmt.Errorf("STORAGE_TARGETS target %q secret_access_key is required", name)
	}
	if err := endpoint.Validate(target.EndpointURL); err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q endpoint %w", name, err)
	}

	return nil
}

// GCSTarget describes a Google Cloud Storage destination.
type GCSTarget struct {
	TargetMeta
	Bucket          string `json:"bucket"`
	EndpointURL     string `json:"endpoint"`
	CredentialsFile string `json:"credentials_file"`
	CredentialsJSON string `json:"credentials_json"`
	CredentialsADC  bool   `json:"credentials_adc"`

	warnings []string
}

// Endpoint returns the GCS endpoint override.
func (target *GCSTarget) Endpoint() string { return target.EndpointURL }

// Location returns the normalized effective GCS destination.
func (target *GCSTarget) Location() string {
	return storageLocation(storageLocationArgs{
		Provider: target.Provider(),
		Endpoint: target.EndpointURL,
		Bucket:   target.Bucket,
		Prefix:   target.Prefix(),
	})
}

// Validate checks the GCS target configuration.
func (target *GCSTarget) Validate() error {
	target.warnings = nil
	if err := validateTargetMeta(target.TargetMeta); err != nil {
		return err
	}
	name := target.Name()
	if strings.TrimSpace(target.Bucket) == "" {
		return fmt.Errorf("STORAGE_TARGETS target %q bucket is required", name)
	}
	if err := endpoint.Validate(target.EndpointURL); err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q endpoint %w", name, err)
	}

	modes := 0
	if strings.TrimSpace(target.CredentialsFile) != "" {
		modes++
	}
	if strings.TrimSpace(target.CredentialsJSON) != "" {
		modes++
	}
	if target.CredentialsADC {
		modes++
	}
	if modes != 1 {
		return fmt.Errorf(
			"STORAGE_TARGETS target %q must set exactly one of credentials_file, credentials_json, or credentials_adc",
			name,
		)
	}

	if target.CredentialsADC {
		if strings.TrimSpace(os.Getenv("GOOGLE_APPLICATION_CREDENTIALS")) != "" {
			target.warnings = append(target.warnings,
				"credentials_adc is enabled and GOOGLE_APPLICATION_CREDENTIALS is set; ADC will use that file instead of the metadata server",
			)
		}
		return nil
	}
	if target.CredentialsFile != "" {
		warnings, err := validateCredentialsFile(target.CredentialsFile)
		if err != nil {
			return fmt.Errorf("STORAGE_TARGETS target %q credentials_file %w", name, err)
		}
		target.warnings = append(target.warnings, warnings...)
		return nil
	}

	if err := validateServiceAccountJSON([]byte(target.CredentialsJSON)); err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q credentials_json %w", name, err)
	}

	return nil
}

// warnings returns non-fatal target warnings discovered during validation.
func (target *GCSTarget) warningsList() []string {
	return slices.Clone(target.warnings)
}

// AzureTarget describes an Azure Blob Storage destination.
type AzureTarget struct {
	TargetMeta
	AccountName       string `json:"account_name"`
	Container         string `json:"container"`
	BlobEndpoint      string `json:"blob_endpoint"`
	AccountKey        string `json:"account_key"`
	SASToken          string `json:"sas_token"`
	DefaultCredential bool   `json:"default_credential"`
}

// Endpoint returns the Azure Blob service endpoint, deriving the public
// endpoint from the account name when no override is configured.
func (target *AzureTarget) Endpoint() string {
	if raw := strings.TrimSpace(target.BlobEndpoint); raw != "" {
		return raw
	}
	account := strings.TrimSpace(target.AccountName)
	if account == "" {
		return ""
	}

	return "https://" + account + ".blob.core.windows.net"
}

// Location returns the normalized effective Azure destination. Container names
// are unique only within one storage account, so the account is part of the
// identity.
func (target *AzureTarget) Location() string {
	scope := strings.TrimSpace(target.AccountName) + "/" + strings.TrimSpace(target.Container)

	return storageLocation(storageLocationArgs{
		Provider: target.Provider(),
		Endpoint: target.Endpoint(),
		Bucket:   scope,
		Prefix:   target.Prefix(),
	})
}

// Validate checks the Azure target configuration.
func (target *AzureTarget) Validate() error {
	if err := validateTargetMeta(target.TargetMeta); err != nil {
		return err
	}
	name := target.Name()
	target.AccountName = strings.TrimSpace(target.AccountName)
	target.Container = strings.TrimSpace(target.Container)
	target.BlobEndpoint = strings.TrimSpace(target.BlobEndpoint)
	target.AccountKey = strings.TrimSpace(target.AccountKey)
	target.SASToken = strings.TrimPrefix(strings.TrimSpace(target.SASToken), "?")

	if !validAzureAccountName(target.AccountName) {
		return fmt.Errorf(
			"STORAGE_TARGETS target %q account_name must be 3-24 lowercase letters or digits",
			name,
		)
	}
	if !validAzureContainerName(target.Container) {
		return fmt.Errorf(
			"STORAGE_TARGETS target %q container must be 3-63 lowercase letters, digits, or single hyphens",
			name,
		)
	}
	if err := endpoint.ValidateServiceURL(target.BlobEndpoint); err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q blob_endpoint %w", name, err)
	}

	modes := 0
	if target.AccountKey != "" {
		modes++
	}
	if target.SASToken != "" {
		modes++
	}
	if target.DefaultCredential {
		modes++
	}
	if modes != 1 {
		return fmt.Errorf(
			"STORAGE_TARGETS target %q must set exactly one of account_key, sas_token, or default_credential",
			name,
		)
	}

	if target.AccountKey != "" {
		if _, err := base64.StdEncoding.DecodeString(target.AccountKey); err != nil {
			return fmt.Errorf("STORAGE_TARGETS target %q account_key must be valid base64", name)
		}
	}
	if target.SASToken != "" && strings.Contains(target.SASToken, "://") {
		return fmt.Errorf("STORAGE_TARGETS target %q sas_token must be a SAS token, not a URL", name)
	}

	return nil
}

// SFTPTarget describes an SFTP destination.
type SFTPTarget struct {
	TargetMeta
	Host                 string `json:"host"`
	Port                 int    `json:"port"`
	User                 string `json:"user"`
	BasePath             string `json:"base_path"`
	Password             string `json:"password"`
	PrivateKey           string `json:"private_key"`
	PrivateKeyFile       string `json:"private_key_file"`
	PrivateKeyPassphrase string `json:"private_key_passphrase"`
	KnownHosts           string `json:"known_hosts"`
	HostKey              string `json:"host_key"`

	warnings []string
}

// Endpoint returns the SFTP endpoint for diagnostics.
func (target *SFTPTarget) Endpoint() string {
	port := cmp.Or(target.Port, 22)

	return "sftp://" + net.JoinHostPort(target.Host, strconv.Itoa(port))
}

// Location returns the normalized effective SFTP destination. The SSH user and
// base path are part of the identity because the same host can expose different
// filesystems to different accounts.
func (target *SFTPTarget) Location() string {
	scope := target.User + "@" + target.BasePath

	return storageLocation(storageLocationArgs{
		Provider: target.Provider(),
		Endpoint: target.Endpoint(),
		Bucket:   scope,
		Prefix:   target.Prefix(),
	})
}

// Validate checks the SFTP target configuration.
func (target *SFTPTarget) Validate() error {
	target.warnings = nil
	if err := validateTargetMeta(target.TargetMeta); err != nil {
		return err
	}

	name := target.Name()
	target.Host = strings.TrimSpace(target.Host)
	target.User = strings.TrimSpace(target.User)
	target.BasePath = strings.TrimSpace(target.BasePath)
	target.PrivateKey = strings.TrimSpace(target.PrivateKey)
	target.PrivateKeyFile = strings.TrimSpace(target.PrivateKeyFile)
	target.KnownHosts = strings.TrimSpace(target.KnownHosts)
	target.HostKey = strings.TrimSpace(target.HostKey)

	host, err := normalizeSFTPHost(target.Host)
	if err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q host %w", name, err)
	}
	target.Host = host

	target.Port = cmp.Or(target.Port, 22)
	if target.Port < 1 || target.Port > 65535 {
		return fmt.Errorf("STORAGE_TARGETS target %q port must be between 1 and 65535", name)
	}
	if err := validateSFTPUser(target.User); err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q user %w", name, err)
	}

	basePath, err := normalizeSFTPBasePath(target.BasePath)
	if err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q base_path %w", name, err)
	}
	target.BasePath = basePath

	authModes := 0
	if target.Password != "" {
		authModes++
	}
	if target.PrivateKey != "" {
		authModes++
	}
	if target.PrivateKeyFile != "" {
		authModes++
	}
	if authModes != 1 {
		return fmt.Errorf(
			"STORAGE_TARGETS target %q must set exactly one of password, private_key, or private_key_file",
			name,
		)
	}
	if target.PrivateKeyPassphrase != "" && target.Password != "" {
		return fmt.Errorf(
			"STORAGE_TARGETS target %q private_key_passphrase requires a private key",
			name,
		)
	}
	if target.PrivateKeyFile != "" {
		result, err := sensitivefile.Read(sensitivefile.ReadArgs{
			Path:           target.PrivateKeyFile,
			Setting:        "private_key_file",
			MaxSize:        maxCredentialsSize,
			WarnIfReadable: true,
		})
		if err != nil {
			return fmt.Errorf("STORAGE_TARGETS target %q private_key_file %w", name, err)
		}
		target.warnings = append(target.warnings, result.Warnings...)
	}

	hostKeyModes := 0
	if target.KnownHosts != "" {
		hostKeyModes++
	}
	if target.HostKey != "" {
		hostKeyModes++
	}
	if hostKeyModes != 1 {
		return fmt.Errorf(
			"STORAGE_TARGETS target %q must set exactly one of known_hosts or host_key",
			name,
		)
	}
	if target.KnownHosts != "" {
		if _, err := sensitivefile.Read(sensitivefile.ReadArgs{
			Path:    target.KnownHosts,
			Setting: "known_hosts",
			MaxSize: maxCredentialsSize,
		}); err != nil {
			return fmt.Errorf("STORAGE_TARGETS target %q known_hosts %w", name, err)
		}
	}
	if target.HostKey != "" {
		if err := validateSFTPHostKey(target.HostKey); err != nil {
			return fmt.Errorf("STORAGE_TARGETS target %q host_key %w", name, err)
		}
	}

	return nil
}

// warningsList returns non-fatal target warnings discovered during validation.
func (target *SFTPTarget) warningsList() []string {
	return slices.Clone(target.warnings)
}

// normalizeSFTPHost validates an SFTP host name or IP address.
func normalizeSFTPHost(raw string) (string, error) {
	host := strings.TrimSpace(raw)
	if host == "" {
		return "", fmt.Errorf("is required")
	}
	if strings.Contains(host, "://") || strings.ContainsAny(host, "/\\@") {
		return "", fmt.Errorf("must be a host name or IP address without a scheme, path, or user information")
	}
	if strings.ContainsAny(host, " \t\r\n\x00") {
		return "", fmt.Errorf("must not contain whitespace or control characters")
	}

	if inner, bracketed := strings.CutPrefix(host, "["); bracketed {
		if unbracketed, closed := strings.CutSuffix(inner, "]"); closed {
			host = unbracketed
		}
	}
	if net.ParseIP(host) != nil {
		return host, nil
	}
	if strings.HasSuffix(host, ".") {
		host = strings.TrimSuffix(host, ".")
	}
	if host == "" || len(host) > 253 {
		return "", fmt.Errorf("must be a valid host name")
	}
	for label := range strings.SplitSeq(host, ".") {
		if label == "" || len(label) > 63 {
			return "", fmt.Errorf("must be a valid host name")
		}
		if strings.HasPrefix(label, "-") || strings.HasSuffix(label, "-") {
			return "", fmt.Errorf("must be a valid host name")
		}
		for _, char := range label {
			if (char >= 'a' && char <= 'z') ||
				(char >= 'A' && char <= 'Z') ||
				(char >= '0' && char <= '9') ||
				char == '-' || char == '_' {
				continue
			}
			return "", fmt.Errorf("must be a valid host name")
		}
	}

	return host, nil
}

// validateSFTPUser checks the SSH user name.
func validateSFTPUser(user string) error {
	if user == "" {
		return fmt.Errorf("is required")
	}
	if strings.ContainsAny(user, "/\\@") {
		return fmt.Errorf("must not contain slashes or user information")
	}
	if strings.ContainsAny(user, " \t\r\n\x00") {
		return fmt.Errorf("must not contain whitespace or control characters")
	}

	return nil
}

// normalizeSFTPBasePath validates and cleans the remote base path.
func normalizeSFTPBasePath(raw string) (string, error) {
	basePath := strings.TrimSpace(raw)
	if basePath == "" {
		return "", nil
	}
	if strings.ContainsRune(basePath, 0) || strings.ContainsRune(basePath, '\\') {
		return "", fmt.Errorf("must not contain NUL or backslashes")
	}
	for segment := range strings.SplitSeq(basePath, "/") {
		if segment == ".." {
			return "", fmt.Errorf("must not contain parent-directory segments")
		}
	}

	cleaned := path.Clean(basePath)
	if cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("must stay within the configured directory")
	}
	if cleaned == "." {
		return "", nil
	}

	return cleaned, nil
}

// validateSFTPHostKey checks a plain SSH host public key.
func validateSFTPHostKey(raw string) error {
	key, _, _, _, err := ssh.ParseAuthorizedKey([]byte(raw))
	if err != nil {
		return fmt.Errorf("must be a valid SSH public key")
	}
	if _, ok := key.(*ssh.Certificate); ok {
		return fmt.Errorf("must be a host public key, not a certificate")
	}

	return nil
}

// validAzureAccountName reports whether value is a valid Azure storage account
// name.
func validAzureAccountName(value string) bool {
	if len(value) < 3 || len(value) > 24 {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') && (character < '0' || character > '9') {
			return false
		}
	}

	return true
}

// validAzureContainerName reports whether value is a valid Azure container
// name.
func validAzureContainerName(value string) bool {
	if len(value) < 3 || len(value) > 63 {
		return false
	}
	if value[0] == '-' || value[len(value)-1] == '-' {
		return false
	}
	if strings.Contains(value, "--") {
		return false
	}
	for _, character := range value {
		if (character < 'a' || character > 'z') &&
			(character < '0' || character > '9') &&
			character != '-' {
			return false
		}
	}

	return true
}

// StorageTargets is the versioned storage configuration.
type StorageTargets struct {
	Version int             `json:"version"`
	Targets []StorageTarget `json:"targets"`
}

// UnmarshalJSON decodes the versioned target list with provider-specific
// concrete types, rejecting unknown fields and cross-provider fields.
func (targets *StorageTargets) UnmarshalJSON(data []byte) error {
	type envelope struct {
		Version int               `json:"version"`
		Targets []json.RawMessage `json:"targets"`
	}

	var decoded envelope
	decoder := json.NewDecoder(bytes.NewReader(data))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&decoded); err != nil {
		return err
	}
	if err := requireJSONEOF(decoder); err != nil {
		return err
	}

	parsed := make([]StorageTarget, 0, len(decoded.Targets))
	for index, raw := range decoded.Targets {
		var header struct {
			Provider StorageProvider `json:"provider"`
		}
		if err := json.Unmarshal(raw, &header); err != nil {
			return fmt.Errorf("target %d: %w", index+1, err)
		}

		var target StorageTarget
		switch header.Provider {
		case StorageProviderS3:
			target = &S3Target{}
		case StorageProviderGCS:
			target = &GCSTarget{}
		case StorageProviderAzure:
			target = &AzureTarget{}
		case StorageProviderSFTP:
			target = &SFTPTarget{}
		default:
			return fmt.Errorf("target %d has unsupported provider %q", index+1, header.Provider)
		}

		targetDecoder := json.NewDecoder(bytes.NewReader(raw))
		targetDecoder.DisallowUnknownFields()
		if err := targetDecoder.Decode(target); err != nil {
			return fmt.Errorf("target %d: %w", index+1, err)
		}
		if err := requireJSONEOF(targetDecoder); err != nil {
			return fmt.Errorf("target %d: %w", index+1, err)
		}
		parsed = append(parsed, target)
	}

	targets.Version = decoded.Version
	targets.Targets = parsed
	return nil
}

// requireJSONEOF rejects trailing JSON values after a decoded document.
func requireJSONEOF(decoder *json.Decoder) error {
	var extra any
	err := decoder.Decode(&extra)
	if errors.Is(err, io.EOF) {
		return nil
	}
	if err == nil {
		return fmt.Errorf("unexpected trailing JSON value")
	}
	return err
}

// Config is the validated process configuration.
type Config struct {
	Environment            sharedConstants.Environment
	DatabaseURL            string
	StorageTargets         StorageTargets
	Primary                StorageTarget
	Replicas               []StorageTarget
	Encryption             sharedConstants.EncryptionAlgorithm
	Recipients             []string
	IdentityFile           string
	Compression            sharedConstants.Compression
	IncludeGlobals         bool
	RestoreDatabaseURL     string
	TrustedManifestSHA256  string
	AllowUntrustedManifest bool
	AllowInsecureTransport bool
	RunTimeout             time.Duration
	Retention              Retention
	LogLevel               sharedConstants.LogLevel
	LogFormat              sharedConstants.LogFormat
	Warnings               []string
}

// Retention configures automatic deletion of expired backup runs.
type Retention struct {
	// Enabled turns retention on or off.
	Enabled bool

	// Days is the minimum age of a deletable run.
	Days int

	// MinCount is the minimum number of complete runs to keep.
	MinCount int

	// DryRun reports planned deletions without deleting anything.
	DryRun bool
}

// Requirements declares which configuration groups a command consumes.
type Requirements struct {
	Backup        bool
	Database      bool
	Recipients    bool
	Identity      bool
	RestoreTarget bool
	Retention     bool
}

// LoadArgs holds the command requirements and CLI overrides used by Load.
type LoadArgs struct {
	Requirements Requirements
	Overrides    Overrides
}

// RetentionOverrides contains retention values supplied by CLI flags.
type RetentionOverrides struct {
	Enabled  *bool
	Days     *int
	MinCount *int
	DryRun   *bool
}

// Overrides contains non-secret values supplied by CLI flags.
type Overrides struct {
	Encryption             *string
	Compression            *string
	AllowInsecureTransport *bool
	IncludeGlobals         *bool
	RunTimeout             *string
	Retention              RetentionOverrides
}

type rawConfig struct {
	Environment                string `envconfig:"ENVIRONMENT" default:"development"`
	DatabaseURL                string `envconfig:"DATABASE_URL"`
	StorageTargetsRaw          string `envconfig:"STORAGE_TARGETS" required:"true"`
	Encryption                 string `envconfig:"ENCRYPTION" default:"ml-kem-768-x25519"`
	X25519Recipients           string `envconfig:"X25519_RECIPIENTS"`
	MLKEM768X25519Recipients   string `envconfig:"ML_KEM_768_X25519_RECIPIENTS"`
	X25519IdentityFile         string `envconfig:"X25519_IDENTITY_FILE"`
	MLKEM768X25519IdentityFile string `envconfig:"ML_KEM_768_X25519_IDENTITY_FILE"`
	Compression                string `envconfig:"COMPRESSION" default:"gzip"`
	IncludeGlobals             bool   `envconfig:"INCLUDE_GLOBALS" default:"false"`
	RestoreDatabaseURL         string `envconfig:"RESTORE_DATABASE_URL"`
	TrustedManifestSHA256      string `envconfig:"TRUSTED_MANIFEST_SHA256"`
	AllowUntrustedManifest     bool   `envconfig:"ALLOW_UNTRUSTED_MANIFEST" default:"false"`
	AllowInsecureTransport     bool   `envconfig:"ALLOW_INSECURE_TRANSPORT" default:"false"`
	RunTimeout                 string `envconfig:"RUN_TIMEOUT" default:"6h"`
	RetentionEnabled           bool   `envconfig:"RETENTION_ENABLED" default:"true"`
	RetentionDays              int    `envconfig:"RETENTION_DAYS" default:"30"`
	RetentionMinCount          int    `envconfig:"RETENTION_MIN_COUNT" default:"7"`
	RetentionDryRun            bool   `envconfig:"RETENTION_DRY_RUN" default:"false"`
	LogLevel                   string `envconfig:"LOG_LEVEL" default:"info"`
	LogFormat                  string `envconfig:"LOG_FORMAT" default:"json"`
}

// Load reads, merges, and validates configuration from the environment and
// optional CLI overrides. It never returns an error containing secret values.
func Load(args LoadArgs) (*Config, error) {
	environment, err := configuredEnvironment()
	if err != nil {
		return nil, fmt.Errorf("ENVIRONMENT: %w", err)
	}
	loadDotEnv(environment)

	var raw rawConfig
	if err := envconfig.Process("", &raw); err != nil {
		return nil, fmt.Errorf("reading environment configuration: %w", err)
	}

	applyOverrides(applyOverridesArgs{Raw: &raw, Overrides: args.Overrides})

	cfg, err := buildConfig(buildConfigArgs{Raw: raw, Requirements: args.Requirements})
	if err != nil {
		return nil, err
	}

	return cfg, nil
}

// configuredEnvironment returns the validated runtime mode.
func configuredEnvironment() (sharedConstants.Environment, error) {
	raw := cmp.Or(strings.TrimSpace(os.Getenv("ENVIRONMENT")), string(sharedConstants.EnvironmentDevelopment))

	return sharedConstants.ParseEnvironment(raw)
}

// validateEnvironment checks that the runtime mode is known.
func validateEnvironment(environment sharedConstants.Environment) error {
	switch environment {
	case sharedConstants.EnvironmentDevelopment, sharedConstants.EnvironmentProduction, sharedConstants.EnvironmentTest:
		return nil
	default:
		return fmt.Errorf("environment must be development, production, or test")
	}
}

// loadDotEnv loads a local .env file only in development.
func loadDotEnv(environment sharedConstants.Environment) {
	if environment != sharedConstants.EnvironmentDevelopment {
		return
	}

	_ = godotenv.Load(".env")
}

// applyOverridesArgs holds the inputs for applyOverrides.
type applyOverridesArgs struct {
	Raw       *rawConfig
	Overrides Overrides
}

// applyOverrides applies CLI values after environment values.
func applyOverrides(args applyOverridesArgs) {
	if args.Overrides.Encryption != nil {
		args.Raw.Encryption = *args.Overrides.Encryption
	}
	if args.Overrides.Compression != nil {
		args.Raw.Compression = *args.Overrides.Compression
	}
	if args.Overrides.AllowInsecureTransport != nil {
		args.Raw.AllowInsecureTransport = *args.Overrides.AllowInsecureTransport
	}
	if args.Overrides.IncludeGlobals != nil {
		args.Raw.IncludeGlobals = *args.Overrides.IncludeGlobals
	}
	if args.Overrides.RunTimeout != nil {
		args.Raw.RunTimeout = *args.Overrides.RunTimeout
	}
	if args.Overrides.Retention.Enabled != nil {
		args.Raw.RetentionEnabled = *args.Overrides.Retention.Enabled
	}
	if args.Overrides.Retention.Days != nil {
		args.Raw.RetentionDays = *args.Overrides.Retention.Days
	}
	if args.Overrides.Retention.MinCount != nil {
		args.Raw.RetentionMinCount = *args.Overrides.Retention.MinCount
	}
	if args.Overrides.Retention.DryRun != nil {
		args.Raw.RetentionDryRun = *args.Overrides.Retention.DryRun
	}
}

// buildConfigArgs holds the inputs for buildConfig.
type buildConfigArgs struct {
	Raw          rawConfig
	Requirements Requirements
}

// buildConfig converts raw settings into a validated Config.
func buildConfig(args buildConfigArgs) (*Config, error) {
	raw := args.Raw
	requirements := args.Requirements
	environmentRaw := cmp.Or(strings.TrimSpace(raw.Environment), string(sharedConstants.EnvironmentDevelopment))
	environment, err := sharedConstants.ParseEnvironment(environmentRaw)
	if err != nil {
		return nil, fmt.Errorf("ENVIRONMENT: %w", err)
	}

	if requirements.Database {
		if err := validateDatabaseURL(validateDatabaseURLArgs{
			Setting:                "DATABASE_URL",
			Raw:                    raw.DatabaseURL,
			AllowInsecureTransport: raw.AllowInsecureTransport,
		}); err != nil {
			return nil, err
		}
	}
	if requirements.RestoreTarget {
		if err := validateRestoreDatabaseURL(restoreDatabaseURLArgs{
			RestoreURL:             raw.RestoreDatabaseURL,
			DatabaseURL:            raw.DatabaseURL,
			AllowInsecureTransport: raw.AllowInsecureTransport,
		}); err != nil {
			return nil, err
		}
	}

	targets, err := parseStorageTargets(raw.StorageTargetsRaw)
	if err != nil {
		return nil, err
	}
	if err := validateGCSEmulatorEnvironment(validateGCSEmulatorEnvironmentArgs{
		Environment: environment,
		Targets:     targets,
	}); err != nil {
		return nil, err
	}
	if err := validateTargetTransports(validateTargetTransportsArgs{
		Targets:       targets,
		AllowInsecure: raw.AllowInsecureTransport,
	}); err != nil {
		return nil, err
	}

	selection, err := validateTargets(targets)
	if err != nil {
		return nil, err
	}

	var encryption sharedConstants.EncryptionAlgorithm
	if requirements.Backup || requirements.Identity {
		encryption, err = sharedConstants.ParseEncryptionAlgorithm(raw.Encryption)
		if err != nil {
			return nil, fmt.Errorf("ENCRYPTION: %w", err)
		}
	}

	var recipients []string
	var warnings []string
	warnings = append(warnings, selection.Warnings...)
	if requirements.Recipients {
		var recipientWarnings []string
		recipients, recipientWarnings, err = selectRecipients(selectRecipientsArgs{
			Algorithm:         encryption,
			MLKEM768X25519Raw: raw.MLKEM768X25519Recipients,
			X25519Raw:         raw.X25519Recipients,
		})
		if err != nil {
			return nil, err
		}
		warnings = append(warnings, recipientWarnings...)
	}

	identityFile, err := selectIdentityFile(selectIdentityFileArgs{
		Algorithm:         encryption,
		MLKEM768X25519Raw: raw.MLKEM768X25519IdentityFile,
		X25519Raw:         raw.X25519IdentityFile,
		Required:          requirements.Identity,
	})
	if err != nil {
		return nil, err
	}

	if raw.AllowInsecureTransport {
		warnings = append(warnings,
			"ALLOW_INSECURE_TRANSPORT is enabled: plaintext HTTP storage endpoints and PostgreSQL connections without verified TLS are permitted",
		)
	}

	var compression sharedConstants.Compression
	if requirements.Backup {
		compression, err = sharedConstants.ParseCompression(raw.Compression)
		if err != nil {
			return nil, fmt.Errorf("COMPRESSION: %w", err)
		}
	}

	timeout, err := parseRunTimeout(raw.RunTimeout)
	if err != nil {
		return nil, err
	}

	var retention Retention
	if requirements.Retention {
		retention = Retention{
			Enabled:  raw.RetentionEnabled,
			Days:     raw.RetentionDays,
			MinCount: raw.RetentionMinCount,
			DryRun:   raw.RetentionDryRun,
		}
		if err := validateRetention(retention); err != nil {
			return nil, err
		}
	}

	logLevel, err := validateLogLevel(raw.LogLevel)
	if err != nil {
		return nil, err
	}

	logFormat, err := validateLogFormat(raw.LogFormat)
	if err != nil {
		return nil, err
	}

	return &Config{
		Environment:            environment,
		DatabaseURL:            raw.DatabaseURL,
		StorageTargets:         targets,
		Primary:                selection.Primary,
		Replicas:               selection.Replicas,
		Encryption:             encryption,
		Recipients:             recipients,
		IdentityFile:           identityFile,
		Compression:            compression,
		IncludeGlobals:         requirements.Backup && raw.IncludeGlobals,
		RestoreDatabaseURL:     raw.RestoreDatabaseURL,
		TrustedManifestSHA256:  strings.TrimSpace(raw.TrustedManifestSHA256),
		AllowUntrustedManifest: raw.AllowUntrustedManifest,
		AllowInsecureTransport: raw.AllowInsecureTransport,
		RunTimeout:             timeout,
		Retention:              retention,
		LogLevel:               logLevel,
		LogFormat:              logFormat,
		Warnings:               warnings,
	}, nil
}

// validateRetention checks retention settings when retention is enabled.
func validateRetention(policy Retention) error {
	if !policy.Enabled {
		return nil
	}
	if policy.Days < 1 {
		return fmt.Errorf("RETENTION_DAYS must be at least 1")
	}
	if policy.Days > sharedConstants.RetentionMaxDays {
		return fmt.Errorf("RETENTION_DAYS must be at most %d", sharedConstants.RetentionMaxDays)
	}
	if policy.MinCount < 1 {
		return fmt.Errorf("RETENTION_MIN_COUNT must be at least 1")
	}

	return nil
}

// validateDatabaseURLArgs holds the inputs for validateDatabaseURL.
type validateDatabaseURLArgs struct {
	Setting                string
	Raw                    string
	AllowInsecureTransport bool
}

// validateDatabaseURL checks that a configured database URL is a PostgreSQL
// URL, naming the setting without revealing its value.
func validateDatabaseURL(args validateDatabaseURLArgs) error {
	setting := args.Setting
	raw := strings.TrimSpace(args.Raw)
	if raw == "" {
		return fmt.Errorf("%s is required", setting)
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("%s is not a valid URL", setting)
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return fmt.Errorf("%s must use the postgres or postgresql scheme", setting)
	}
	if parsed.Host == "" {
		return fmt.Errorf("%s must include a host", setting)
	}
	if strings.Trim(parsed.Path, "/") == "" {
		return fmt.Errorf("%s must include a database name", setting)
	}

	return validateDatabaseSSLMode(validateDatabaseSSLModeArgs{
		Setting:                setting,
		SSLMode:                parsed.Query().Get("sslmode"),
		AllowInsecureTransport: args.AllowInsecureTransport,
	})
}

// validateDatabaseSSLModeArgs holds the inputs for validateDatabaseSSLMode.
type validateDatabaseSSLModeArgs struct {
	Setting                string
	SSLMode                string
	AllowInsecureTransport bool
}

// validateDatabaseSSLMode requires TLS unless insecure transport is allowed.
func validateDatabaseSSLMode(args validateDatabaseSSLModeArgs) error {
	mode := strings.ToLower(strings.TrimSpace(args.SSLMode))
	switch mode {
	case "require", "verify-ca", "verify-full":
		return nil
	case "":
		if args.AllowInsecureTransport {
			return nil
		}
		return fmt.Errorf(
			"%s must set sslmode=require, verify-ca, or verify-full; set --allow-insecure-transport or ALLOW_INSECURE_TRANSPORT=true to permit a connection without verified TLS",
			args.Setting,
		)
	case "disable", "allow", "prefer":
		if args.AllowInsecureTransport {
			return nil
		}
		return fmt.Errorf(
			"%s uses sslmode=%s; set sslmode=require, verify-ca, or verify-full, or explicitly set --allow-insecure-transport or ALLOW_INSECURE_TRANSPORT=true",
			args.Setting,
			mode,
		)
	default:
		return fmt.Errorf(
			"%s has unsupported sslmode=%s; use require, verify-ca, or verify-full",
			args.Setting,
			mode,
		)
	}
}

// restoreDatabaseURLArgs holds the inputs for validateRestoreDatabaseURL.
type restoreDatabaseURLArgs struct {
	RestoreURL             string
	DatabaseURL            string
	AllowInsecureTransport bool
}

// validateRestoreDatabaseURL validates the explicit restore target and
// rejects a target that would restore over the configured source database.
func validateRestoreDatabaseURL(args restoreDatabaseURLArgs) error {
	if err := validateDatabaseURL(validateDatabaseURLArgs{
		Setting:                "RESTORE_DATABASE_URL",
		Raw:                    args.RestoreURL,
		AllowInsecureTransport: args.AllowInsecureTransport,
	}); err != nil {
		return err
	}

	sourceURL := strings.TrimSpace(args.DatabaseURL)
	if sourceURL == "" {
		return nil
	}

	sourceTarget, err := normalizedDatabaseTarget(sourceURL)
	if err != nil {
		return fmt.Errorf("DATABASE_URL %w", err)
	}
	restoreTarget, err := normalizedDatabaseTarget(args.RestoreURL)
	if err != nil {
		return fmt.Errorf("RESTORE_DATABASE_URL %w", err)
	}
	if sourceTarget == restoreTarget {
		return fmt.Errorf("RESTORE_DATABASE_URL must differ from DATABASE_URL")
	}

	return nil
}

// normalizedDatabaseTarget returns the host, port, and database identity of a
// PostgreSQL URL so equivalent URLs cannot bypass the restore guard.
func normalizedDatabaseTarget(raw string) (string, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "", fmt.Errorf("is not a valid URL")
	}

	host := strings.ToLower(parsed.Hostname())
	if host == "" {
		return "", fmt.Errorf("must include a host")
	}
	port := cmp.Or(parsed.Port(), "5432")
	database := strings.Trim(parsed.Path, "/")
	if database == "" {
		return "", fmt.Errorf("must include a database name")
	}

	return strings.Join([]string{host, port, database}, "\x00"), nil
}

// parseStorageTargets decodes the versioned JSON storage configuration.
func parseStorageTargets(raw string) (StorageTargets, error) {
	var targets StorageTargets
	if err := json.Unmarshal([]byte(raw), &targets); err != nil {
		return StorageTargets{}, fmt.Errorf("STORAGE_TARGETS is not valid: %w", err)
	}
	if targets.Version != StorageTargetsVersion {
		return StorageTargets{}, fmt.Errorf(
			"STORAGE_TARGETS version must be %d",
			StorageTargetsVersion,
		)
	}
	if len(targets.Targets) == 0 {
		return StorageTargets{}, fmt.Errorf("STORAGE_TARGETS must contain at least one target")
	}

	return targets, nil
}

// TargetSelection is the validated primary and replica configuration.
type TargetSelection struct {
	// Primary commits a backup run.
	Primary StorageTarget

	// Replicas receive copies of committed runs.
	Replicas []StorageTarget

	// Warnings contains non-fatal target validation warnings.
	Warnings []string
}

// validateGCSEmulatorEnvironmentArgs holds the inputs for
// validateGCSEmulatorEnvironment.
type validateGCSEmulatorEnvironmentArgs struct {
	Environment sharedConstants.Environment
	Targets     StorageTargets
}

// validateGCSEmulatorEnvironment rejects the GCS emulator override outside the
// test environment so a production target cannot be redirected silently.
func validateGCSEmulatorEnvironment(args validateGCSEmulatorEnvironmentArgs) error {
	if args.Environment == sharedConstants.EnvironmentTest {
		return nil
	}
	if strings.TrimSpace(os.Getenv("STORAGE_EMULATOR_HOST")) == "" {
		return nil
	}

	for _, target := range args.Targets.Targets {
		if target.Provider() == StorageProviderGCS {
			return fmt.Errorf(
				"STORAGE_EMULATOR_HOST is only supported for GCS targets when ENVIRONMENT=test",
			)
		}
	}

	return nil
}

// validateTargetTransportsArgs holds the inputs for validateTargetTransports.
type validateTargetTransportsArgs struct {
	Targets       StorageTargets
	AllowInsecure bool
}

// validateTargetTransports requires HTTPS storage endpoints unless insecure
// transport is explicitly allowed.
func validateTargetTransports(args validateTargetTransportsArgs) error {
	for _, target := range args.Targets.Targets {
		if err := endpoint.RequireSecure(endpoint.RequireSecureArgs{
			Raw:           target.Endpoint(),
			AllowInsecure: args.AllowInsecure,
		}); err != nil {
			return fmt.Errorf("STORAGE_TARGETS target %q endpoint %w", target.Name(), err)
		}
	}

	return nil
}

// validateTargets validates target fields and returns the single primary plus
// any replicas.
func validateTargets(targets StorageTargets) (TargetSelection, error) {
	names := make(map[string]struct{}, len(targets.Targets))
	locations := make(map[string]string, len(targets.Targets))
	var selection TargetSelection

	for _, target := range targets.Targets {
		if err := target.Validate(); err != nil {
			return TargetSelection{}, err
		}
		if setter, ok := target.(interface{ setPrefix(string) }); ok {
			setter.setPrefix(normalizePrefix(target.Prefix()))
		}
		if warnings, ok := target.(interface{ warningsList() []string }); ok {
			selection.Warnings = append(selection.Warnings, warnings.warningsList()...)
		}

		name := target.Name()
		if _, exists := names[name]; exists {
			return TargetSelection{}, fmt.Errorf("STORAGE_TARGETS contains duplicate target name %q", name)
		}
		names[name] = struct{}{}

		location := target.Location()
		if other, exists := locations[location]; exists {
			return TargetSelection{}, fmt.Errorf(
				"STORAGE_TARGETS targets %q and %q resolve to the same storage location",
				other,
				name,
			)
		}
		locations[location] = name

		switch target.Role() {
		case sharedConstants.StorageRolePrimary:
			if selection.Primary != nil {
				return TargetSelection{}, fmt.Errorf("STORAGE_TARGETS must contain exactly one primary target")
			}
			selection.Primary = target
		case sharedConstants.StorageRoleReplica:
			selection.Replicas = append(selection.Replicas, target)
		default:
			return TargetSelection{}, fmt.Errorf("STORAGE_TARGETS target %q has invalid role %q", name, target.Role())
		}
	}

	if selection.Primary == nil {
		return TargetSelection{}, fmt.Errorf("STORAGE_TARGETS must contain exactly one primary target")
	}

	return selection, nil
}

// validateTargetMeta checks fields shared by every target.
func validateTargetMeta(meta TargetMeta) error {
	if strings.TrimSpace(meta.TargetName) == "" {
		return fmt.Errorf("STORAGE_TARGETS target name is required")
	}
	if !slices.Contains(AllStorageProviders, meta.TargetProvider) {
		return fmt.Errorf(
			"STORAGE_TARGETS target %q has unsupported provider %q",
			meta.TargetName,
			meta.TargetProvider,
		)
	}
	if err := validatePrefix(meta.TargetPrefix); err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q prefix %w", meta.TargetName, err)
	}

	return nil
}

// storageLocationArgs holds the inputs for storageLocation.
type storageLocationArgs struct {
	Provider StorageProvider
	Endpoint string
	Bucket   string
	Prefix   string
}

// storageLocation returns the normalized effective destination of a target.
func storageLocation(args storageLocationArgs) string {
	endpointValue := normalizeStorageEndpoint(args.Endpoint)
	bucket := strings.TrimSpace(args.Bucket)
	prefix := strings.Trim(strings.TrimSpace(args.Prefix), "/")
	if prefix == "." {
		prefix = ""
	} else if prefix != "" {
		prefix = path.Clean(prefix)
	}

	return strings.Join([]string{
		string(args.Provider),
		endpointValue,
		bucket,
		prefix,
	}, "\x00")
}

// normalizeStorageEndpoint lowercases the scheme and host while preserving
// path case, which may be significant for service URLs.
func normalizeStorageEndpoint(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}

	parsed, err := url.Parse(raw)
	if err != nil || parsed.Scheme == "" || parsed.Host == "" {
		return strings.TrimRight(strings.ToLower(raw), "/")
	}

	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)

	return strings.TrimRight(parsed.String(), "/")
}

// validateCredentialsFile checks the permissions and content of a service
// account JSON file without exposing its path or contents.
func validateCredentialsFile(path string) ([]string, error) {
	result, err := sensitivefile.Read(sensitivefile.ReadArgs{
		Path:           path,
		Setting:        "credentials_file",
		MaxSize:        maxCredentialsSize,
		WarnIfReadable: true,
	})
	if err != nil {
		return nil, err
	}
	if err := validateServiceAccountJSON(result.Data); err != nil {
		return nil, err
	}

	return result.Warnings, nil
}

// validateServiceAccountJSON checks the minimum fields required to use a
// Google service account without exposing the credential document.
func validateServiceAccountJSON(data []byte) error {
	if len(data) > maxCredentialsSize {
		return fmt.Errorf("must not exceed %d bytes", maxCredentialsSize)
	}

	var document struct {
		Type        string `json:"type"`
		ProjectID   string `json:"project_id"`
		ClientEmail string `json:"client_email"`
		PrivateKey  string `json:"private_key"`
	}
	if err := json.Unmarshal(data, &document); err != nil {
		return fmt.Errorf("must be valid JSON")
	}
	if document.Type != "service_account" {
		return fmt.Errorf("must be a service account JSON document")
	}
	if strings.TrimSpace(document.ProjectID) == "" {
		return fmt.Errorf("must contain project_id")
	}
	if strings.TrimSpace(document.ClientEmail) == "" {
		return fmt.Errorf("must contain client_email")
	}
	if strings.TrimSpace(document.PrivateKey) == "" {
		return fmt.Errorf("must contain private_key")
	}

	return nil
}

// normalizePrefix returns the canonical object prefix used by storage.
func normalizePrefix(raw string) string {
	prefix := strings.Trim(strings.TrimSpace(raw), "/")
	if prefix == "" {
		return ""
	}
	cleaned := path.Clean(prefix)
	if cleaned == "." {
		return ""
	}

	return cleaned
}

// validatePrefix rejects object prefixes that could escape the configured
// namespace through parent-directory segments.
func validatePrefix(raw string) error {
	prefix := strings.TrimSpace(raw)
	if prefix == "" {
		return nil
	}
	if strings.ContainsRune(prefix, '\\') {
		return fmt.Errorf("must not contain backslashes")
	}

	for segment := range strings.SplitSeq(prefix, "/") {
		if segment == ".." {
			return fmt.Errorf("must not contain parent-directory segments")
		}
	}

	if cleaned := path.Clean(prefix); cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return fmt.Errorf("must stay within the configured namespace")
	}

	return nil
}

// selectRecipientsArgs holds the inputs for selectRecipients.
type selectRecipientsArgs struct {
	Algorithm         sharedConstants.EncryptionAlgorithm
	MLKEM768X25519Raw string
	X25519Raw         string
}

// selectRecipients returns the recipients for the selected encryption
// algorithm. Recipients from the non-selected algorithm are ignored with a
// warning so a leftover variable cannot silently change the algorithm.
// Recipient cryptography is validated later by the encryption implementation.
func selectRecipients(args selectRecipientsArgs) ([]string, []string, error) {
	var selectedRaw string
	var selectedName string
	var ignoredRaw string
	var ignoredName string

	switch args.Algorithm {
	case sharedConstants.EncryptionMLKEM768X25519:
		selectedRaw, selectedName = args.MLKEM768X25519Raw, "ML_KEM_768_X25519_RECIPIENTS"
		ignoredRaw, ignoredName = args.X25519Raw, "X25519_RECIPIENTS"
	case sharedConstants.EncryptionX25519:
		selectedRaw, selectedName = args.X25519Raw, "X25519_RECIPIENTS"
		ignoredRaw, ignoredName = args.MLKEM768X25519Raw, "ML_KEM_768_X25519_RECIPIENTS"
	default:
		return nil, nil, fmt.Errorf("ENCRYPTION must be ml-kem-768-x25519 or x25519")
	}

	recipients := splitRecipients(selectedRaw)
	if len(recipients) == 0 {
		return nil, nil, fmt.Errorf("%s must contain at least one recipient", selectedName)
	}

	var warnings []string
	if strings.TrimSpace(ignoredRaw) != "" {
		warnings = append(warnings, fmt.Sprintf(
			"%s is set but ignored because ENCRYPTION=%s",
			ignoredName,
			args.Algorithm,
		))
	}

	return recipients, warnings, nil
}

// selectIdentityFileArgs holds the inputs for selectIdentityFile.
type selectIdentityFileArgs struct {
	Algorithm         sharedConstants.EncryptionAlgorithm
	MLKEM768X25519Raw string
	X25519Raw         string
	Required          bool
}

// selectIdentityFile returns the identity file path for the selected encryption
// algorithm. Commands that do not consume a private identity ignore identity
// settings entirely. The path is only trimmed and required, the encryption
// implementation validates its existence, permissions, and identity type.
func selectIdentityFile(args selectIdentityFileArgs) (string, error) {
	if !args.Required {
		return "", nil
	}

	var selectedRaw string
	var selectedName string

	switch args.Algorithm {
	case sharedConstants.EncryptionMLKEM768X25519:
		selectedRaw, selectedName = args.MLKEM768X25519Raw, "ML_KEM_768_X25519_IDENTITY_FILE"
	case sharedConstants.EncryptionX25519:
		selectedRaw, selectedName = args.X25519Raw, "X25519_IDENTITY_FILE"
	default:
		return "", fmt.Errorf("ENCRYPTION must be ml-kem-768-x25519 or x25519")
	}

	selectedPath := strings.TrimSpace(selectedRaw)
	if selectedPath == "" {
		return "", fmt.Errorf("%s is required", selectedName)
	}

	return selectedPath, nil
}

// splitRecipients splits comma, whitespace, and newline separated recipients.
func splitRecipients(raw string) []string {
	parts := strings.FieldsFunc(raw, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})

	seen := make(map[string]struct{}, len(parts))
	recipients := make([]string, 0, len(parts))
	for _, part := range parts {
		recipient := strings.TrimSpace(part)
		if recipient == "" {
			continue
		}
		if _, exists := seen[recipient]; exists {
			continue
		}
		seen[recipient] = struct{}{}
		recipients = append(recipients, recipient)
	}

	return recipients
}

// validateCompression checks the supported pg_dump compression modes.
func validateCompression(compression string) error {
	_, err := sharedConstants.ParseCompression(compression)
	return err
}

// parseRunTimeout parses the configured run timeout.
func parseRunTimeout(raw string) (time.Duration, error) {
	timeout, err := time.ParseDuration(strings.TrimSpace(raw))
	if err != nil || timeout <= 0 {
		return 0, fmt.Errorf("RUN_TIMEOUT must be a positive duration")
	}

	return timeout, nil
}

// validateLogLevel normalizes and checks the log level.
func validateLogLevel(raw string) (sharedConstants.LogLevel, error) {
	return sharedConstants.ParseLogLevel(raw)
}

// validateLogFormat normalizes and checks the log format.
func validateLogFormat(raw string) (sharedConstants.LogFormat, error) {
	return sharedConstants.ParseLogFormat(raw)
}
