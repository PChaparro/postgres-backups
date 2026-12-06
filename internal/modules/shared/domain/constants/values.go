// Package constants defines stable values shared across modules.
package constants

import (
	"fmt"
	"strings"
)

// RetentionMaxDays is the maximum retention window accepted by configuration.
const RetentionMaxDays = 36500

// EncryptionProfile identifies a supported age encryption profile.
type EncryptionProfile string

const (
	// EncryptionAgePQ identifies the post-quantum age profile.
	EncryptionAgePQ EncryptionProfile = "age-pq"

	// EncryptionAgeX25519 identifies the classical age profile.
	EncryptionAgeX25519 EncryptionProfile = "age-x25519"
)

// ParseEncryptionProfile normalizes and validates an encryption profile.
func ParseEncryptionProfile(raw string) (EncryptionProfile, error) {
	profile := EncryptionProfile(strings.ToLower(strings.TrimSpace(raw)))

	switch profile {
	case EncryptionAgePQ, EncryptionAgeX25519:
		return profile, nil
	default:
		return "", fmt.Errorf("encryption profile must be age-pq or age-x25519")
	}
}

// Compression identifies a supported pg_dump compression mode.
type Compression string

const (
	// CompressionGzip selects pg_dump gzip compression.
	CompressionGzip Compression = "gzip"

	// CompressionZstd selects pg_dump zstd compression.
	CompressionZstd Compression = "zstd"

	// CompressionNone disables pg_dump compression.
	CompressionNone Compression = "none"
)

// ParseCompression normalizes and validates a compression mode.
func ParseCompression(raw string) (Compression, error) {
	compression := Compression(strings.ToLower(strings.TrimSpace(raw)))
	switch compression {
	case CompressionGzip, CompressionZstd, CompressionNone:
		return compression, nil
	default:
		return "", fmt.Errorf("compression must be gzip, zstd, or none")
	}
}

// StorageRole identifies the role of a storage target in a backup run.
type StorageRole string

const (
	// StorageRolePrimary commits a backup run.
	StorageRolePrimary StorageRole = "primary"

	// StorageRoleReplica receives a copy of a committed run.
	StorageRoleReplica StorageRole = "replica"
)

// StorageProvider identifies a supported object storage provider.
type StorageProvider string

const (
	// StorageProviderS3 identifies an S3-compatible target.
	StorageProviderS3 StorageProvider = "s3"
)

// Environment identifies the process runtime mode.
type Environment string

const (
	// EnvironmentDevelopment loads a local .env file.
	EnvironmentDevelopment Environment = "development"

	// EnvironmentProduction uses only the process environment.
	EnvironmentProduction Environment = "production"

	// EnvironmentTest is an isolated test mode.
	EnvironmentTest Environment = "test"
)

// ParseEnvironment normalizes and validates the runtime mode.
func ParseEnvironment(raw string) (Environment, error) {
	environment := Environment(strings.ToLower(strings.TrimSpace(raw)))
	switch environment {
	case EnvironmentDevelopment, EnvironmentProduction, EnvironmentTest:
		return environment, nil
	default:
		return "", fmt.Errorf("environment must be development, production, or test")
	}
}

// LogLevel identifies a supported structured log level.
type LogLevel string

const (
	// LogLevelDebug enables debug logs.
	LogLevelDebug LogLevel = "debug"

	// LogLevelInfo enables info logs.
	LogLevelInfo LogLevel = "info"

	// LogLevelWarn enables warning logs.
	LogLevelWarn LogLevel = "warn"

	// LogLevelError enables only error logs.
	LogLevelError LogLevel = "error"
)

// ParseLogLevel normalizes and validates a log level.
func ParseLogLevel(raw string) (LogLevel, error) {
	level := LogLevel(strings.ToLower(strings.TrimSpace(raw)))
	switch level {
	case LogLevelDebug, LogLevelInfo, LogLevelWarn, LogLevelError:
		return level, nil
	default:
		return "", fmt.Errorf("log level must be debug, info, warn, or error")
	}
}

// LogFormat identifies a supported structured log encoding.
type LogFormat string

const (
	// LogFormatJSON emits JSON logs.
	LogFormatJSON LogFormat = "json"

	// LogFormatText emits human-readable logs.
	LogFormatText LogFormat = "text"
)

// ParseLogFormat normalizes and validates a log format.
func ParseLogFormat(raw string) (LogFormat, error) {
	format := LogFormat(strings.ToLower(strings.TrimSpace(raw)))
	switch format {
	case LogFormatJSON, LogFormatText:
		return format, nil
	default:
		return "", fmt.Errorf("log format must be json or text")
	}
}
