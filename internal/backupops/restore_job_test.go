package backupops

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"syscall"
	"testing"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/jackc/pgx/v5/pgconn"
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

func TestPgBouncerGetsNamesThatItCanRead(t *testing.T) {
	long := strings.Repeat("x", backupwork.MaxName)
	for name, want := range map[string]string{"shop": `"shop"`, `a"b`: `"a""b"`, long: long, long[1:] + "X": `"` + long[1:] + `X"`} {
		if got := poolName(name); got != want {
			t.Errorf("%s: %s", name, got)
		}
	}
}
