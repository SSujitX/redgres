package postgresadmin

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/jackc/pgx/v5/pgproto3"
)

// standInServer lets everybody in as a PostgreSQL of this version, and answers nothing but
// a ping. sent counts the statements that came.
func standInServer(t *testing.T, version string) (port string, sent *atomic.Int32) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	sent = &atomic.Int32{}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				server := pgproto3.NewBackend(conn, conn)
				if _, err := server.ReceiveStartupMessage(); err != nil {
					return
				}
				server.Send(&pgproto3.AuthenticationOk{})
				server.Send(&pgproto3.ParameterStatus{Name: "server_version", Value: version})
				server.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
				for server.Flush() == nil {
					message, err := server.Receive()
					if err != nil {
						return
					}
					if _, ok := message.(*pgproto3.Query); !ok {
						return
					}
					sent.Add(1)
					server.Send(&pgproto3.EmptyQueryResponse{})
					server.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
				}
			}()
		}
	}()
	_, port, _ = net.SplitHostPort(listener.Addr().String())
	return port, sent
}

func openAt(t *testing.T, port string, expected int) *Service {
	t.Helper()
	password := filepath.Join(t.TempDir(), "postgres.pass")
	if err := os.WriteFile(password, []byte("canary-secret\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	svc, closer, err := Open(t.Context(), config.Config{
		PostgresHost: "127.0.0.1", PostgresPort: port, PostgresDatabase: "postgres", PostgresUser: "redgres_admin",
		PostgresPasswordFile: password, PostgresSSLMode: "disable", PostgresExpectedMajor: expected,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(closer)
	if took := time.Since(start); took > time.Second {
		t.Fatalf("the start waited %s for PostgreSQL", took)
	}
	return svc
}

func TestOpenWorksBeforePostgresDoes(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, port, _ := net.SplitHostPort(listener.Addr().String())
	_ = listener.Close()
	svc := openAt(t, port, 19)
	if err := svc.Ping(t.Context()); !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), port) {
		t.Fatalf("Ping = %v", err)
	}
	if _, err := svc.List(t.Context()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("List = %v, which must not be an empty list", err)
	}
}

func TestEveryConnectionChecksTheVersion(t *testing.T) {
	port, sent := standInServer(t, "19.1 (Ubuntu 19.1-1.pgdg24.04+1)")
	if err := openAt(t, port, 19).Ping(t.Context()); err != nil {
		t.Fatalf("Ping = %v", err)
	}
	if sent.Load() == 0 {
		t.Fatal("the stand-in was not asked")
	}

	port, sent = standInServer(t, "18.6")
	svc := openAt(t, port, 19)
	catalog := svc.catalog.(PoolCatalog)
	for name, ask := range map[string]func() error{
		"the pool": func() error { return svc.Ping(t.Context()) },
		"the connection of Activity": func() error {
			_, err := catalog.watch.Acquire(t.Context())
			return err
		},
		"one database": func() error {
			_, err := catalog.connectTarget(t.Context(), "shop")
			return err
		},
	} {
		var refused Unavailable
		if err := ask(); !errors.As(err, &refused) || refused.Reason != ReasonWrongVersion || !strings.Contains(refused.Message, "PostgreSQL 18 runs, but the settings of Redgres expect 19") {
			t.Fatalf("%s: %v", name, err)
		}
	}
	if sent.Load() != 0 {
		t.Fatalf("a PostgreSQL that was refused got %d statements", sent.Load())
	}
}
