// Package config loads and validates process configuration.
package config

import (
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path"
	"strings"
	"time"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/endpoint"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/recipient"
	"github.com/joho/godotenv"
	"github.com/kelseyhightower/envconfig"
)

const (
	// StorageTargetsVersion is the supported STORAGE_TARGETS schema version.
	StorageTargetsVersion = 1
)

// StorageTarget describes one S3-compatible destination.
type StorageTarget struct {
	Name            string                          `json:"name"`
	Role            sharedConstants.StorageRole     `json:"role"`
	Provider        sharedConstants.StorageProvider `json:"provider"`
	Bucket          string                          `json:"bucket"`
	Region          string                          `json:"region"`
	Endpoint        string                          `json:"endpoint"`
	Prefix          string                          `json:"prefix"`
	ForcePathStyle  bool                            `json:"force_path_style"`
	AccessKeyID     string                          `json:"access_key_id"`
	SecretAccessKey string                          `json:"secret_access_key"`
}

// StorageTargets is the versioned storage configuration.
type StorageTargets struct {
	Version int             `json:"version"`
	Targets []StorageTarget `json:"targets"`
}

// Config is the validated process configuration.
type Config struct {
	Environment    sharedConstants.Environment
	DatabaseURL    string
	StorageTargets StorageTargets
	Primary        StorageTarget
	Encryption     sharedConstants.EncryptionProfile
	Recipients     []string
	Compression    sharedConstants.Compression
	IncludeGlobals bool
	RunTimeout     time.Duration
	LogLevel       sharedConstants.LogLevel
	LogFormat      sharedConstants.LogFormat
	Warnings       []string
}

// Overrides contains non-secret values supplied by CLI flags.
type Overrides struct {
	Encryption  *string
	Compression *string
}

type rawConfig struct {
	Environment       string `envconfig:"ENVIRONMENT" default:"development"`
	DatabaseURL       string `envconfig:"DATABASE_URL" required:"true"`
	StorageTargetsRaw string `envconfig:"STORAGE_TARGETS" required:"true"`
	Encryption        string `envconfig:"ENCRYPTION" default:"age-pq"`
	AgePQRecipients   string `envconfig:"AGE_PQ_RECIPIENTS"`
	AgeX25519Raw      string `envconfig:"AGE_X25519_RECIPIENTS"`
	Compression       string `envconfig:"COMPRESSION" default:"gzip"`
	IncludeGlobals    bool   `envconfig:"INCLUDE_GLOBALS" default:"false"`
	RunTimeout        string `envconfig:"RUN_TIMEOUT" default:"6h"`
	LogLevel          string `envconfig:"LOG_LEVEL" default:"info"`
	LogFormat         string `envconfig:"LOG_FORMAT" default:"json"`
}

// Load reads, merges, and validates configuration from the environment and
// optional CLI overrides. It never returns an error containing secret values.
func Load(overrides Overrides) (*Config, error) {
	environment, err := configuredEnvironment()
	if err != nil {
		return nil, fmt.Errorf("ENVIRONMENT: %w", err)
	}
	loadDotEnv(environment)

	var raw rawConfig
	if err := envconfig.Process("", &raw); err != nil {
		return nil, fmt.Errorf("reading environment configuration: %w", err)
	}

	applyOverrides(applyOverridesArgs{Raw: &raw, Overrides: overrides})

	cfg, err := buildConfig(raw)
	if err != nil {
		return nil, err
	}

	return cfg, nil
}

// configuredEnvironment returns the validated runtime mode.
func configuredEnvironment() (sharedConstants.Environment, error) {
	raw := strings.TrimSpace(os.Getenv("ENVIRONMENT"))
	if raw == "" {
		raw = string(sharedConstants.EnvironmentDevelopment)
	}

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
}

// buildConfig converts raw settings into a validated Config.
func buildConfig(raw rawConfig) (*Config, error) {
	environmentRaw := strings.TrimSpace(raw.Environment)
	if environmentRaw == "" {
		environmentRaw = string(sharedConstants.EnvironmentDevelopment)
	}
	environment, err := sharedConstants.ParseEnvironment(environmentRaw)
	if err != nil {
		return nil, fmt.Errorf("ENVIRONMENT: %w", err)
	}

	if err := validateDatabaseURL(raw.DatabaseURL); err != nil {
		return nil, err
	}

	targets, err := parseStorageTargets(raw.StorageTargetsRaw)
	if err != nil {
		return nil, err
	}

	primary, err := validateTargets(targets)
	if err != nil {
		return nil, err
	}

	encryption, err := sharedConstants.ParseEncryptionProfile(raw.Encryption)
	if err != nil {
		return nil, fmt.Errorf("ENCRYPTION: %w", err)
	}
	recipients, warnings, err := selectRecipients(selectRecipientsArgs{
		Encryption: encryption,
		PQRaw:      raw.AgePQRecipients,
		X25519Raw:  raw.AgeX25519Raw,
	})
	if err != nil {
		return nil, err
	}

	compression, err := sharedConstants.ParseCompression(raw.Compression)
	if err != nil {
		return nil, fmt.Errorf("COMPRESSION: %w", err)
	}

	if raw.IncludeGlobals {
		return nil, fmt.Errorf("INCLUDE_GLOBALS is not supported until Phase 2")
	}

	timeout, err := parseRunTimeout(raw.RunTimeout)
	if err != nil {
		return nil, err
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
		Environment:    environment,
		DatabaseURL:    raw.DatabaseURL,
		StorageTargets: targets,
		Primary:        primary,
		Encryption:     encryption,
		Recipients:     recipients,
		Compression:    compression,
		IncludeGlobals: raw.IncludeGlobals,
		RunTimeout:     timeout,
		LogLevel:       logLevel,
		LogFormat:      logFormat,
		Warnings:       warnings,
	}, nil
}

