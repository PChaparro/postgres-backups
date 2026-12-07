// Package errors defines backup-specific sentinel errors.
package errors

import "errors"

var (
	// ErrInvalidConfig indicates that a configuration value is invalid.
	ErrInvalidConfig = errors.New("invalid configuration")

	// ErrBackupFailed indicates that the backup did not commit a primary run.
	ErrBackupFailed = errors.New("backup failed")

	// ErrManifestCommit indicates that the run data exists but the manifest
	// could not be committed.
	ErrManifestCommit = errors.New("manifest commit failed")

	// ErrInvalidBackup indicates that a backup run is missing, unreadable, or
	// internally inconsistent.
	ErrInvalidBackup = errors.New("invalid backup")
)
