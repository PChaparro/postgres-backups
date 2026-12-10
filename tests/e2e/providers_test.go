//go:build e2e

package e2e

import (
	"testing"

	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
)

// TestStorageProviderCoverage fails when a storage provider has no E2E target.
func TestStorageProviderCoverage(t *testing.T) {
	if len(config.AllStorageProviders) == 0 {
		t.Fatal("no storage providers are registered")
	}

	covered := map[config.StorageProvider]bool{
		config.StorageProviderS3:  true,
		config.StorageProviderGCS: true,
	}

	for _, provider := range config.AllStorageProviders {
		if !covered[provider] {
			t.Fatalf("storage provider %q has no E2E coverage; add a harness target for it", provider)
		}
	}
}
