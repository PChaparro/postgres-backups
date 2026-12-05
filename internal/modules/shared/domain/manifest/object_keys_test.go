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
			wantDB:      "20261205T030000Z-a1b2c3d4/database.dump.age",
			wantGlobals: "20261205T030000Z-a1b2c3d4/globals.sql.age",
			wantManual:  "20261205T030000Z-a1b2c3d4/manifest.json.age",
		},
		{
			name:        "nested prefix is cleaned",
			prefix:      "/prod/app/",
			runID:       "20261205T030000Z-a1b2c3d4",
			wantBase:    "prod/app/20261205T030000Z-a1b2c3d4",
			wantDB:      "prod/app/20261205T030000Z-a1b2c3d4/database.dump.age",
			wantGlobals: "prod/app/20261205T030000Z-a1b2c3d4/globals.sql.age",
			wantManual:  "prod/app/20261205T030000Z-a1b2c3d4/manifest.json.age",
		},
		{
			name:        "root prefix behaves as empty",
			prefix:      "/",
			runID:       "run",
			wantBase:    "run",
			wantDB:      "run/database.dump.age",
			wantGlobals: "run/globals.sql.age",
			wantManual:  "run/manifest.json.age",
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
