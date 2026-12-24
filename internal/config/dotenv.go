package config

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strings"
)

// ApplyEnvFile loads the REDGRES_ entries of the service environment file for a
// command started outside the service. Existing variables win, a missing file
// is not an error, and every other name in the file is ignored.
func ApplyEnvFile(path string) error {
	_, err := loadDotEnvFile(path)
	return err
}

// plainStatePath is a path below the folder of the service that needs no quotes in
// a shell, and has no name that begins with a dot or a dash.
var plainStatePath = regexp.MustCompile(`^` + ProductionStateDirectory + `(/[A-Za-z0-9_][A-Za-z0-9._-]*)+$`)

// InstalledSQLitePath is where the installed service keeps its state, for a
// command that root types without options. envPath is the environment file of the
// service, which the web process can write. Root creates the folder of the state,
// takes it away from everybody else and prints the path in commands, so from that
// file only a plain path below the folder of the service counts.
func InstalledSQLitePath(envPath string) (string, error) {
	const key = "REDGRES_SQLITE_PATH"
	if path := os.Getenv(key); path != "" {
		return path, nil
	}
	values, err := InstalledValues(envPath, key)
	if err != nil {
		return "", err
	}
	path := values[key]
	if path == "" {
		return ProductionStateDirectory + "/redgres.db", nil
	}
	if !plainStatePath.MatchString(path) {
		return "", errors.New(key + " in " + envPath + " is not a plain path below " + ProductionStateDirectory + ", so it is not used")
	}
	return path, nil
}

// InstalledValues reads these entries of the settings file of the service, as they
// stand there. A variable of the same name in the environment wins. The web process
// can write the file, so a value is text that the caller has to check.
func InstalledValues(envPath string, keys ...string) (map[string]string, error) {
	values := map[string]string{}
	_, err := scanDotEnvFile(envPath, func(name, value string) error {
		if value != "" && slices.Contains(keys, name) {
			values[name] = value // the last one counts, as for systemd
		}
		return nil
	})
	for _, key := range keys {
		if value := os.Getenv(key); value != "" {
			values[key] = value
		}
	}
	return values, err
}

func loadDotEnvFile(path string) (bool, error) {
	return scanDotEnvFile(path, func(key, value string) error {
		if _, exists := os.LookupEnv(key); exists {
			return nil
		}
		return os.Setenv(key, value)
	})
}

// scanDotEnvFile calls each for every REDGRES_ entry. It reports whether there is a file.
func scanDotEnvFile(path string, each func(key, value string) error) (bool, error) {
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return false, nil
		}
		return false, fmt.Errorf("dotenv: %s: cannot read file", path)
	}
	defer f.Close()

	scanner := bufio.NewScanner(f)
	lineNo := 0
	for scanner.Scan() {
		lineNo++
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, value, ok := strings.Cut(line, "=")
		if !ok {
			return false, fmt.Errorf("dotenv: line %d: malformed entry", lineNo)
		}
		key = strings.TrimSpace(key)
		if key == "" {
			return false, fmt.Errorf("dotenv: line %d: malformed entry", lineNo)
		}
		if !strings.HasPrefix(key, "REDGRES_") {
			continue
		}
		value = unquoteDotEnvValue(strings.TrimSpace(value))
		if err := each(key, value); err != nil {
			return false, fmt.Errorf("dotenv: line %d: cannot apply entry", lineNo)
		}
	}
	if err := scanner.Err(); err != nil {
		return false, fmt.Errorf("dotenv: %s: cannot read file", path)
	}
	return true, nil
}

func unquoteDotEnvValue(value string) string {
	if len(value) >= 2 {
		if (strings.HasPrefix(value, `"`) && strings.HasSuffix(value, `"`)) ||
			(strings.HasPrefix(value, `'`) && strings.HasSuffix(value, `'`)) {
			return value[1 : len(value)-1]
		}
	}
	return value
}
