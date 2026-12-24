package config

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// fullDisk writes half of the first content and fails.
type fullDisk struct {
	*os.File
	failed bool
}

func (f *fullDisk) WriteAt(b []byte, off int64) (int, error) {
	if f.failed {
		return f.File.WriteAt(b, off)
	}
	f.failed = true
	n, _ := f.File.WriteAt(b[:len(b)/2], off)
	return n, errors.New("no space left on device")
}

func TestOverwritingTheSettings(t *testing.T) {
	const old = "REDGRES_A=1\nREDGRES_B=2\n"
	for name, next := range map[string]string{"longer": old + "REDGRES_C=3\n", "shorter": "REDGRES_A=1\n", "as long": "REDGRES_A=3\nREDGRES_B=4\n"} {
		t.Run(name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "redgres.env")
			if err := os.WriteFile(path, []byte(old), 0o600); err != nil {
				t.Fatal(err)
			}
			f, err := os.OpenFile(path, os.O_WRONLY, 0)
			if err != nil {
				t.Fatal(err)
			}
			if err := overwrite(&fullDisk{File: f}, []byte(old), []byte(next)); err == nil {
				t.Fatal("a full disk went unnoticed")
			}
			if got, _ := os.ReadFile(path); string(got) != old {
				t.Fatalf("after a full disk: %q", got)
			}
			_ = f.Close()
			if err := overwriteEnv(path, []byte(old), next); err != nil {
				t.Fatal(err)
			}
			if got, _ := os.ReadFile(path); string(got) != next {
				t.Fatalf("got %q, want %q", got, next)
			}
		})
	}
}
