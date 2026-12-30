package backupops

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/localpeer/localpeertest"
	"github.com/jackc/pgx/v5"
)

// While PostgreSQL does not run another account can have its port, and a job of root must not
// tell it the password of the console, however it asks: here with the request for it in clear.
func TestARestoreTellsNobodyElseThePassword(t *testing.T) {
	const inClear = "R\x00\x00\x00\x08\x00\x00\x00\x03"
	other := localpeertest.Take(t, inClear)
	_, port, _ := net.SplitHostPort(other.Addr)
	password := filepath.Join(t.TempDir(), "postgres.pass")
	if err := os.WriteFile(password, []byte("canary-password\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	s := &server{source: &postgresSource{port: port}, adminPassword: password}
	err := s.asAdminRole(t.Context(), vaultDatabase, func(*pgx.Conn) error { return nil })
	if err == nil || !strings.Contains(err.Error(), "a program of the account "+localpeertest.Account) || strings.Contains(err.Error(), "canary") {
		t.Errorf("got %v", err)
	}
	if callers, bytes := other.Leave(); callers == 0 || bytes != 0 {
		t.Fatalf("%d connections, and it got %d bytes", callers, bytes)
	}
}
