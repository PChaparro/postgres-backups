package runid

import (
	"regexp"
	"testing"
	"time"
)

var runIDPattern = regexp.MustCompile(`^\d{8}T\d{6}Z-[0-9a-f]{8}$`)

func TestNew(t *testing.T) {
	fixed := time.Date(2026, time.December, 5, 8, 30, 0, 0, time.FixedZone("UTC-5", -5*60*60))

	got := New(fixed)

	if !runIDPattern.MatchString(got) {
		t.Fatalf("New() = %q, want pattern %s", got, runIDPattern)
	}
	if got[:16] != "20261205T133000Z" {
		t.Fatalf("timestamp prefix = %q, want 20261205T133000Z", got[:16])
	}
}

func TestNewIsUnique(t *testing.T) {
	seen := make(map[string]struct{}, 100)
	now := time.Date(2026, time.December, 5, 8, 30, 0, 0, time.UTC)

	for range 100 {
		id := New(now)
		if _, exists := seen[id]; exists {
			t.Fatalf("New() returned duplicate %q", id)
		}
		seen[id] = struct{}{}
	}
}
