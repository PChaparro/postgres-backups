package s3

import (
	"errors"
	"strings"
	"testing"
)

// fakeProviderError simulates an AWS SDK error that embeds request details.
type fakeProviderError struct {
	code    string
	status  int
	message string
}

func (err fakeProviderError) Error() string {
	return err.message
}

func (err fakeProviderError) ErrorCode() string {
	return err.code
}

func (err fakeProviderError) HTTPStatusCode() int {
	return err.status
}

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

func TestSanitizeErrorHidesProviderRequestDetails(t *testing.T) {
	cause := fakeProviderError{
		code:    "AccessDenied",
		status:  403,
		message: `Get "https://minio.example/backups/key?X-Amz-Signature=secret": denied`,
	}

	err := sanitizeError(sanitizeErrorArgs{
		Operation: "get",
		Subject:   "backups/key",
		Err:       cause,
	})
	if err == nil {
		t.Fatal("sanitizeError() error = nil, want an error")
	}

	message := err.Error()
	for _, forbidden := range []string{"https://", "minio.example", "X-Amz-Signature"} {
		if strings.Contains(message, forbidden) {
			t.Fatalf("sanitized error %q contains %q", message, forbidden)
		}
	}
	for _, expected := range []string{"get", "backups/key", "AccessDenied", "HTTP 403"} {
		if !strings.Contains(message, expected) {
			t.Fatalf("sanitized error %q does not contain %q", message, expected)
		}
	}
	if !errors.Is(err, cause) {
		t.Fatal("sanitized error does not preserve the original cause")
	}
}

func TestSanitizeErrorHidesTransportURL(t *testing.T) {
	cause := errors.New(`Get "https://minio.example/backups/key": dial tcp: connection refused`)

	err := sanitizeError(sanitizeErrorArgs{
		Operation: "list",
		Subject:   "backups/",
		Err:       cause,
	})
	if err == nil {
		t.Fatal("sanitizeError() error = nil, want an error")
	}
	if strings.Contains(err.Error(), "https://") {
		t.Fatalf("sanitized error %q contains a URL", err.Error())
	}
	if !errors.Is(err, cause) {
		t.Fatal("sanitized error does not preserve the original cause")
	}
}
