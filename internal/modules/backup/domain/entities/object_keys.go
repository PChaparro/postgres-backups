// Package entities defines the backup domain entities.
package entities

import (
	"path"
	"strings"
)

const (
	databaseObjectName = "database.dump.age"
	manifestObjectName = "manifest.json.age"
)

// ObjectKeys holds the storage keys produced by one backup run.
type ObjectKeys struct {
	// Base is the run prefix shared by every object.
	Base string

	// Database is the encrypted pg_dump custom archive.
	Database string

	// Manifest is the encrypted commit marker.
	Manifest string
}

// NewObjectKeysArgs holds the inputs for NewObjectKeys.
type NewObjectKeysArgs struct {
	// Prefix is the target prefix shared by every run.
	Prefix string

	// RunID identifies one backup execution.
	RunID string
}

// NewObjectKeys builds the object keys for one run.
func NewObjectKeys(args NewObjectKeysArgs) ObjectKeys {
	base := args.RunID
	if cleanedPrefix := strings.Trim(args.Prefix, "/"); cleanedPrefix != "" {
		base = path.Join(cleanedPrefix, args.RunID)
	}

	return ObjectKeys{
		Base:     base,
		Database: path.Join(base, databaseObjectName),
		Manifest: path.Join(base, manifestObjectName),
	}
}
