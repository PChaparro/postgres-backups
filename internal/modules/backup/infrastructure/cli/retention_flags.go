package cli

import (
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
	"github.com/spf13/cobra"
)

const (
	retentionEnabledFlag  = "retention-enabled"
	retentionDaysFlag     = "retention-days"
	retentionMinCountFlag = "retention-min-count"
	retentionDryRunFlag   = "retention-dry-run"
)

// retentionFlagValues holds the values bound to the shared retention flags.
type retentionFlagValues struct {
	Enabled  bool
	Days     int
	MinCount int
	DryRun   bool
}

// registerRetentionFlags adds the retention override flags to a command. The
// defaults mirror the environment defaults; only explicitly changed flags
// override the configuration loaded from the environment.
func registerRetentionFlags(command *cobra.Command) *retentionFlagValues {
	values := &retentionFlagValues{
		Enabled:  true,
		Days:     30,
		MinCount: 7,
	}

	flags := command.Flags()
	flags.BoolVar(&values.Enabled, retentionEnabledFlag, values.Enabled, "enable retention after a successful operation")
	flags.IntVar(&values.Days, retentionDaysFlag, values.Days, "minimum age in days before a complete run can be deleted")
	flags.IntVar(&values.MinCount, retentionMinCountFlag, values.MinCount, "minimum number of newest complete runs to keep")
	flags.BoolVar(&values.DryRun, retentionDryRunFlag, false, "report planned deletions without deleting objects")

	return values
}

// overrides returns the retention values explicitly set on the command line.
func (values *retentionFlagValues) overrides(command *cobra.Command) config.RetentionOverrides {
	flags := command.Flags()
	var overrides config.RetentionOverrides
	if flags.Changed(retentionEnabledFlag) {
		overrides.Enabled = &values.Enabled
	}
	if flags.Changed(retentionDaysFlag) {
		overrides.Days = &values.Days
	}
	if flags.Changed(retentionMinCountFlag) {
		overrides.MinCount = &values.MinCount
	}
	if flags.Changed(retentionDryRunFlag) {
		overrides.DryRun = &values.DryRun
	}

	return overrides
}
