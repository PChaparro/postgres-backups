package manifest

import (
	"path"
	"strings"
)

const (
	databaseObjectName = "database.dump.enc"
	globalsObjectName  = "globals.sql.enc"
	manifestObjectName = "manifest.json.enc"
)

// ObjectKeys holds the storage keys produced by one backup run.
type ObjectKeys struct {
	// Base is the run prefix shared by every object.
	Base string

	// Database is the encrypted pg_dump custom archive.
	Database string

	// Globals is the encrypted pg_dumpall globals script.
	Globals string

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
		Globals:  path.Join(base, globalsObjectName),
		Manifest: path.Join(base, manifestObjectName),
	}
}

// ObjectKindForKey returns the manifest object kind for a storage key.
func ObjectKindForKey(key string) string {
	switch {
	case strings.HasSuffix(key, "/"+databaseObjectName) || key == databaseObjectName:
		return ObjectKindDatabase
	case strings.HasSuffix(key, "/"+globalsObjectName) || key == globalsObjectName:
		return ObjectKindGlobals
	case strings.HasSuffix(key, "/"+manifestObjectName) || key == manifestObjectName:
		return ObjectKindManifest
	default:
		return ObjectKindOther
	}
}

// RunPrefixFromManifestKey returns the run prefix for a canonical manifest key.
func RunPrefixFromManifestKey(key string) (string, bool) {
	suffix := "/" + manifestObjectName
	if !strings.HasSuffix(key, suffix) {
		return "", false
	}

	runPrefix := strings.TrimSuffix(key, suffix)
	if runPrefix == "" {
		return "", false
	}

	return runPrefix, true
}
