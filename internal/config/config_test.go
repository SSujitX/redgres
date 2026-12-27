package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const productionSQLitePath = ProductionStateDirectory + "/redgres.db"

func isolateConfig(t *testing.T) {
	t.Helper()
	t.Chdir(t.TempDir())
	saved := map[string]string{}
	for _, e := range os.Environ() {
		if !strings.HasPrefix(e, "REDGRES_") {
			continue
		}
		key, val, _ := strings.Cut(e, "=")
		saved[key] = val
		if err := os.Unsetenv(key); err != nil {
			t.Fatalf("unset %s: %v", key, err)
		}
	}
	t.Cleanup(func() {
		for key, val := range saved {
			_ = os.Setenv(key, val)
		}
	})
}

func TestLoadDevelopmentDefaults(t *testing.T) {
	isolateConfig(t)

	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Environment != EnvironmentDevelopment {
		t.Fatalf("Environment = %q", cfg.Environment)
	}
	if cfg.Address != DefaultAddress {
		t.Fatalf("Address = %q", cfg.Address)
	}
	if cfg.BaseURL != DefaultDevelopmentBaseURL {
		t.Fatalf("BaseURL = %q", cfg.BaseURL)
	}
	if cfg.SQLitePath != DefaultSQLitePath {
		t.Fatalf("SQLitePath = %q", cfg.SQLitePath)
	}
	if cfg.SessionTTL != DefaultSessionTTL {
		t.Fatalf("SessionTTL = %s", cfg.SessionTTL)
	}
	if cfg.AbsoluteSessionTTL != DefaultAbsoluteSessionTTL {
		t.Fatalf("AbsoluteSessionTTL = %s", cfg.AbsoluteSessionTTL)
	}
	if cfg.CookieSecure {
		t.Fatal("CookieSecure should be false in development defaults")
	}
	if cfg.FeaturePostgresRowDelete {
		t.Fatal("FeaturePostgresRowDelete should be false when unset")
	}
	if cfg.FeaturePostgresTruncate {
		t.Fatal("FeaturePostgresTruncate should be false when unset")
	}
	if cfg.FeaturePostgresDrop {
		t.Fatal("FeaturePostgresDrop should be false when unset")
	}
	if cfg.BackupCatalogDir != "" {
		t.Fatalf("BackupCatalogDir = %q", cfg.BackupCatalogDir)
	}
	if cfg.LogLevel != DefaultLogLevel {
		t.Fatalf("LogLevel = %q", cfg.LogLevel)
	}
}

func TestProductionTLSHelperPathsAreFixed(t *testing.T) {
	err := validateProductionTLSHelperPath("/var/lib/redgres/custom.request", "REDGRES_TLS_ISSUE_REQUEST_FILE", ProductionTLSRequestFile)
	if err == nil || !strings.Contains(err.Error(), "REDGRES_TLS_ISSUE_REQUEST_FILE") {
		t.Fatalf("validate() error = %v", err)
	}
}

func TestLoadFlagBeatsEnvironment(t *testing.T) {
	isolateConfig(t)
	t.Setenv("REDGRES_ADDRESS", "127.0.0.1:9000")

	cfg, err := Load([]string{"-address", "127.0.0.1:9100"})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Address != "127.0.0.1:9100" {
		t.Fatalf("Address = %q, want flag value", cfg.Address)
	}
}

