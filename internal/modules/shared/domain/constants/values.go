// Package constants defines stable values shared across modules.
package constants

import (
	"fmt"
	"slices"
	"strings"
)

// RetentionMaxDays is the maximum retention window accepted by configuration.
const RetentionMaxDays = 36500

// EncryptionAlgorithm identifies a supported encryption algorithm.
type EncryptionAlgorithm string

const (
	// EncryptionMLKEM768X25519 identifies the post-quantum ML-KEM-768 + X25519 algorithm.
	EncryptionMLKEM768X25519 EncryptionAlgorithm = "ml-kem-768-x25519"

	// EncryptionX25519 identifies the classical X25519 algorithm.
	EncryptionX25519 EncryptionAlgorithm = "x25519"
)

// AllEncryptionAlgorithms lists every supported encryption algorithm.
var AllEncryptionAlgorithms = []EncryptionAlgorithm{
	EncryptionMLKEM768X25519,
	EncryptionX25519,
}

// ParseEncryptionAlgorithm normalizes and validates an encryption algorithm.
func ParseEncryptionAlgorithm(raw string) (EncryptionAlgorithm, error) {
	algorithm := EncryptionAlgorithm(strings.ToLower(strings.TrimSpace(raw)))
	if slices.Contains(AllEncryptionAlgorithms, algorithm) {
		return algorithm, nil
	}
	return "", fmt.Errorf("encryption algorithm must be ml-kem-768-x25519 or x25519")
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
