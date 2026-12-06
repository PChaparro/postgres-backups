package entities

import (
	"testing"
	"time"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

func TestPolicyValidate(t *testing.T) {
	tests := []struct {
		name    string
		policy  Policy
		wantErr bool
	}{
		{name: "disabled ignores limits", policy: Policy{Enabled: false}},
		{name: "valid minimum", policy: Policy{Enabled: true, Days: 1, MinCount: 1}},
		{name: "valid maximum days", policy: Policy{Enabled: true, Days: sharedConstants.RetentionMaxDays, MinCount: 1}},
		{name: "days above maximum", policy: Policy{Enabled: true, Days: sharedConstants.RetentionMaxDays + 1, MinCount: 1}, wantErr: true},
		{name: "days below minimum", policy: Policy{Enabled: true, Days: 0, MinCount: 1}, wantErr: true},
		{name: "minimum count below one", policy: Policy{Enabled: true, Days: 1, MinCount: 0}, wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := test.policy.Validate()
			if test.wantErr && err == nil {
				t.Fatal("Validate() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestPolicyCutoff(t *testing.T) {
	now := time.Date(2026, time.December, 5, 12, 0, 0, 0, time.UTC)
	maximum := Policy{Days: sharedConstants.RetentionMaxDays}.Cutoff(now)
	want := now.Add(-time.Duration(sharedConstants.RetentionMaxDays) * 24 * time.Hour)
	if !maximum.Equal(want) {
		t.Fatalf("Cutoff(max) = %s, want %s", maximum, want)
	}
	if !maximum.Before(now) {
		t.Fatalf("Cutoff(max) = %s, want a time before now", maximum)
	}
}
