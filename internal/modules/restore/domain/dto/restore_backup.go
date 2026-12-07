// Package dto contains restore application inputs and outputs.
package dto

import (
	"time"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// RestoreBackupRequest identifies one committed run and its target.
type RestoreBackupRequest struct {
	RunID          string
	Prefix         string
	Algorithm      domainConstants.EncryptionAlgorithm
	IdentityFile   string
	ExpectedSHA256 string
	AllowUntrusted bool
	DatabaseURL    string
	Jobs           int
}

// RestoreBackupResult reports the restored run.
type RestoreBackupResult struct {
	RunID          string
	Objects        []string
	Jobs           int
	ManifestSHA256 string
	Trusted        bool
	Duration       time.Duration
}
