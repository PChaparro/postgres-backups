package cli

import (
	"testing"
	"time"

	sharedConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
	"github.com/PChaparro/postgres-backups/internal/modules/shared/infrastructure/config"
)

func TestSelectReplicationTargets(t *testing.T) {
	replicas := []config.StorageTarget{
		{Name: "replica-a", Role: sharedConstants.StorageRoleReplica},
		{Name: "replica-b", Role: sharedConstants.StorageRoleReplica},
	}

	tests := []struct {
		name      string
		targets   []config.StorageTarget
		selected  string
		wantCount int
		wantErr   bool
	}{
		{name: "all replicas", targets: replicas, wantCount: 2},
		{name: "named replica", targets: replicas, selected: "replica-b", wantCount: 1},
		{name: "no replicas", wantErr: true},
		{name: "unknown replica", targets: replicas, selected: "missing", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			selected, err := selectReplicationTargets(selectReplicationTargetsArgs{
				Targets: test.targets,
				Name:    test.selected,
			})
			if test.wantErr {
				if err == nil {
					t.Fatal("selectReplicationTargets() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("selectReplicationTargets() error = %v", err)
			}
			if len(selected) != test.wantCount {
				t.Fatalf("selected = %d, want %d", len(selected), test.wantCount)
			}
		})
	}
}

func TestParseReconcileSince(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		want    time.Duration
		wantErr bool
	}{
		{name: "days", raw: "7d", want: 7 * 24 * time.Hour},
		{name: "hours", raw: "24h", want: 24 * time.Hour},
		{name: "zero days", raw: "0d", wantErr: true},
		{name: "negative days", raw: "-1d", wantErr: true},
		{name: "invalid", raw: "week", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, err := parseReconcileSince(test.raw)
			if test.wantErr {
				if err == nil {
					t.Fatal("parseReconcileSince() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("parseReconcileSince() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("parseReconcileSince() = %v, want %v", got, test.want)
			}
		})
	}
}
