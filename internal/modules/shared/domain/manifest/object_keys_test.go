package manifest

import "testing"

func TestNewObjectKeys(t *testing.T) {
	tests := []struct {
		name        string
		prefix      string
		runID       string
		wantBase    string
		wantDB      string
		wantGlobals string
		wantManual  string
	}{
		{
			name:        "empty prefix",
			runID:       "20261205T030000Z-a1b2c3d4",
			wantBase:    "20261205T030000Z-a1b2c3d4",
			wantDB:      "20261205T030000Z-a1b2c3d4/database.dump.enc",
			wantGlobals: "20261205T030000Z-a1b2c3d4/globals.sql.enc",
			wantManual:  "20261205T030000Z-a1b2c3d4/manifest.json.enc",
		},
		{
			name:        "nested prefix is cleaned",
			prefix:      "/prod/app/",
			runID:       "20261205T030000Z-a1b2c3d4",
			wantBase:    "prod/app/20261205T030000Z-a1b2c3d4",
			wantDB:      "prod/app/20261205T030000Z-a1b2c3d4/database.dump.enc",
			wantGlobals: "prod/app/20261205T030000Z-a1b2c3d4/globals.sql.enc",
			wantManual:  "prod/app/20261205T030000Z-a1b2c3d4/manifest.json.enc",
		},
		{
			name:        "root prefix behaves as empty",
			prefix:      "/",
			runID:       "run",
			wantBase:    "run",
			wantDB:      "run/database.dump.enc",
			wantGlobals: "run/globals.sql.enc",
			wantManual:  "run/manifest.json.enc",
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			keys := NewObjectKeys(NewObjectKeysArgs{Prefix: test.prefix, RunID: test.runID})

			if keys.Base != test.wantBase {
				t.Fatalf("Base = %q, want %q", keys.Base, test.wantBase)
			}
			if keys.Database != test.wantDB {
				t.Fatalf("Database = %q, want %q", keys.Database, test.wantDB)
			}
			if keys.Globals != test.wantGlobals {
				t.Fatalf("Globals = %q, want %q", keys.Globals, test.wantGlobals)
			}
			if keys.Manifest != test.wantManual {
				t.Fatalf("Manifest = %q, want %q", keys.Manifest, test.wantManual)
			}
		})
	}
}

func TestObjectKindForKey(t *testing.T) {
	tests := []struct {
		name string
		key  string
		want string
	}{
		{name: "database with prefix", key: "backup/run/database.dump.enc", want: ObjectKindDatabase},
		{name: "database at root", key: "database.dump.enc", want: ObjectKindDatabase},
		{name: "globals with prefix", key: "backup/run/globals.sql.enc", want: ObjectKindGlobals},
		{name: "manifest with prefix", key: "backup/run/manifest.json.enc", want: ObjectKindManifest},
		{name: "unknown object", key: "backup/run/extra.bin", want: ObjectKindOther},
		{name: "empty key", key: "", want: ObjectKindOther},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			if got := ObjectKindForKey(test.key); got != test.want {
				t.Fatalf("ObjectKindForKey(%q) = %q, want %q", test.key, got, test.want)
			}
		})
	}
}

func TestRunPrefixFromManifestKey(t *testing.T) {
	tests := []struct {
		name   string
		key    string
		want   string
		wantOK bool
	}{
		{name: "nested prefix", key: "backup/run/manifest.json.enc", want: "backup/run", wantOK: true},
		{name: "empty prefix", key: "manifest.json.enc", wantOK: false},
		{name: "database key", key: "backup/run/database.dump.enc", wantOK: false},
		{name: "old manifest key", key: "backup/run/manifest.json.age", wantOK: false},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			got, ok := RunPrefixFromManifestKey(test.key)
			if got != test.want || ok != test.wantOK {
				t.Fatalf("RunPrefixFromManifestKey(%q) = (%q, %t), want (%q, %t)", test.key, got, ok, test.want, test.wantOK)
			}
		})
	}
}
