package dto

import "time"

// ReplicateRequest describes one run repair.
type ReplicateRequest struct {
	RunID       string
	DryRun      bool
	Concurrency int
}

// ReconcileRequest describes one bounded reconciliation sweep.
type ReconcileRequest struct {
	Since       time.Duration
	Limit       int
	DryRun      bool
	Concurrency int
}

const (
	// ReplicaStatusComplete means the target already held every expected object.
	ReplicaStatusComplete = "complete"

	// ReplicaStatusRepaired means the target was missing objects and they were copied.
	ReplicaStatusRepaired = "repaired"

	// ReplicaStatusPlanned means a dry run identified objects to copy.
	ReplicaStatusPlanned = "planned"

	// ReplicaStatusFailed means the target could not be made complete.
	ReplicaStatusFailed = "failed"
)

// ReplicaTargetResult reports the outcome of one replica target.
type ReplicaTargetResult struct {
	Target         string   `json:"target"`
	Status         string   `json:"status"`
	ObjectsCopied  []string `json:"objects_copied"`
	ObjectsPending []string `json:"objects_pending"`
	BytesCopied    int64    `json:"bytes_copied"`
	Error          string   `json:"error,omitempty"`
}

// ReplicateRunResult reports the repair of one run across replica targets.
type ReplicateRunResult struct {
	RunID   string                `json:"run_id"`
	DryRun  bool                  `json:"dry_run"`
	Targets []ReplicaTargetResult `json:"targets"`
}

// HasFailures reports whether any replica target could not be repaired.
func (result ReplicateRunResult) HasFailures() bool {
	for _, target := range result.Targets {
		if target.Status == ReplicaStatusFailed {
			return true
		}
	}

	return false
}

// FailedTargets returns the names of the targets that could not be repaired.
func (result ReplicateRunResult) FailedTargets() []string {
	var failed []string
	for _, target := range result.Targets {
		if target.Status == ReplicaStatusFailed {
			failed = append(failed, target.Target)
		}
	}

	return failed
}

// ReconcileRunResult reports one discovered run during reconciliation.
type ReconcileRunResult struct {
	RunID       string                `json:"run_id"`
	ManifestKey string                `json:"manifest_key"`
	Targets     []ReplicaTargetResult `json:"targets"`
	Error       string                `json:"error,omitempty"`
}

// ReconcileResult reports the repaired runs in a reconciliation sweep.
type ReconcileResult struct {
	Since string               `json:"since"`
	Limit int                  `json:"limit"`
	Runs  []ReconcileRunResult `json:"runs"`
}

// HasFailures reports whether any replica target could not be repaired.
func (result ReconcileResult) HasFailures() bool {
	for _, run := range result.Runs {
		for _, target := range run.Targets {
			if target.Status == ReplicaStatusFailed {
				return true
			}
		}
	}

	return false
}

// HasSourceErrors reports whether any source run could not be read.
func (result ReconcileResult) HasSourceErrors() bool {
	for _, run := range result.Runs {
		if run.Error != "" {
			return true
		}
	}

	return false
}
