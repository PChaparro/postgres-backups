// Package entities defines retention rules.
package entities

import (
	"fmt"
	"time"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// Policy describes when completed runs may be deleted.
type Policy struct {
	// Enabled turns retention on or off.
	Enabled bool

	// Days is the minimum age of a deletable run.
	Days int

	// MinCount is the minimum number of complete runs to keep.
	MinCount int

	// DryRun reports planned deletions without deleting anything.
	DryRun bool
}

// Validate checks the policy when retention is enabled.
func (policy Policy) Validate() error {
	if !policy.Enabled {
		return nil
	}
	if policy.Days < 1 {
		return fmt.Errorf("retention days must be at least 1")
	}
	if policy.Days > sharedConstants.RetentionMaxDays {
		return fmt.Errorf("retention days must be at most %d", sharedConstants.RetentionMaxDays)
	}
	if policy.MinCount < 1 {
		return fmt.Errorf("retention minimum count must be at least 1")
	}

	return nil
}

// Cutoff returns the oldest timestamp that retention may delete.
func (policy Policy) Cutoff(now time.Time) time.Time {
	days := min(max(policy.Days, 0), sharedConstants.RetentionMaxDays)
	return now.UTC().Add(-time.Duration(days) * 24 * time.Hour)
}
