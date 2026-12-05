// Package constants defines stable values shared by the backup module.
package constants

const (
	// ManifestSchemaVersion is the current encrypted manifest schema.
	ManifestSchemaVersion = 1

	// ObjectKindDatabase identifies the database dump object.
	ObjectKindDatabase = "database"

	// DumpFormatCustom identifies the pg_dump custom archive format.
	DumpFormatCustom = "custom"
)
