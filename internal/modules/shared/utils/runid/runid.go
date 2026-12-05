// Package runid generates sortable backup run identifiers.
package runid

import (
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"time"
)

// New returns a timestamp-prefixed run identifier with random entropy.
func New(now time.Time) string {
	var random [4]byte
	if _, err := rand.Read(random[:]); err != nil {
		panic(fmt.Sprintf("generating run id entropy: %v", err))
	}

	return now.UTC().Format("20060102T150405Z") + "-" + hex.EncodeToString(random[:])
}
