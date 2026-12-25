package config

import (
	"os"
	"strings"
)

// PersistRedisSeries writes the series that the service expects of Redis into the
// settings file, in place like the other settings.
func PersistRedisSeries(envPath, series string) error {
	const key = "REDGRES_REDIS_EXPECTED_SERIES"
	var expected string
	if err := parseExpectedSeries(series, &expected); err != nil {
		return err
	}
	raw, err := os.ReadFile(envPath)
	if err != nil {
		return err
	}
	var next strings.Builder
	for line := range strings.Lines(string(raw)) {
		if name, ok := envAssignmentKey(line); !ok || name != key {
			next.WriteString(strings.TrimRight(line, "\r\n") + "\n")
		}
	}
	next.WriteString(key + "=" + expected + "\n")
	return overwriteEnv(envPath, raw, next.String())
}
