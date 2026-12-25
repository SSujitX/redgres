package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
)

func TestTheJobSeesSettingsThatSomebodyCorrects(t *testing.T) {
	const name = "REDGRES_BACKUP_KEEP"
	file := filepath.Join(t.TempDir(), "redgres.env")
	t.Setenv(name, "") // so that the test puts it back
	_ = os.Unsetenv(name)
	t.Setenv("REDGRES_LOG_LEVEL", "warn")
	settings := anew(func() (config.Config, error) {
		if err := config.ApplyEnvFile(file); err != nil {
			return config.Config{}, err
		}
		return config.Load(nil)
	})
	for _, step := range []struct {
		value string
		keep  int
	}{{"many", 0}, {"3", 3}, {"5", 5}} {
		if err := os.WriteFile(file, []byte(name+"="+step.value+"\nREDGRES_LOG_LEVEL=debug\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		cfg, err := settings()
		if (err != nil) != (step.keep == 0) || cfg.BackupKeep != step.keep {
			t.Errorf("%s: %d, %v", step.value, cfg.BackupKeep, err)
		}
		if got := cfg.LogLevel; err == nil && got != "warn" {
			t.Errorf("the environment of the process does not win: %q", got)
		}
		if got, there := os.LookupEnv(name); there {
			t.Errorf("%q stays in the environment", got)
		}
	}
}
