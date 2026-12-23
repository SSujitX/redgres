package config

import "testing"

func TestTerminalSocket(t *testing.T) {
	cfg, err := Load(nil)
	if err != nil || cfg.TerminalSocket != DefaultTerminalSocket {
		t.Fatalf("default = %q, %v", cfg.TerminalSocket, err)
	}
	t.Setenv("REDGRES_TERMINAL_SOCKET", "/run/test/terminal.sock")
	if cfg, err = Load(nil); err != nil || cfg.TerminalSocket != "/run/test/terminal.sock" {
		t.Fatalf("socket = %q, %v", cfg.TerminalSocket, err)
	}
	for _, bad := range []string{"terminal.sock", "/run/../etc/x", "/run/x/"} {
		t.Setenv("REDGRES_TERMINAL_SOCKET", bad)
		if _, err := Load(nil); err == nil {
			t.Fatalf("%q was taken", bad)
		}
	}
}
