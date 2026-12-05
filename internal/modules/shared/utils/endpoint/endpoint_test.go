package endpoint

import "testing"

func TestValidate(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		wantErr bool
	}{
		{name: "empty uses provider default", raw: ""},
		{name: "https origin", raw: "https://s3.example.com"},
		{name: "http origin with port", raw: "http://localhost:9000"},
		{name: "trailing slash", raw: "https://s3.example.com/"},
		{name: "ipv6 origin", raw: "http://[::1]:9000"},
		{name: "unsupported scheme", raw: "ftp://s3.example.com", wantErr: true},
		{name: "missing scheme", raw: "localhost:9000", wantErr: true},
		{name: "missing host", raw: "https://", wantErr: true},
		{name: "userinfo", raw: "https://user:pass@s3.example.com", wantErr: true},
		{name: "query", raw: "https://s3.example.com?token=value", wantErr: true},
		{name: "fragment", raw: "https://s3.example.com#fragment", wantErr: true},
		{name: "path", raw: "https://s3.example.com/bucket", wantErr: true},
		{name: "invalid port", raw: "https://s3.example.com:99999", wantErr: true},
		{name: "malformed port", raw: "https://s3.example.com:not-a-port", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			err := Validate(test.raw)
			if test.wantErr && err == nil {
				t.Fatal("Validate() error = nil, want an error")
			}
			if !test.wantErr && err != nil {
				t.Fatalf("Validate() error = %v", err)
			}
		})
	}
}
