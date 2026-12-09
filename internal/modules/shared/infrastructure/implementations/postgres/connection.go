package postgres

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	domainConstants "github.com/PChaparro/postgres-backups/internal/modules/shared/domain/constants"
)

// connectionSettings holds the PostgreSQL connection fields used to build the pg_dump child environment.
type connectionSettings struct {
	host     string
	port     string
	database string
	user     string
	password string
	sslMode  string
}

// parseDatabaseURL extracts connection settings from a postgres:// or postgresql:// URL.
func parseDatabaseURL(raw string) (connectionSettings, error) {
	if strings.TrimSpace(raw) == "" {
		return connectionSettings{}, errors.New("database URL is empty")
	}

	parsed, err := url.Parse(raw)
	if err != nil {
		// net/url errors can echo fragments of the raw URL, so do not wrap them.
		return connectionSettings{}, errors.New("invalid database URL")
	}

	scheme := strings.ToLower(parsed.Scheme)
	if scheme != "postgres" && scheme != "postgresql" {
		return connectionSettings{}, fmt.Errorf("database URL scheme must be postgres or postgresql, got %q", parsed.Scheme)
	}

	settings := connectionSettings{
		host:     parsed.Hostname(),
		port:     parsed.Port(),
		database: strings.TrimPrefix(parsed.Path, "/"),
		sslMode:  strings.ToLower(strings.TrimSpace(parsed.Query().Get("sslmode"))),
	}
	if parsed.User != nil {
		settings.user = parsed.User.Username()
		settings.password, _ = parsed.User.Password()
	}

	if settings.host == "" {
		return connectionSettings{}, errors.New("database URL is missing a host")
	}
	if settings.database == "" {
		return connectionSettings{}, errors.New("database URL is missing a database name")
	}

	return settings, nil
}

// buildChildEnvArgs describes one child environment construction.
type buildChildEnvArgs struct {
	parent       []string
	settings     connectionSettings
	passfilePath string
}

// buildChildEnv returns an allowlisted parent environment plus the pg_dump connection variables.
func buildChildEnv(args buildChildEnvArgs) []string {
	env := make([]string, 0, len(args.parent)+6)
	for _, entry := range args.parent {
		key, _, _ := strings.Cut(entry, "=")
		if !isAllowedChildEnvKey(key) {
			continue
		}
		env = append(env, entry)
	}

	if args.settings.host != "" {
		env = append(env, "PGHOST="+args.settings.host)
	}
	if args.settings.port != "" {
		env = append(env, "PGPORT="+args.settings.port)
	}
	if args.settings.database != "" {
		env = append(env, "PGDATABASE="+args.settings.database)
	}
	if args.settings.user != "" {
		env = append(env, "PGUSER="+args.settings.user)
	}
	if args.settings.sslMode != "" {
		env = append(env, "PGSSLMODE="+args.settings.sslMode)
	}
	if args.passfilePath != "" {
		env = append(env, "PGPASSFILE="+args.passfilePath)
	}

	return env
}

// isAllowedChildEnvKey reports whether key may be propagated from the parent
// environment to PostgreSQL tool processes. Only runtime, locale, certificate,
// and Windows system keys are allowed, so credentials and unrelated variables
// never reach the child.
func isAllowedChildEnvKey(key string) bool {
	switch key {
	case "PATH", "HOME", "TMPDIR", "TZ", "LANG", "LC_ALL", "LC_CTYPE",
		"SSL_CERT_FILE", "SSL_CERT_DIR",
		"PGSSLROOTCERT", "PGSSLCERT", "PGSSLKEY", "PGSSLCRL", "PGSSLCRLDIR",
		"SYSTEMROOT", "WINDIR":
		return true
	default:
		return false
	}
}

// passfileLine builds a pgpass line for settings, escaping backslashes and colons in every field.
func passfileLine(settings connectionSettings) (string, error) {
	fields := []string{
		settings.host,
		settings.port,
		settings.database,
		settings.user,
		settings.password,
	}
	escaped := make([]string, 0, len(fields))
	for _, field := range fields {
		value, err := escapePassfileField(field)
		if err != nil {
			return "", err
		}
		escaped = append(escaped, value)
	}

	return strings.Join(escaped, ":") + "\n", nil
}

// escapePassfileField escapes one value for use in a pgpass line.
func escapePassfileField(field string) (string, error) {
	if strings.ContainsAny(field, "\r\n") {
		return "", errors.New("pgpass field must not contain a newline")
	}

	field = strings.ReplaceAll(field, `\`, `\\`)
	field = strings.ReplaceAll(field, ":", `\:`)

	return field, nil
}

// createPassfile writes a mode 0600 pgpass file for settings and returns its absolute path.
func createPassfile(settings connectionSettings) (string, error) {
	line, err := passfileLine(settings)
	if err != nil {
		return "", err
	}

	file, err := os.CreateTemp("", "postgres-backups-pgpass-*")
	if err != nil {
		return "", fmt.Errorf("create pgpass file: %w", err)
	}
	path := file.Name()

	if err := file.Chmod(0o600); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("set pgpass file permissions: %w", err)
	}
	if _, err := file.WriteString(line); err != nil {
		_ = file.Close()
		_ = os.Remove(path)
		return "", fmt.Errorf("write pgpass file: %w", err)
	}
	if err := file.Close(); err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("close pgpass file: %w", err)
	}

	absolute, err := filepath.Abs(path)
	if err != nil {
		_ = os.Remove(path)
		return "", fmt.Errorf("resolve pgpass file path: %w", err)
	}

	return absolute, nil
}

// compressionArgument validates a compression mode and returns the pg_dump --compress value.
func compressionArgument(compression domainConstants.Compression) (string, error) {
	switch compression {
	case domainConstants.CompressionGzip:
		return "gzip:6", nil
	case domainConstants.CompressionZstd:
		return "zstd:3", nil
	case domainConstants.CompressionNone:
		return "none", nil
	default:
		return "", fmt.Errorf("unsupported compression %q: expected gzip, zstd, or none", compression)
	}
}