func TestLoadEnvironmentBeatsDotEnv(t *testing.T) {
	isolateConfig(t)
	if err := os.WriteFile(".env", []byte("REDGRES_ADDRESS=127.0.0.1:9200\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("REDGRES_ADDRESS", "127.0.0.1:9300")

	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Address != "127.0.0.1:9300" {
		t.Fatalf("Address = %q, want process environment", cfg.Address)
	}
}

func TestLoadDotEnvBeatsDefault(t *testing.T) {
	isolateConfig(t)
	if err := os.WriteFile(".env", []byte("REDGRES_ADDRESS=127.0.0.1:9400\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Address != "127.0.0.1:9400" {
		t.Fatalf("Address = %q, want dotenv value", cfg.Address)
	}
}

func TestLoadProductionFailClosed(t *testing.T) {
	absDB := productionSQLitePath
	cases := []struct {
		name    string
		env     map[string]string
		wantVar string
		secret  string
	}{
		{
			name: "non-loopback address",
			env: map[string]string{
				"REDGRES_ENVIRONMENT":          "production",
				"REDGRES_ADDRESS":              "0.0.0.0:8790",
				"REDGRES_BASE_URL":             "https://console.example.com",
				"REDGRES_SQLITE_PATH":          absDB,
				"REDGRES_COOKIE_SECURE":        "true",
				"REDGRES_SESSION_TTL":          "12h",
				"REDGRES_ABSOLUTE_SESSION_TTL": "24h",
			},
			wantVar: "REDGRES_ADDRESS",
			secret:  "0.0.0.0:8790",
		},
		{
			name: "http base url",
			env: map[string]string{
				"REDGRES_ENVIRONMENT":          "production",
				"REDGRES_ADDRESS":              "127.0.0.1:8790",
				"REDGRES_BASE_URL":             "http://console.example.com",
				"REDGRES_SQLITE_PATH":          absDB,
				"REDGRES_COOKIE_SECURE":        "true",
				"REDGRES_SESSION_TTL":          "12h",
				"REDGRES_ABSOLUTE_SESSION_TTL": "24h",
			},
			wantVar: "REDGRES_BASE_URL",
			secret:  "http://console.example.com",
		},
		{
			name: "empty base url",
			env: map[string]string{
				"REDGRES_ENVIRONMENT":          "production",
				"REDGRES_ADDRESS":              "127.0.0.1:8790",
				"REDGRES_BASE_URL":             " ",
				"REDGRES_SQLITE_PATH":          absDB,
				"REDGRES_COOKIE_SECURE":        "true",
				"REDGRES_SESSION_TTL":          "12h",
				"REDGRES_ABSOLUTE_SESSION_TTL": "24h",
			},
			wantVar: "REDGRES_BASE_URL",
		},
		{
			name: "relative sqlite path",
			env: map[string]string{
				"REDGRES_ENVIRONMENT":          "production",
				"REDGRES_ADDRESS":              "127.0.0.1:8790",
				"REDGRES_BASE_URL":             "https://console.example.com",
				"REDGRES_SQLITE_PATH":          "./redgres.db",
				"REDGRES_COOKIE_SECURE":        "true",
				"REDGRES_SESSION_TTL":          "12h",
				"REDGRES_ABSOLUTE_SESSION_TTL": "24h",
			},
			wantVar: "REDGRES_SQLITE_PATH",
			secret:  "./redgres.db",
		},
		{
			name: "insecure cookie",
			env: map[string]string{
				"REDGRES_ENVIRONMENT":          "production",
				"REDGRES_ADDRESS":              "127.0.0.1:8790",
				"REDGRES_BASE_URL":             "https://console.example.com",
				"REDGRES_SQLITE_PATH":          absDB,
				"REDGRES_COOKIE_SECURE":        "false",
				"REDGRES_SESSION_TTL":          "12h",
				"REDGRES_ABSOLUTE_SESSION_TTL": "24h",
			},
			wantVar: "REDGRES_COOKIE_SECURE",
			secret:  "false",
		},
		{
			name: "absolute ttl shorter than idle",
			env: map[string]string{
				"REDGRES_ENVIRONMENT":          "production",
				"REDGRES_ADDRESS":              "127.0.0.1:8790",
				"REDGRES_BASE_URL":             "https://console.example.com",
				"REDGRES_SQLITE_PATH":          absDB,
				"REDGRES_COOKIE_SECURE":        "true",
				"REDGRES_SESSION_TTL":          "12h",
				"REDGRES_ABSOLUTE_SESSION_TTL": "1h",
			},
			wantVar: "REDGRES_ABSOLUTE_SESSION_TTL",
			secret:  "1h",
		},
		{
			name: "idle ttl below minimum",
			env: map[string]string{
				"REDGRES_ENVIRONMENT":          "production",
				"REDGRES_ADDRESS":              "127.0.0.1:8790",
				"REDGRES_BASE_URL":             "https://console.example.com",
				"REDGRES_SQLITE_PATH":          absDB,
				"REDGRES_COOKIE_SECURE":        "true",
				"REDGRES_SESSION_TTL":          "1m",
				"REDGRES_ABSOLUTE_SESSION_TTL": "24h",
			},
			wantVar: "REDGRES_SESSION_TTL",
			secret:  "1m",
		},
		{
			name: "absolute ttl above maximum",
			env: map[string]string{
				"REDGRES_ENVIRONMENT":          "production",
				"REDGRES_ADDRESS":              "127.0.0.1:8790",
				"REDGRES_BASE_URL":             "https://console.example.com",
				"REDGRES_SQLITE_PATH":          absDB,
				"REDGRES_COOKIE_SECURE":        "true",
				"REDGRES_SESSION_TTL":          "12h",
				"REDGRES_ABSOLUTE_SESSION_TTL": "240h",
			},
			wantVar: "REDGRES_ABSOLUTE_SESSION_TTL",
			secret:  "240h",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateConfig(t)
			for k, v := range tc.env {
				t.Setenv(k, v)
			}
			_, err := Load(nil)
			if err == nil {
				t.Fatal("expected production validation error")
			}
			msg := err.Error()
			if !strings.Contains(msg, tc.wantVar) {
				t.Fatalf("error %q does not name %s", msg, tc.wantVar)
			}
			if tc.secret != "" && strings.Contains(msg, tc.secret) {
				t.Fatalf("error %q echoed value %q", msg, tc.secret)
			}
		})
	}
}

func TestLoadDevAssetDirDefaultsToEmbeddedAssets(t *testing.T) {
	isolateConfig(t)

	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.DevAssetDir != "" {
		t.Fatalf("DevAssetDir = %q", cfg.DevAssetDir)
	}
}

func TestLoadDevAssetDirResolvesDevelopmentDirectory(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	t.Setenv("REDGRES_DEV_ASSET_DIR", dir)

	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	want, err := filepath.Abs(dir)
	if err != nil {
		t.Fatalf("Abs: %v", err)
	}
	if cfg.DevAssetDir != want {
		t.Fatalf("DevAssetDir = %q, want %q", cfg.DevAssetDir, want)
	}
}

func TestLoadRejectsDevAssetDirInProduction(t *testing.T) {
	isolateConfig(t)
	dir := t.TempDir()
	t.Setenv("REDGRES_ENVIRONMENT", "production")
	t.Setenv("REDGRES_ADDRESS", "127.0.0.1:8790")
	t.Setenv("REDGRES_BASE_URL", "https://console.example.com")
	t.Setenv("REDGRES_SQLITE_PATH", productionSQLitePath)
	t.Setenv("REDGRES_COOKIE_SECURE", "true")
	t.Setenv("REDGRES_SESSION_TTL", "12h")
	t.Setenv("REDGRES_ABSOLUTE_SESSION_TTL", "24h")
	t.Setenv("REDGRES_DEV_ASSET_DIR", dir)

	_, err := Load(nil)
	if err == nil {
		t.Fatal("expected production to reject REDGRES_DEV_ASSET_DIR")
	}
	msg := err.Error()
	if !strings.Contains(msg, "REDGRES_DEV_ASSET_DIR") {
		t.Fatalf("error %q does not name REDGRES_DEV_ASSET_DIR", msg)
	}
	if strings.Contains(msg, dir) {
		t.Fatalf("error %q echoed the path", msg)
	}
}

func TestLoadRejectsUnusableDevAssetDir(t *testing.T) {
	cases := map[string]func(t *testing.T) string{
		"missing directory": func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "absent")
		},
		"regular file": func(t *testing.T) string {
			path := filepath.Join(t.TempDir(), "index.html")
			if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
				t.Fatalf("write file: %v", err)
			}
			return path
		},
		// A NUL byte is also rejected by loadDevAssetDir, but t.Setenv cannot
		// carry one, so that guard is not reachable from this seam.
		"uri reserved characters": func(t *testing.T) string {
			return filepath.Join(t.TempDir(), "app?v=1")
		},
	}

	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			isolateConfig(t)
			value := build(t)
			t.Setenv("REDGRES_DEV_ASSET_DIR", value)

			_, err := Load(nil)
			if err == nil {
				t.Fatal("expected REDGRES_DEV_ASSET_DIR validation error")
			}
			if !strings.Contains(err.Error(), "REDGRES_DEV_ASSET_DIR") {
				t.Fatalf("error %q does not name REDGRES_DEV_ASSET_DIR", err)
			}
		})
	}
}

