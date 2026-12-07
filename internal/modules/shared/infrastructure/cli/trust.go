package cli

import (
	"fmt"
	"strings"

	domainManifest "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/manifest"
)

// ManifestTrustArgs holds the effective provenance settings.
type ManifestTrustArgs struct {
	ExpectedSHA256 string
	AllowUntrusted bool
}

// ManifestTrust is the validated provenance policy.
type ManifestTrust struct {
	ExpectedSHA256 string
	AllowUntrusted bool
}

// EffectiveStringArgs holds a configured value and its CLI override.
type EffectiveStringArgs struct {
	Configured  string
	FlagValue   string
	FlagChanged bool
}

// EffectiveString returns the CLI flag value when it was explicitly set,
// otherwise the configured environment value.
func EffectiveString(args EffectiveStringArgs) string {
	if args.FlagChanged {
		return args.FlagValue
	}
	return args.Configured
}

// EffectiveBoolArgs holds a configured value and its CLI override.
type EffectiveBoolArgs struct {
	Configured  bool
	FlagValue   bool
	FlagChanged bool
}

// EffectiveBool returns the CLI flag value when it was explicitly set,
// otherwise the configured environment value.
func EffectiveBool(args EffectiveBoolArgs) bool {
	if args.FlagChanged {
		return args.FlagValue
	}
	return args.Configured
}

// ResolveManifestTrust requires a trusted manifest digest unless the caller
// explicitly opts into an untrusted read.
func ResolveManifestTrust(args ManifestTrustArgs) (ManifestTrust, error) {
	digest := strings.TrimSpace(args.ExpectedSHA256)
	if digest == "" {
		if args.AllowUntrusted {
			return ManifestTrust{AllowUntrusted: true}, nil
		}
		return ManifestTrust{}, fmt.Errorf(
			"trusted manifest SHA-256 is required; provide --manifest-sha256 or TRUSTED_MANIFEST_SHA256, or explicitly set --allow-untrusted-manifest",
		)
	}
	if err := domainManifest.ValidateSHA256(digest); err != nil {
		return ManifestTrust{}, fmt.Errorf("manifest SHA-256: %w", err)
	}

	return ManifestTrust{ExpectedSHA256: digest}, nil
}
