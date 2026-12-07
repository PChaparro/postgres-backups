// Package dto contains verify application inputs and outputs.
package dto

import (
	"time"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// VerifyBackupRequest identifies one backup run to verify.
type VerifyBackupRequest struct {
	RunID          string
	Prefix         string
	Algorithm      domainConstants.EncryptionAlgorithm
	IdentityFile   string
	ExpectedSHA256 string
	AllowUntrusted bool
}

// VerifiedObject reports one authenticated object.
type VerifiedObject struct {
	Kind           string
	Key            string
	PlaintextSize  int64
	CiphertextSize int64
}

// VerifyBackupResult reports the verified run.
type VerifyBackupResult struct {
	RunID          string
	Objects        []VerifiedObject
	ManifestSHA256 string
	Trusted        bool
	Duration       time.Duration
}
