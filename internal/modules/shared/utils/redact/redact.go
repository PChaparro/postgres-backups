// Package redact removes secrets from values before they are logged.
package redact

import "net/url"

// URL returns a PostgreSQL URL with its password removed.
func URL(raw string) string {
	parsed, err := url.Parse(raw)
	if err != nil {
		return "<redacted-postgres-url>"
	}

	if parsed.User != nil {
		parsed.User = url.User(parsed.User.Username())
	}

	return parsed.String()
}
