package postgres

import "testing"

func TestValidateGlobalsStderr(t *testing.T) {
	tests := []struct {
		name    string
		stderr  string
		wantErr bool
	}{
		{
			name: "empty stderr",
		},
		{
			name:   "duplicate role",
			stderr: `ERROR:  role "app_readonly" already exists`,
		},
		{
			name:   "duplicate quoted role",
			stderr: `ERROR:  role "role ""quoted""" already exists`,
		},
		{
			name: "duplicate roles with notices",
			stderr: `NOTICE:  role "app_readonly" already exists, skipping
ERROR:  role "app_writer" already exists
WARNING:  role "e2e_source" already exists`,
		},
		{
			name:    "unexpected error",
			stderr:  `ERROR:  permission denied for table app.customers`,
			wantErr: true,
		},
		{
			name:    "fatal error",
			stderr:  `FATAL:  database "example" does not exist`,
			wantErr: true,
		},
		{
			name: "duplicate role mixed with unexpected error",
			stderr: `ERROR:  role "app_readonly" already exists
ERROR:  permission denied for table app.customers`,
			wantErr: true,
		},
		{
			name:    "truncated stderr",
			stderr:  "ERROR:  role \"app_readonly\" already exists\n[stderr truncated]",
			wantErr: true,
		},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := validateGlobalsStderr(test.stderr)
			if test.wantErr && err == nil {
				t.Fatal("validateGlobalsStderr() returned nil, want error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("validateGlobalsStderr() returned %v, want nil", err)
			}
		})
	}
}
