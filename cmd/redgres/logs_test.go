package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLogsRefuses(t *testing.T) {
	socket := filepath.Join(t.TempDir(), "logs.sock")
	calls := [][]string{nil, {"read"}, {"serve", "system"}, {"serve", "--file", "/etc/shadow"}, {"tidy", "--all"}, {"tidy", "/var/log"}}
	if os.Geteuid() != 0 {
		calls = append(calls, []string{"serve"}, []string{"tidy"}, []string{"serve", "--socket", socket})
	}
	for _, args := range calls {
		if err := runLogs(args); err == nil {
			t.Errorf("logs %q was started", args)
		}
	}
	if _, err := os.Lstat(socket); err == nil {
		t.Error("a refused helper left a socket")
	}
}