func TestLoadAcceptsProductionLoopback(t *testing.T) {
	isolateConfig(t)
	t.Setenv("REDGRES_ENVIRONMENT", "production")
	t.Setenv("REDGRES_ADDRESS", "127.0.0.1:8790")
	t.Setenv("REDGRES_BASE_URL", "https://console.example.com")
	t.Setenv("REDGRES_SQLITE_PATH", productionSQLitePath)
	t.Setenv("REDGRES_COOKIE_SECURE", "true")
	t.Setenv("REDGRES_SESSION_TTL", "12h")
	t.Setenv("REDGRES_ABSOLUTE_SESSION_TTL", "24h")

	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !cfg.Production() {
		t.Fatal("expected production")
	}
	if cfg.SessionTTL != 12*time.Hour || cfg.AbsoluteSessionTTL != 24*time.Hour {
		t.Fatalf("ttls = %s / %s", cfg.SessionTTL, cfg.AbsoluteSessionTTL)
	}
	if cfg.DevAssetDir != "" {
		t.Fatalf("production DevAssetDir = %q", cfg.DevAssetDir)
	}
}

func TestLoadRejectsBaseURLUserinfo(t *testing.T) {
	isolateConfig(t)
	t.Setenv("REDGRES_ENVIRONMENT", "production")
	t.Setenv("REDGRES_ADDRESS", "127.0.0.1:8790")
	t.Setenv("REDGRES_BASE_URL", "https://canary-user:canary-secret@console.example.com")
	t.Setenv("REDGRES_SQLITE_PATH", productionSQLitePath)
	t.Setenv("REDGRES_COOKIE_SECURE", "true")

	_, err := Load(nil)
	if err == nil {
		t.Fatal("expected origin validation error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "REDGRES_BASE_URL") {
		t.Fatalf("error %q", msg)
	}
	if strings.Contains(msg, "canary-secret") || strings.Contains(msg, "canary-user") {
		t.Fatalf("error echoed userinfo: %q", msg)
	}
}

func TestLoadRejectsSQLiteURIInjection(t *testing.T) {
	for _, path := range []string{
		"./canary-secret.db?mode=memory",
		"./canary-secret.db#frag",
		"./canary-secret%2f.db",
		"./canary-secret%2F.db",
		"./%2e%2e/canary-secret.db",
		"./canary-secret%25.db",
	} {
		t.Run(path, func(t *testing.T) {
			isolateConfig(t)
			_, err := Load([]string{"-sqlite-path", path})
			if err == nil {
				t.Fatal("expected sqlite path error")
			}
			msg := err.Error()
			if !strings.Contains(msg, "REDGRES_SQLITE_PATH") {
				t.Fatalf("error %q", err)
			}
			if strings.Contains(msg, "canary-secret") || strings.Contains(msg, "%2") || strings.Contains(msg, "mode=memory") || strings.Contains(msg, "#frag") {
				t.Fatalf("error echoed path: %q", err)
			}
		})
	}
}

func TestValidateSQLitePathConstrainsProductionState(t *testing.T) {
	if err := validateSQLitePath("/var/lib/redgres/redgres.db", true); err != nil {
		t.Fatalf("documented production path rejected: %v", err)
	}
	for _, path := range []string{
		"/var/lib/redgres",
		"/var/lib/redgres/../other/redgres.db",
		"/tmp/redgres.db",
	} {
		if err := validateSQLitePath(path, true); err == nil {
			t.Fatalf("production path %q accepted", path)
		}
	}
}

func TestValidateSQLitePathKeepsDevelopmentPaths(t *testing.T) {
	for _, path := range []string{"./redgres.db", filepath.Join(t.TempDir(), "redgres.db")} {
		if err := validateSQLitePath(path, false); err != nil {
			t.Fatalf("development path %q rejected: %v", path, err)
		}
	}
}

func TestValidateSQLitePathRejectsPercentEncoding(t *testing.T) {
	for _, path := range []string{
		"/var/lib/redgres/%2fetc/redgres.db",
		"/var/lib/redgres/%2Fetc/redgres.db",
		"/var/lib/redgres/%2e%2e/redgres.db",
		"/var/lib/redgres/redgres%25.db",
		"./%2f.db",
	} {
		for _, production := range []bool{false, true} {
			err := validateSQLitePath(path, production)
			if err == nil {
				t.Fatalf("path %q accepted (production=%v)", path, production)
			}
			if strings.Contains(err.Error(), path) || strings.Contains(err.Error(), "%2") {
				t.Fatalf("error echoed path: %v", err)
			}
		}
	}
}

func TestLoadIncompletePostgresFails(t *testing.T) {
	isolateConfig(t)
	t.Setenv("REDGRES_POSTGRES_HOST", "127.0.0.1")
	_, err := Load(nil)
	if err == nil || !strings.Contains(err.Error(), "REDGRES_POSTGRES_USER") && !strings.Contains(err.Error(), "REDGRES_POSTGRES_") {
		t.Fatalf("err = %v", err)
	}
}

func TestLoadRejectsSSLRootCertKeywordInjection(t *testing.T) {
	isolateConfig(t)
	t.Setenv("REDGRES_POSTGRES_HOST", "127.0.0.1")
	t.Setenv("REDGRES_POSTGRES_PORT", "5432")
	t.Setenv("REDGRES_POSTGRES_DATABASE", "postgres")
	t.Setenv("REDGRES_POSTGRES_USER", "redgres_console")
	t.Setenv("REDGRES_POSTGRES_PASSWORD_FILE", "./secrets/pg")
	t.Setenv("REDGRES_POSTGRES_SSLROOTCERT", "/etc/ssl/certs/ca.pem\tsslmode=disable")
	_, err := Load(nil)
	if err == nil || !strings.Contains(err.Error(), "REDGRES_POSTGRES_SSLROOTCERT") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "sslmode") || strings.Contains(err.Error(), "ca.pem") {
		t.Fatalf("error echoed value: %v", err)
	}
}

