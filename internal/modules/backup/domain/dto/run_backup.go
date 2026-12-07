// Package dto contains backup application inputs and outputs.
package dto

import (
	"time"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
)

// RunBackupRequest describes one backup execution.
type RunBackupRequest struct {
	DatabaseURL    string
	Compression    domainConstants.Compression
	Encryption     domainConstants.EncryptionAlgorithm
	Recipients     []string
	Prefix         string
	ToolVersion    string
	IncludeGlobals bool
}

// BackupObjectResult reports one committed encrypted object.
type BackupObjectResult struct {
	Kind           string
	Key            string
	PlaintextSize  int64
	CiphertextSize int64
}

// RunBackupResult reports the committed primary backup.
type RunBackupResult struct {
	RunID          string
	Keys           domainManifest.ObjectKeys
	Objects        []BackupObjectResult
	Replicas       []ReplicaTargetResult
	ManifestSHA256 string
	Duration       time.Duration
}

// HasReplicaFailures reports whether any replica could not be completed.
func (result RunBackupResult) HasReplicaFailures() bool {
	for _, replica := range result.Replicas {
		if replica.Status == ReplicaStatusFailed {
			return true
		}
	}

	return false
}
