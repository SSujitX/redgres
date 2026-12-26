package backupops

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

func TestEveryErrorOfARestoreHasAReason(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want string
	}{
		"one that names it":           {fmt.Errorf("x: %w", failedf(backupwork.FailedKept, "x")), backupwork.FailedKept},
		"a full disk in PostgreSQL":   {withoutText(&pgconn.PgError{Code: "53100", Message: "secret"}), backupwork.FailedNoSpace},
		"a full disk":                 {fmt.Errorf("x: %w", syscall.ENOSPC), backupwork.FailedNoSpace},
		"the end of the server":       {context.Canceled, backupwork.FailedInterrupted},
		"PostgreSQL shuts down":       {&pgconn.PgError{Code: "57P01"}, backupwork.FailedPostgres},
		"PostgreSQL does not answer":  {&net.OpError{Op: "dial", Err: syscall.ECONNREFUSED}, backupwork.FailedPostgres},
		"the connection breaks":       {fmt.Errorf("x: %w", &net.OpError{Op: "read", Err: syscall.ECONNRESET}), backupwork.FailedPostgres},
		"nobody can sign in":          {fmt.Errorf("x: %w", &pgconn.ConnectError{Config: &pgconn.Config{}}), backupwork.FailedPostgres},
		"a file that does not open":   {fmt.Errorf("x: %w", &fs.PathError{Op: "open", Path: "x", Err: syscall.EACCES}), backupwork.FailedInternal},
		"PostgreSQL starts again":     {withoutText(&pgconn.PgError{Code: "57P03"}), backupwork.FailedPostgres},
		"no extension without it":     {noExtension("geo", withoutText(&pgconn.PgError{Code: "57P01"})), backupwork.FailedPostgres},
		"no extension":                {noExtension("geo", withoutText(&pgconn.PgError{Code: "42501"})), backupwork.FailedExtension},
		"it took too long":            {context.DeadlineExceeded, backupwork.FailedInternal},
		"something nobody thought of": {errors.New("x"), backupwork.FailedInternal},
	} {
		if got := reasonOf(tc.err).code; got != tc.want {
			t.Errorf("%s: %q, want %q", name, got, tc.want)
		}
	}
	if text := reasonOf(withoutText(&pgconn.PgError{Code: "23505", Message: "a row", Detail: "a row"})).Error(); text != "PostgreSQL refused it (SQLSTATE 23505)" {
		t.Errorf("the log would say %q", text)
	}
}

func TestABackupOfANewerPostgreSQLIsRefused(t *testing.T) {
	for _, tc := range []struct {
		here         int
		from, detail string // no detail when it may come
	}{
		{18, "19.0", "19.0"}, {18, "19beta2", "19beta2"}, {17, "18.6", "18.6"}, {18, "20.1", "20.1"},
		{18, "18.99", ""}, {19, "18.6", ""}, {19, "17.11", ""}, {18, "", ""}, {18, "0.0", ""},
	} {
		err := (&server{major: tc.here}).reads(tc.from)
		if tc.detail == "" {
			if err != nil {
				t.Errorf("%q on %d: %v", tc.from, tc.here, err)
			}
			continue
		}
		if err == nil {
			t.Errorf("%q on %d was not refused", tc.from, tc.here)
		} else if why := reasonOf(err); why.code != backupwork.FailedMajor || why.detail != tc.detail {
			t.Errorf("%q on %d: %s %q", tc.from, tc.here, why.code, why.detail)
		}
	}

	// It is said before anything is looked up or made: this job has no PostgreSQL at all.
	backup := &chosen{inventory: &backupwork.Inventory{PostgreSQL: 190000, Databases: []backupwork.Database{{Name: "shop"}}},
		files: []chosenFile{{File: backupwork.File{Database: "shop"}}}}
	for _, way := range []backupwork.Way{backupwork.Beside, backupwork.Replace, backupwork.Back} {
		j := &restoreJob{server: &server{major: 18}}
		err := j.restoreFrom(t.Context(), backupwork.Request{Database: "shop", Way: way}, backup, nil)
		if err == nil || reasonOf(err).code != backupwork.FailedMajor || reasonOf(err).detail != "19.0" {
			t.Errorf("%s: %v", way, err)
		}
	}
}

func TestASessionThatEndsWithoutAWordIsAnOutage(t *testing.T) {
	listener, err := net.Listen("tcp", loopback+":0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	asked := make(chan func(), 1) // what happens at the first question, before the end
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			server := pgproto3.NewBackend(conn, conn)
			if _, err := server.ReceiveStartupMessage(); err == nil {
				server.Send(&pgproto3.AuthenticationOk{})
				server.Send(&pgproto3.ReadyForQuery{TxStatus: 'I'})
				if server.Flush() == nil {
					_, _ = server.Receive()
					(<-asked)()
				}
			}
			_ = conn.Close()
		}
	}()
	open := func() *pgx.Conn {
		conn, err := pgx.Connect(t.Context(), "postgres://x@"+listener.Addr().String()+"/x?sslmode=disable")
		if err != nil {
			t.Fatal(err)
		}
		return conn
	}
	var one int
	conn := open()
	asked <- func() {}
	for what, err := range map[string]error{
		"the question that was asked": conn.QueryRow(t.Context(), `SELECT 1`).Scan(&one),
		"the next one":                conn.QueryRow(t.Context(), `SELECT 1`).Scan(&one),
		"a transaction":               pgx.BeginFunc(t.Context(), conn, func(pgx.Tx) error { return nil }),
	} {
		if !gone(fmt.Errorf("x: %w", withoutText(err))) {
			t.Errorf("%s: %v", what, err)
		}
	}
	// The end of the job looks the same to the session.
	ctx, cancel := context.WithCancel(t.Context())
	conn = open()
	asked <- func() { cancel(); time.Sleep(50 * time.Millisecond) }
	if err := conn.QueryRow(ctx, `SELECT 1`).Scan(&one); reasonOf(withoutText(err)).code != backupwork.FailedInterrupted {
		t.Errorf("a question that was given up: %v", err)
	}
}

func TestPgBouncerGetsNamesThatItCanRead(t *testing.T) {
	long := strings.Repeat("x", backupwork.MaxName)
	for name, want := range map[string]string{"shop": `"shop"`, `a"b`: `"a""b"`, long: long, long[1:] + "X": `"` + long[1:] + `X"`} {
		if got := poolName(name); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
