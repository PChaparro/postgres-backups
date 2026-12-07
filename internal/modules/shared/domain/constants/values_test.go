package constants

import "testing"

func TestParseEncryptionAlgorithm(t *testing.T) {
	tests := []struct {
		raw     string
		want    EncryptionAlgorithm
		wantErr bool
	}{
		{raw: "ml-kem-768-x25519", want: EncryptionMLKEM768X25519},
		{raw: " X25519 ", want: EncryptionX25519},
		{raw: "age-pq", wantErr: true},
		{raw: "aes", wantErr: true},
		{raw: "", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.raw, func(t *testing.T) {
			got, err := ParseEncryptionAlgorithm(test.raw)
			if test.wantErr {
				if err == nil {
					t.Fatal("ParseEncryptionAlgorithm() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseEncryptionAlgorithm() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("ParseEncryptionAlgorithm() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestParseCompression(t *testing.T) {
	tests := []struct {
		raw     string
		want    Compression
		wantErr bool
	}{
		{raw: "gzip", want: CompressionGzip},
		{raw: " ZSTD ", want: CompressionZstd},
		{raw: "none", want: CompressionNone},
		{raw: "lz4", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.raw, func(t *testing.T) {
			got, err := ParseCompression(test.raw)
			if test.wantErr {
				if err == nil {
					t.Fatal("ParseCompression() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseCompression() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("ParseCompression() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestParseEnvironment(t *testing.T) {
	tests := []struct {
		raw     string
		want    Environment
		wantErr bool
	}{
		{raw: "development", want: EnvironmentDevelopment},
		{raw: " PRODUCTION ", want: EnvironmentProduction},
		{raw: "test", want: EnvironmentTest},
		{raw: "staging", wantErr: true},
	}

	for _, test := range tests {
		t.Run(test.raw, func(t *testing.T) {
			got, err := ParseEnvironment(test.raw)
			if test.wantErr {
				if err == nil {
					t.Fatal("ParseEnvironment() error = nil, want an error")
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseEnvironment() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("ParseEnvironment() = %q, want %q", got, test.want)
			}
		})
	}
}

func TestParseLogSettings(t *testing.T) {
	for _, test := range []struct {
		raw  string
		want LogLevel
	}{
		{raw: "debug", want: LogLevelDebug},
		{raw: " INFO ", want: LogLevelInfo},
		{raw: "warn", want: LogLevelWarn},
		{raw: "error", want: LogLevelError},
	} {
		t.Run("level "+test.raw, func(t *testing.T) {
			got, err := ParseLogLevel(test.raw)
			if err != nil {
				t.Fatalf("ParseLogLevel() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("ParseLogLevel() = %q, want %q", got, test.want)
			}
		})
	}
	if _, err := ParseLogLevel("trace"); err == nil {
		t.Fatal("ParseLogLevel() error = nil, want an error")
	}

	for _, test := range []struct {
		raw  string
		want LogFormat
	}{
		{raw: "json", want: LogFormatJSON},
		{raw: " TEXT ", want: LogFormatText},
	} {
		t.Run("format "+test.raw, func(t *testing.T) {
			got, err := ParseLogFormat(test.raw)
			if err != nil {
				t.Fatalf("ParseLogFormat() error = %v", err)
			}
			if got != test.want {
				t.Fatalf("ParseLogFormat() = %q, want %q", got, test.want)
			}
		})
	}
	if _, err := ParseLogFormat("xml"); err == nil {
		t.Fatal("ParseLogFormat() error = nil, want an error")
	}
}
