package cli

import (
	"testing"

	"github.com/spf13/cobra"
)

func TestRetentionFlagOverrides(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		enabled  bool
		changed  bool
		days     int
		minCount int
		dryRun   bool
	}{
		{
			name:    "no flags",
			enabled: false,
			changed: false,
		},
		{
			name:    "enable only",
			args:    []string{"--retention-enabled=true"},
			enabled: true,
			changed: true,
		},
		{
			name:     "custom policy",
			args:     []string{"--retention-days=14", "--retention-min-count=3", "--retention-dry-run"},
			enabled:  false,
			days:     14,
			minCount: 3,
			dryRun:   true,
		},
		{
			name:    "disable explicitly",
			args:    []string{"--retention-enabled=false"},
			enabled: false,
			changed: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			command := &cobra.Command{Use: "test", RunE: func(*cobra.Command, []string) error { return nil }}
			values := registerRetentionFlags(command)
			command.SetArgs(test.args)
			if err := command.Execute(); err != nil {
				t.Fatalf("Execute() error = %v", err)
			}

			overrides := values.overrides(command)
			if (overrides.Enabled != nil) != test.changed {
				t.Fatalf("Enabled override set = %v, want %v", overrides.Enabled != nil, test.changed)
			}
			if overrides.Enabled != nil && *overrides.Enabled != test.enabled {
				t.Fatalf("Enabled = %v, want %v", *overrides.Enabled, test.enabled)
			}
			if overrides.Days != nil && *overrides.Days != test.days {
				t.Fatalf("Days = %d, want %d", *overrides.Days, test.days)
			}
			if overrides.MinCount != nil && *overrides.MinCount != test.minCount {
				t.Fatalf("MinCount = %d, want %d", *overrides.MinCount, test.minCount)
			}
			if overrides.DryRun != nil && *overrides.DryRun != test.dryRun {
				t.Fatalf("DryRun = %v, want %v", *overrides.DryRun, test.dryRun)
			}
			if len(test.args) == 0 {
				if overrides.Days != nil || overrides.MinCount != nil || overrides.DryRun != nil {
					t.Fatal("unexpected retention overrides without flags")
				}
			}
		})
	}
}
