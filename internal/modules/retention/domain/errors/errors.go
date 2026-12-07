// Package errors defines retention sentinel errors.
package errors

import "errors"

// ErrRetention marks retention listing or policy failures.
var ErrRetention = errors.New("retention failed")
