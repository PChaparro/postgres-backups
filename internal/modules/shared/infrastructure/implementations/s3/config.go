package s3

import (
	"errors"
	"fmt"
	"strings"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/utils/endpoint"
)

// Config describes one S3-compatible object store.
type Config struct {
	// Name identifies the store in diagnostics.
	Name string

	// Bucket is the destination bucket.
	Bucket string

	// Region is the signing region.
	Region string

	// Endpoint overrides the default AWS endpoint when non-empty.
	Endpoint string

	// ForcePathStyle uses path-style addressing, required by some providers.
	ForcePathStyle bool

	// AccessKeyID is the static access key identifier.
	AccessKeyID string

	// SecretAccessKey is the static secret access key.
	SecretAccessKey string
}

// validate reports whether the required settings are present.
func (c Config) validate() error {
	if strings.TrimSpace(c.Bucket) == "" {
		return errors.New("s3: bucket is required")
	}
	if strings.TrimSpace(c.Region) == "" {
		return errors.New("s3: region is required")
	}
	if strings.TrimSpace(c.AccessKeyID) == "" {
		return errors.New("s3: access key id is required")
	}
	if strings.TrimSpace(c.SecretAccessKey) == "" {
		return errors.New("s3: secret access key is required")
	}
	if err := endpoint.Validate(c.Endpoint); err != nil {
		return fmt.Errorf("s3: endpoint %w", err)
	}

	return nil
}
