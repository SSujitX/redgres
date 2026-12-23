package pgaccess

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// Root reads the request, and the console owns its directory.
func TestReadingTakesOnlyARegularFile(t *testing.T) {
	dir := t.TempDir()
	const secret = `{"id":"` + testID + `","open":true,"host":"SECRETVALUE"}`
	other := filepath.Join(dir, "other")
	if err := os.WriteFile(other, []byte(secret), 0o600); err != nil {
		t.Fatal(err)
	}
	for name, put := range map[string]func(path string) error{
		"pipe":        func(path string) error { return syscall.Mkfifo(path, 0o600) },
		"directory":   func(path string) error { return os.Mkdir(path, 0o700) },
		"link":        func(path string) error { return os.Symlink(other, path) },
		"broken link": func(path string) error { return os.Symlink(filepath.Join(dir, "nothing"), path) },
	} {
		path := filepath.Join(dir, name)
		if err := put(path); err != nil {
			t.Fatal(err)
		}
		answered := make(chan struct{})
		go func() {
			defer close(answered)
			req, _, err := ReadRequest(path)
			if err == nil || req.ID != "" || strings.Contains(err.Error(), "SECRET") {
				t.Errorf("%s as a request: %+v, %v", name, req, err)
			}
			if res, err := ReadResult(path); err == nil || res.ID != "" {
				t.Errorf("%s as a result: %+v, %v", name, res, err)
			}
		}()
		select {
		case <-answered:
		case <-time.After(5 * time.Second):
			t.Fatalf("%s: still waiting", name)
		}
	}
	if _, _, err := ReadRequest("/dev/zero"); !errors.Is(err, ErrUnreadable) {
		t.Errorf("a device: %v", err)
	}
}
