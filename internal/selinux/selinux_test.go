package selinux

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestKeep(t *testing.T) {
	const own = "system_u:system_r:unconfined_service_t:s0"
	failed := errors.New("no such program")
	for name, tc := range map[string]struct {
		on, readable bool
		asked, after string
	}{
		"SELinux":       {true, true, own, "\n"},
		"no SELinux":    {false, true, "", ""},
		"no own domain": {true, false, "", ""},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			system, thread = filepath.Join(dir, "fs"), dir
			t.Cleanup(func() { system, thread = "/sys/fs/selinux", "/proc/thread-self/attr" })
			write := func(name, text string) {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			read := func() string {
				text, err := os.ReadFile(filepath.Join(dir, "exec"))
				if err != nil {
					t.Fatal(err)
				}
				return string(text)
			}
			write("exec", "")
			if tc.readable {
				write("current", own)
			}
			if tc.on {
				if err := os.Mkdir(system, 0o700); err != nil {
					t.Fatal(err)
				}
				write("fs/enforce", "1")
			}
			started := 0
			err := keep(func() error {
				started++
				if got := read(); got != tc.asked {
					t.Errorf("asked for %q, want %q", got, tc.asked)
				}
				return failed
			})
			if !errors.Is(err, failed) || started != 1 {
				t.Errorf("started %d times, error %v", started, err)
			}
			if got := read(); got != tc.after {
				t.Errorf("left %q behind, want %q", got, tc.after)
			}
		})
	}
}