// validateDatabaseURL checks that the database URL is a PostgreSQL URL.
func validateDatabaseURL(raw string) error {
	parsed, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("DATABASE_URL is not a valid URL")
	}
	if parsed.Scheme != "postgres" && parsed.Scheme != "postgresql" {
		return fmt.Errorf("DATABASE_URL must use the postgres or postgresql scheme")
	}
	if parsed.Host == "" {
		return fmt.Errorf("DATABASE_URL must include a host")
	}
	if strings.Trim(parsed.Path, "/") == "" {
		return fmt.Errorf("DATABASE_URL must include a database name")
	}

	return nil
}

// parseStorageTargets decodes the versioned JSON storage configuration.
func parseStorageTargets(raw string) (StorageTargets, error) {
	var targets StorageTargets
	if err := json.Unmarshal([]byte(raw), &targets); err != nil {
		return StorageTargets{}, fmt.Errorf("STORAGE_TARGETS is not valid JSON")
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

// validateTargets validates target fields and returns the single primary.
func validateTargets(targets StorageTargets) (StorageTarget, error) {
	names := make(map[string]struct{}, len(targets.Targets))
	var primary *StorageTarget

	for index := range targets.Targets {
		target := &targets.Targets[index]

		if err := validateTarget(*target); err != nil {
			return StorageTarget{}, err
		}
		if _, exists := names[target.Name]; exists {
			return StorageTarget{}, fmt.Errorf("STORAGE_TARGETS contains duplicate target name %q", target.Name)
		}
		names[target.Name] = struct{}{}

		switch target.Role {
		case sharedConstants.StorageRolePrimary:
			if primary != nil {
				return StorageTarget{}, fmt.Errorf("STORAGE_TARGETS must contain exactly one primary target")
			}
			primary = target
		case sharedConstants.StorageRoleReplica:
			return StorageTarget{}, fmt.Errorf("replica targets are not supported until Phase 3")
		default:
			return StorageTarget{}, fmt.Errorf("STORAGE_TARGETS target %q has invalid role %q", target.Name, target.Role)
		}
	}

	if primary == nil {
		return StorageTarget{}, fmt.Errorf("STORAGE_TARGETS must contain exactly one primary target")
	}

	return *primary, nil
}

// validateTarget checks one target's required fields and provider.
func validateTarget(target StorageTarget) error {
	if strings.TrimSpace(target.Name) == "" {
		return fmt.Errorf("STORAGE_TARGETS target name is required")
	}
	if target.Provider != sharedConstants.StorageProviderS3 {
		return fmt.Errorf("STORAGE_TARGETS target %q has unsupported provider %q", target.Name, target.Provider)
	}
	if strings.TrimSpace(target.Bucket) == "" {
		return fmt.Errorf("STORAGE_TARGETS target %q bucket is required", target.Name)
	}
	if strings.TrimSpace(target.Region) == "" {
		return fmt.Errorf("STORAGE_TARGETS target %q region is required", target.Name)
	}
	if strings.TrimSpace(target.AccessKeyID) == "" {
		return fmt.Errorf("STORAGE_TARGETS target %q access_key_id is required", target.Name)
	}
	if strings.TrimSpace(target.SecretAccessKey) == "" {
		return fmt.Errorf("STORAGE_TARGETS target %q secret_access_key is required", target.Name)
	}
	if err := endpoint.Validate(target.Endpoint); err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q endpoint %w", target.Name, err)
	}
	if err := validatePrefix(target.Prefix); err != nil {
		return fmt.Errorf("STORAGE_TARGETS target %q prefix %w", target.Name, err)
	}

	return nil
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

	for _, segment := range strings.Split(prefix, "/") {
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
	Encryption sharedConstants.EncryptionProfile
	PQRaw      string
	X25519Raw  string
}

// selectRecipients validates the selected encryption profile and returns its
// recipients. Recipients from the non-selected profile are ignored with a
// warning so a leftover variable cannot silently change the profile.
func selectRecipients(args selectRecipientsArgs) ([]string, []string, error) {
	var selectedRaw string
	var selectedName string
	var ignoredRaw string
	var ignoredName string

	switch args.Encryption {
	case sharedConstants.EncryptionAgePQ:
		selectedRaw, selectedName = args.PQRaw, "AGE_PQ_RECIPIENTS"
		ignoredRaw, ignoredName = args.X25519Raw, "AGE_X25519_RECIPIENTS"
	case sharedConstants.EncryptionAgeX25519:
		selectedRaw, selectedName = args.X25519Raw, "AGE_X25519_RECIPIENTS"
		ignoredRaw, ignoredName = args.PQRaw, "AGE_PQ_RECIPIENTS"
	default:
		return nil, nil, fmt.Errorf("ENCRYPTION must be age-pq or age-x25519")
	}

	recipients := splitRecipients(selectedRaw)
	if len(recipients) == 0 {
		return nil, nil, fmt.Errorf("%s must contain at least one recipient", selectedName)
	}
	if err := recipient.Validate(recipient.ParseArgs{
		Profile:    args.Encryption,
		Recipients: recipients,
	}); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", selectedName, err)
	}

	var warnings []string
	if strings.TrimSpace(ignoredRaw) != "" {
		warnings = append(warnings, fmt.Sprintf(
			"%s is set but ignored because ENCRYPTION=%s",
			ignoredName,
			args.Encryption,
		))
	}

	return recipients, warnings, nil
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
