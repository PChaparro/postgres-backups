// Package endpoint validates object storage endpoint URLs.
package endpoint

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
)

// RequireSecureArgs holds the inputs for RequireSecure.
type RequireSecureArgs struct {
	Raw           string
	AllowInsecure bool
}

// RequireSecure rejects plaintext HTTP endpoints unless insecure transport is
// explicitly allowed. Empty values use the provider's default HTTPS endpoint.
func RequireSecure(args RequireSecureArgs) error {
	if args.AllowInsecure || args.Raw == "" {
		return nil
	}

	parsed, err := url.Parse(args.Raw)
	if err != nil {
		return errors.New("must be a valid URL")
	}
	if parsed.Scheme == "http" {
		return errors.New("must use https unless --allow-insecure-transport or ALLOW_INSECURE_TRANSPORT=true is set")
	}

	return nil
}

// Validate accepts only origin-style HTTP(S) endpoints. Empty values are
// allowed because they mean the provider's default endpoint.
func Validate(raw string) error {
	return validateURL(validateURLArgs{Raw: raw})
}

// ValidateServiceURL accepts HTTP(S) service URLs that may include a path.
// Empty values use the provider's default endpoint. Azure Blob Storage needs
// the path form for emulators and private endpoints.
func ValidateServiceURL(raw string) error {
	return validateURL(validateURLArgs{Raw: raw, AllowPath: true})
}

// validateURLArgs holds the inputs for validateURL.
type validateURLArgs struct {
	Raw       string
	AllowPath bool
}

// validateURL checks a provider endpoint, optionally allowing a path.
func validateURL(args validateURLArgs) error {
	raw := args.Raw
	if raw == "" {
		return nil
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		return errors.New("must be a valid URL")
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return errors.New("must use the http or https scheme")
	}
	if parsed.User != nil {
		return errors.New("must not contain user information")
	}
	if parsed.Hostname() == "" {
		return errors.New("must include a host")
	}
	if parsed.RawQuery != "" || parsed.ForceQuery {
		return errors.New("must not contain a query string")
	}
	if parsed.Fragment != "" {
		return errors.New("must not contain a fragment")
	}
	if !args.AllowPath && parsed.Path != "" && parsed.Path != "/" {
		return errors.New("must not contain a path")
	}
	if port := parsed.Port(); port != "" {
		number, err := strconv.Atoi(port)
		if err != nil || number < 1 || number > 65535 {
			return fmt.Errorf("port %q is invalid", port)
		}
	}

	return nil
}
