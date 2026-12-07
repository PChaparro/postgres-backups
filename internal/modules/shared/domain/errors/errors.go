// Package errors defines cross-cutting domain sentinel errors.
package errors

import "errors"

// ErrObjectNotFound indicates that a requested storage object does not exist.
var ErrObjectNotFound = errors.New("object not found")

// ErrManifestTrust indicates that a backup manifest did not match the trusted digest.
var ErrManifestTrust = errors.New("manifest trust validation failed")

// ErrInvalidManifest indicates that a backup manifest is malformed or inconsistent.
var ErrInvalidManifest = errors.New("invalid manifest")