func TestLoadRejectsInvalidProtectedList(t *testing.T) {
	isolateConfig(t)
	t.Setenv("REDGRES_POSTGRES_HOST", "127.0.0.1")
	t.Setenv("REDGRES_POSTGRES_PORT", "5432")
	t.Setenv("REDGRES_POSTGRES_DATABASE", "postgres")
	t.Setenv("REDGRES_POSTGRES_USER", "redgres_console")
	t.Setenv("REDGRES_POSTGRES_PASSWORD_FILE", "./secrets/pg")
	t.Setenv("REDGRES_POSTGRES_PROTECTED_DATABASES", "bad-name")
	_, err := Load(nil)
	if err == nil || !strings.Contains(err.Error(), "REDGRES_POSTGRES_PROTECTED_DATABASES") {
		t.Fatalf("err = %v", err)
	}
	if strings.Contains(err.Error(), "bad-name") {
		t.Fatalf("echoed identifier: %v", err)
	}
}

func TestLoadFlagErrorOmitsValue(t *testing.T) {
	isolateConfig(t)
	_, err := Load([]string{"-session-ttl", "not-a-duration"})
	if err == nil {
		t.Fatal("expected flag error")
	}
	msg := err.Error()
	if !strings.Contains(msg, "-session-ttl") {
		t.Fatalf("error %q should name the flag", msg)
	}
	if strings.Contains(msg, "not-a-duration") {
		t.Fatalf("error echoed value: %q", msg)
	}
}

