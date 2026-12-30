package postgresadmin

import (
	"context"
	"errors"
	"net"
	"strconv"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/jackc/pgx/v5/pgproto3"
	"github.com/jackc/pgx/v5/pgxpool"
)

// answerOnce takes one sign-in and answers it like answer says. The channel then has the
// password that came in clear, if any.
func answerOnce(t *testing.T, answer func(*pgproto3.Backend) error) (PoolCatalog, <-chan string) {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	got := make(chan string, 1)
	go func() {
		conn, err := listener.Accept()
		if err != nil {
			return
		}
		defer conn.Close()
		server := pgproto3.NewBackend(conn, conn)
		_, _ = server.ReceiveStartupMessage()
		if answer(server) == nil {
			if message, err := server.Receive(); err == nil {
				if password, ok := message.(*pgproto3.PasswordMessage); ok {
					got <- password.Password
					return
				}
			}
		}
		got <- ""
	}()
	poolCfg, err := adminPoolConfig(config.Config{PostgresHost: "127.0.0.1", PostgresPort: strconv.Itoa(listener.Addr().(*net.TCPAddr).Port), PostgresDatabase: "postgres", PostgresUser: "redgres_admin", PostgresSSLMode: "disable"}, "canary-admin")
	if err != nil {
		t.Fatal(err)
	}
	poolCfg.MinConns = 0
	pool, err := pgxpool.NewWithConfig(t.Context(), poolCfg)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return PoolCatalog{pool: pool}, got
}

func TestTryPasswordNeedsAnAnswerThatProvesIt(t *testing.T) {
	for name, answer := range map[string]func(*pgproto3.Backend) error{
		"lets everybody in": func(server *pgproto3.Backend) error {
			server.Send(&pgproto3.AuthenticationOk{})
			server.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
			return server.Flush()
		},
		"wants it in clear": func(server *pgproto3.Backend) error {
			server.Send(&pgproto3.AuthenticationCleartextPassword{})
			if err := server.Flush(); err != nil {
				return err
			}
			return server.SetAuthType(pgproto3.AuthTypeCleartextPassword)
		},
	} {
		t.Run(name, func(t *testing.T) {
			catalog, got := answerOnce(t, answer)
			ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
			defer cancel()
			err := catalog.TryPassword(ctx, ProjectLogin{Database: "project_a", Role: "app_project_a", Password: "canary"})
			if err == nil || errors.Is(err, errPasswordRefused) {
				t.Errorf("err = %v", err)
			}
			select {
			case password := <-got:
				if password != "" {
					t.Errorf("it got the password %q", password)
				}
			case <-ctx.Done():
				t.Error("nobody signed in")
			}
		})
	}
}
