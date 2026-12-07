package cli

import "testing"

const testRunID = "20261205T030000Z-a1b2c3d4"

func TestValidateRestoreArgs(t *testing.T) {
	tests := []struct {
		name    string
		args    runRestoreArgs
		wantErr bool
	}{
		{
			name: "valid minimum jobs",
			args: runRestoreArgs{
				RunID:     testRunID,
				Jobs:      1,
				Confirmed: true,
			},
		},
		{
			name: "valid maximum jobs",
			args: runRestoreArgs{
				RunID:     testRunID,
				Jobs:      64,
				Confirmed: true,
			},
		},
		{
			name: "jobs below range",
			args: runRestoreArgs{
				RunID:     testRunID,
				Jobs:      0,
				Confirmed: true,
			},
			wantErr: true,
		},
		{
			name: "jobs above range",
			args: runRestoreArgs{
				RunID:     testRunID,
				Jobs:      65,
				Confirmed: true,
			},
			wantErr: true,
		},
		{
			name: "missing confirmation",
			args: runRestoreArgs{
				RunID: testRunID,
				Jobs:  1,
			},
			wantErr: true,
		},
		{
			name: "invalid run ID",
			args: runRestoreArgs{
				RunID:     "invalid",
				Jobs:      1,
				Confirmed: true,
			},
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateRestoreArgs(test.args)
			if test.wantErr && err == nil {
				t.Fatal("validateRestoreArgs() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("validateRestoreArgs() error = %v", err)
			}
		})
	}
}
