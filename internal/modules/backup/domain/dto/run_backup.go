// Package dto contains backup application inputs and outputs.
package dto

import (
	"time"

	"github.com/PChaparro/postgres-backups/internal/modules/backup/domain/entities"
	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// RunBackupRequest describes one backup execution.
type RunBackupRequest struct {
	DatabaseURL string
	Compression domainConstants.Compression
	Encryption  domainConstants.EncryptionProfile
	Recipients  []string
	Prefix      string
	ToolVersion string
}

// RunBackupResult reports the committed primary backup.
type RunBackupResult struct {
	RunID          string
	Keys           entities.ObjectKeys
	PlaintextSize  int64
	CiphertextSize int64
	Duration       time.Duration
}
