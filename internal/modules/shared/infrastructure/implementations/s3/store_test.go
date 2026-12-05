package s3

import (
	"testing"
)

func TestNewStoreValidation(t *testing.T) {
	valid := Config{
		Name:            "primary",
		Bucket:          "backups",
		Region:          "us-east-1",
		AccessKeyID:     "access-key",
		SecretAccessKey: "secret-key",
	}

	cases := []struct {
		name    string
		mutate  func(*Config)
		wantErr bool
	}{
		{name: "valid", mutate: func(*Config) {}},
		{name: "missing bucket", mutate: func(c *Config) { c.Bucket = "  " }, wantErr: true},
		{name: "missing region", mutate: func(c *Config) { c.Region = "" }, wantErr: true},
		{name: "missing access key id", mutate: func(c *Config) { c.AccessKeyID = "" }, wantErr: true},
		{name: "missing secret access key", mutate: func(c *Config) { c.SecretAccessKey = "" }, wantErr: true},
		{name: "relative endpoint", mutate: func(c *Config) { c.Endpoint = "localhost:9000" }, wantErr: true},
		{name: "absolute endpoint", mutate: func(c *Config) { c.Endpoint = "http://localhost:9000" }},
		{name: "unsupported scheme", mutate: func(c *Config) { c.Endpoint = "ftp://localhost:9000" }, wantErr: true},
		{name: "userinfo", mutate: func(c *Config) { c.Endpoint = "http://user:pass@localhost:9000" }, wantErr: true},
		{name: "query", mutate: func(c *Config) { c.Endpoint = "http://localhost:9000?x=1" }, wantErr: true},
		{name: "path", mutate: func(c *Config) { c.Endpoint = "http://localhost:9000/bucket" }, wantErr: true},
	}

	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			cfg := valid
			testCase.mutate(&cfg)

			store, err := NewStore(cfg)
			if testCase.wantErr {
				if err == nil {
					t.Fatal("expected an error")
				}
				if store != nil {
					t.Fatal("expected a nil store")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if store == nil {
				t.Fatal("expected a store")
			}
		})
	}
}
