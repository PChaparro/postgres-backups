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

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		id      string
		wantErr bool
	}{
		{name: "generated", id: New(time.Date(2026, time.December, 5, 8, 30, 0, 0, time.UTC))},
		{name: "fixed", id: "20261205T030000Z-a1b2c3d4"},
		{name: "empty", id: "", wantErr: true},
		{name: "missing suffix", id: "20261205T030000Z", wantErr: true},
		{name: "wrong separator", id: "20261205T030000Z_a1b2c3d4", wantErr: true},
		{name: "uppercase suffix", id: "20261205T030000Z-A1B2C3D4", wantErr: true},
		{name: "non hexadecimal suffix", id: "20261205T030000Z-zzzzzzzz", wantErr: true},
		{name: "short suffix", id: "20261205T030000Z-a1b2c3d", wantErr: true},
		{name: "long suffix", id: "20261205T030000Z-a1b2c3d4e", wantErr: true},
		{name: "invalid month", id: "20261305T030000Z-a1b2c3d4", wantErr: true},
		{name: "invalid time", id: "20261205T250000Z-a1b2c3d4", wantErr: true},
		{name: "missing timezone", id: "20261205T030000-a1b2c3d4", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := Validate(test.id)
			if test.wantErr && err == nil {
				t.Fatal("Validate() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}

func TestTimestamp(t *testing.T) {
	got, err := Timestamp("20261205T030000Z-a1b2c3d4")
	if err != nil {
		t.Fatalf("Timestamp() error = %v", err)
	}
	want := time.Date(2026, time.December, 5, 3, 0, 0, 0, time.UTC)
	if !got.Equal(want) {
		t.Fatalf("Timestamp() = %s, want %s", got, want)
	}
	if _, err := Timestamp("invalid"); err == nil {
		t.Fatal("Timestamp() error = nil, want an error")
	}
}
