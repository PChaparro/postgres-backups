// Package runid generates sortable backup run identifiers.
package runid

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const timestampLayout = "20060102T150405Z"

// New returns a timestamp-prefixed run identifier with random entropy.
func New(now time.Time) string {
	var random [4]byte
	if _, err := rand.Read(random[:]); err != nil {
		panic(fmt.Sprintf("generating run id entropy: %v", err))
	}

	return now.UTC().Format(timestampLayout) + "-" + hex.EncodeToString(random[:])
}

// Validate checks that id has the timestamp and random suffix format produced
// by New.
func Validate(id string) error {
	const (
		timestampLength = 16
		suffixLength    = 8
		totalLength     = timestampLength + 1 + suffixLength
	)

	if len(id) != totalLength || id[timestampLength] != '-' {
		return fmt.Errorf("run ID must use the format <timestamp>-<8 lowercase hex characters>")
	}
	if _, err := time.Parse(timestampLayout, id[:timestampLength]); err != nil {
		return fmt.Errorf("run ID timestamp is invalid: %w", err)
	}
	for _, character := range id[timestampLength+1:] {
		if !strings.ContainsRune("0123456789abcdef", character) {
			return fmt.Errorf("run ID suffix must contain only lowercase hexadecimal characters")
		}
	}

	return nil
}

// Timestamp returns the UTC timestamp encoded in id.
func Timestamp(id string) (time.Time, error) {
	if err := Validate(id); err != nil {
		return time.Time{}, err
	}

	return time.Parse(timestampLayout, id[:len(timestampLayout)])
}
