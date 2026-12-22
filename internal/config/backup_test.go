package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBackupRunSettings(t *testing.T) {
	cfg, err := Load(nil)
	if err != nil || cfg.BackupKeep != 7 || !cfg.BackupRestoreTest || cfg.BackupOffHostCommand != "" {
		t.Fatalf("defaults = %d %t %q, %v", cfg.BackupKeep, cfg.BackupRestoreTest, cfg.BackupOffHostCommand, err)
	}
	for name, values := range map[string][]string{
		"REDGRES_BACKUP_KEEP":            {"0", "-1", "366", "many"},
		"REDGRES_BACKUP_RESTORE_TEST":    {"maybe"},
		"REDGRES_BACKUP_OFFHOST_COMMAND": {"copy", "./copy", "/etc/redgres/../copy", "/etc/redgres/"},
	} {
		for _, value := range values {
			t.Run(name+"="+value, func(t *testing.T) {
				t.Setenv(name, value)
				if _, err := Load(nil); err == nil {
					t.Fatal("accepted")
				}
			})
		}
	}
	t.Setenv("REDGRES_BACKUP_KEEP", "3")
	t.Setenv("REDGRES_BACKUP_RESTORE_TEST", "false")
	t.Setenv("REDGRES_BACKUP_OFFHOST_COMMAND", "/etc/redgres/off-host")
	if cfg, err = Load(nil); err != nil || cfg.BackupKeep != 3 || cfg.BackupRestoreTest || cfg.BackupOffHostCommand != "/etc/redgres/off-host" {
		t.Fatalf("settings = %+v, %v", cfg, err)
	}
}

func TestApplyEnvFileTakesOnlyRedgresNames(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.env")
	if err := os.WriteFile(path, []byte("LD_PRELOAD=/tmp/x.so\nREDGRES_BACKUP_KEEP=5\nREDGRES_LOG_LEVEL=debug\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LD_PRELOAD", "")
	t.Setenv("REDGRES_LOG_LEVEL", "warn")
	t.Setenv("REDGRES_BACKUP_KEEP", "")
	_ = os.Unsetenv("REDGRES_BACKUP_KEEP")
	if err := ApplyEnvFile(path); err != nil {
		t.Fatal(err)
	}
	if os.Getenv("LD_PRELOAD") != "" || os.Getenv("REDGRES_BACKUP_KEEP") != "5" || os.Getenv("REDGRES_LOG_LEVEL") != "warn" {
		t.Fatal("wrong names or precedence")
	}
	if err := ApplyEnvFile(path + ".missing"); err != nil {
		t.Fatalf("missing file: %v", err)
	}
}
