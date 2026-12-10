// Package gcs implements object storage against Google Cloud Storage.
package gcs

import (
	"errors"
	"fmt"
	"strings"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/endpoint"
)

// Config describes one Google Cloud Storage destination.
type Config struct {
	// Name identifies the store in diagnostics.
	Name string

	// Bucket is the destination bucket.
	Bucket string

	// Endpoint overrides the default GCS endpoint when non-empty.
	Endpoint string

	// CredentialsFile is the path to a service account JSON file.
	CredentialsFile string

	// CredentialsJSON is a service account JSON document.
	CredentialsJSON string

	// CredentialsADC uses Application Default Credentials.
	CredentialsADC bool
}

// validate reports whether the required settings are present.
func (c Config) validate() error {
	if strings.TrimSpace(c.Bucket) == "" {
		return errors.New("gcs: bucket is required")
	}
	if err := endpoint.Validate(c.Endpoint); err != nil {
		return fmt.Errorf("gcs: endpoint %w", err)
	}

	modes := 0
	if strings.TrimSpace(c.CredentialsFile) != "" {
		modes++
	}
	if strings.TrimSpace(c.CredentialsJSON) != "" {
		modes++
	}
	if c.CredentialsADC {
		modes++
	}
	if modes != 1 {
		return errors.New("gcs: exactly one credential mode is required")
	}

	return nil
}