func TestLoadBackupCatalogDevelopment(t *testing.T) {
	isolateConfig(t)
	t.Setenv("REDGRES_BACKUP_CATALOG", `./backup-catalog`)
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.BackupCatalogDir != `./backup-catalog` {
		t.Fatalf("BackupCatalogDir = %q", cfg.BackupCatalogDir)
	}
}

func TestLoadBackupCatalogRejectsReservedCharacters(t *testing.T) {
	isolateConfig(t)
	for _, value := range []string{
		`/var/lib/redgres/backup?x`,
		`/var/lib/redgres/backup#x`,
		`/var/lib/redgres/backup%x`,
	} {
		t.Setenv("REDGRES_BACKUP_CATALOG", value)
		_, err := Load(nil)
		if err == nil {
			t.Fatalf("accepted %q", value)
		}
		msg := err.Error()
		if !strings.Contains(msg, "REDGRES_BACKUP_CATALOG") {
			t.Fatalf("error %q should name the env var", msg)
		}
		if strings.Contains(msg, value) {
			t.Fatalf("error echoed path: %q", msg)
		}
	}
}

func TestLoadBackupCatalogProductionJail(t *testing.T) {
	isolateConfig(t)
	t.Setenv("REDGRES_ENVIRONMENT", "production")
	t.Setenv("REDGRES_ADDRESS", "127.0.0.1:8790")
	t.Setenv("REDGRES_BASE_URL", "https://console.example.com")
	t.Setenv("REDGRES_SQLITE_PATH", productionSQLitePath)
	t.Setenv("REDGRES_COOKIE_SECURE", "true")
	t.Setenv("REDGRES_SESSION_TTL", "12h")
	t.Setenv("REDGRES_ABSOLUTE_SESSION_TTL", "24h")
	t.Setenv("REDGRES_BACKUP_CATALOG", ProductionStateDirectory+"/backups")
	cfg, err := Load(nil)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.BackupCatalogDir != ProductionStateDirectory+"/backups" {
		t.Fatalf("BackupCatalogDir = %q", cfg.BackupCatalogDir)
	}
	t.Setenv("REDGRES_BACKUP_CATALOG", "/tmp/backups")
	_, err = Load(nil)
	if err == nil {
		t.Fatal("expected production to reject catalog outside /var/lib/redgres")
	}
	msg := err.Error()
	if !strings.Contains(msg, "REDGRES_BACKUP_CATALOG") {
		t.Fatalf("error %q should name the env var", msg)
	}
	if strings.Contains(msg, "/tmp/backups") {
		t.Fatalf("error echoed path: %q", msg)
	}
}

