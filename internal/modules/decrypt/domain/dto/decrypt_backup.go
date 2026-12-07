// Package dto contains decrypt application inputs and outputs.
package dto

import (
	"io"
	"time"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// DecryptBackupRequest identifies one encrypted object and its destination.
type DecryptBackupRequest struct {
	RunID          string
	Prefix         string
	Algorithm      domainConstants.EncryptionAlgorithm
	IdentityFile   string
	ExpectedSHA256 string
	AllowUntrusted bool
	Object         string
	OutputPath     string
	Stdout         io.Writer
	Force          bool
}

// DecryptBackupResult reports one decrypted object.
type DecryptBackupResult struct {
	RunID          string
	Object         string
	Key            string
	Size           int64
	ManifestSHA256 string
	Trusted        bool
	Duration       time.Duration
}
