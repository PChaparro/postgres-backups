// Package errors defines restore-specific sentinel errors.
package errors

import "errors"

// ErrRestoreFailed indicates that a restore did not complete.
var ErrRestoreFailed = errors.New("restore failed")
