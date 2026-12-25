package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPersistRedisSeries(t *testing.T) {
	path := filepath.Join(t.TempDir(), "redgres.env")
	for before, want := range map[string]string{
		"A=1\nREDGRES_REDIS_EXPECTED_SERIES=8.2\nB=2\n": "A=1\nB=2\nREDGRES_REDIS_EXPECTED_SERIES=8.8\n",
		"A=1": "A=1\nREDGRES_REDIS_EXPECTED_SERIES=8.8\n",
		"# REDGRES_REDIS_EXPECTED_SERIES=8.2\nREDGRES_REDIS_EXPECTED_SERIES=\nREDGRES_REDIS_EXPECTED_SERIES=8.2\n": "# REDGRES_REDIS_EXPECTED_SERIES=8.2\nREDGRES_REDIS_EXPECTED_SERIES=8.8\n",
	} {
		if err := os.WriteFile(path, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := PersistRedisSeries(path, "8.8"); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(path); string(got) != want {
			t.Errorf("%q became %q", before, got)
		}
	}
	if err := PersistRedisSeries(path, "8.8\nX=1"); err == nil {
		t.Error("two lines were taken as a series")
	}
	if err := PersistRedisSeries(path+".gone", "8.8"); err == nil {
		t.Error("a missing file is no error")
	}
}
