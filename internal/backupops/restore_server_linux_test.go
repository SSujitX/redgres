package backupops

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"testing"

	"github.com/jackc/pgx/v5/pgproto3"
)

// Applications wait for as long as PgBouncer holds them back, so only an answer that it
// does not may pass for one.
func TestPgBouncerIsOnlyOpenWhenItSaysSo(t *testing.T) {
	answer := func(connected bool, message string) func(net.Conn) {
		return func(conn net.Conn) {
			server := pgproto3.NewBackend(conn, conn)
			if _, err := server.ReceiveStartupMessage(); err != nil {
				return
			}
			refusal := &pgproto3.ErrorResponse{Severity: "FATAL", Code: "08P01", Message: message}
			if connected {
				server.Send(&pgproto3.AuthenticationOk{})
				server.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
				if server.Flush() != nil {
					return
				}
				if _, err := server.Receive(); err != nil {
					return
				}
				refusal.Severity = "ERROR"
			}
			server.Send(refusal)
			if connected {
				server.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			}
			_ = server.Flush()
		}
	}
	for name, tc := range map[string]struct {
		serve func(net.Conn) // nil when nobody listens
		stale bool           // the socket of one that is gone is still there
		open  bool
	}{
		"not paused":               {serve: answer(true, "database shop is not paused"), open: true},
		"no place for the console": {serve: answer(false, "no more connections allowed (max_client_conn)")},
		"it hangs up":              {serve: func(net.Conn) {}},
		"it does not run":          {open: true},
		"it was killed":            {stale: true, open: true},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.serve != nil || tc.stale {
				listener, err := net.ListenUnix("unix", &net.UnixAddr{Net: "unix", Name: filepath.Join(dir, ".s.PGSQL."+pgBounce)})
				if err != nil {
					t.Fatal(err)
				}
				defer listener.Close()
				if tc.stale {
					listener.SetUnlinkOnClose(false)
					_ = listener.Close()
				} else {
					go func() {
						for {
							conn, err := listener.Accept()
							if err != nil {
								return
							}
							tc.serve(conn)
							_ = conn.Close()
						}
					}()
				}
			}
			pool := &bouncer{as: &account{uid: os.Geteuid(), gid: os.Getegid()}, socket: dir}
			if err := pool.resume(context.Background(), "shop"); (err == nil) != tc.open {
				t.Errorf("it passes for open: %t, %v", err == nil, err)
			}
		})
	}
}