func TestLogsSocket(t *testing.T) {
	t.Setenv("REDGRES_LOGS_SOCKET", "")
	cfg, err := Load(nil)
	if err != nil || cfg.LogsSocket != "/run/redgres-logs.sock" {
		t.Fatalf("default = %q, %v", cfg.LogsSocket, err)
	}
	t.Setenv("REDGRES_LOGS_SOCKET", "/tmp/logs.sock")
	if cfg, err = Load(nil); err != nil || cfg.LogsSocket != "/tmp/logs.sock" {
		t.Fatalf("set = %q, %v", cfg.LogsSocket, err)
	}
	t.Setenv("REDGRES_LOGS_SOCKET", "logs.sock")
	if _, err = Load(nil); err == nil || !strings.Contains(err.Error(), "REDGRES_LOGS_SOCKET") {
		t.Fatalf("relative path: %v", err)
	}
}

func TestProxyAccount(t *testing.T) {
	for value, right := range map[string]bool{
		"": true, "www-data": true, "nginx": true, "33": true, "_proxy.1": true,
		"-r": false, "www data": false, "a/b": false, "root;id": false, strings.Repeat("a", 33): false, "\u00fc": false,
	} {
		t.Setenv("REDGRES_PROXY_ACCOUNT", value)
		cfg, err := Load(nil)
		if right && (err != nil || cfg.ProxyAccount != value) {
			t.Errorf("%q: %q, %v", value, cfg.ProxyAccount, err)
		}
		if !right && (err == nil || !strings.Contains(err.Error(), "REDGRES_PROXY_ACCOUNT")) {
			t.Errorf("%q is taken: %v", value, err)
		}
	}
}
