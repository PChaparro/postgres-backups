//go:build e2e

package harness

import (
	"maps"
	"os"
)

func baseEnv(overrides map[string]string) []string {
	environment := map[string]string{
		"PATH":   os.Getenv("PATH"),
		"HOME":   os.Getenv("HOME"),
		"TMPDIR": firstNonEmpty(os.Getenv("TMPDIR"), "/tmp"),
		"LANG":   "C",
		"TZ":     "UTC",
	}
	maps.Copy(environment, overrides)

	result := make([]string, 0, len(environment))
	for key, value := range environment {
		if value != "" {
			result = append(result, key+"="+value)
		}
	}
	return result
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}
