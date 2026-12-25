package backupops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/jackc/pgx/v5"
)

const renameTime = 30 * time.Second

// changeTime is for all of an exchange. Nobody can stop it, so it stops itself.
var changeTime = 3 * time.Minute

// move gives a database another name. The numbers stay, so they show afterwards what
// has happened.
type move struct {
	OID  uint32 `json:"oid"`
	From string `json:"from"`
	To   string `json:"to"`
}

// moved says whether all databases have their new names. They change together.
func (s *server) moved(ctx context.Context, moves []move) (bool, error) {
	for _, m := range moves {
		if there, err := s.same(ctx, m.OID, m.To); err != nil || !there {
			return false, err
		}
	}
	return len(moves) > 0, nil
}

// prepared refuses databases in which a transaction waits for its second half: such a
// one is no session that could be ended, and only its owner knows what it is for.
func (s *server) prepared(ctx context.Context, databases ...uint32) error {
	var name *string
	if err := s.admin.QueryRow(ctx, `SELECT min(p.database) FROM pg_prepared_xacts p JOIN pg_database d ON d.datname = p.database WHERE d.oid = ANY($1)`, databases).Scan(&name); err != nil {
		return withoutText(err)
	}
	if name != nil {
		return &restoreError{code: backupwork.FailedPrepared, detail: plain(*name), err: fmt.Errorf("a prepared transaction holds %q", *name)}
	}
	return nil
}

// rename changes the names of databases in one transaction, with the statements that
// belong to it. A second session ends all others meanwhile. The first new name locks
// the database, so nobody gets in between: who comes waits, and is then told that this
// database is gone.
func (s *server) rename(ctx context.Context, moves []move, statements ...string) error {
	var databases []uint32
	names := "SELECT count(*) FROM pg_database WHERE false"
	for _, m := range moves {
		databases = append(databases, m.OID)
		names += fmt.Sprintf(" OR oid = %d AND datname = %s", m.OID, literal(m.From))
	}
	conn, err := s.connect(ctx, s.source.adminDB)
	if err != nil {
		return err
	}
	defer conn.Close(context.WithoutCancel(ctx))
	other, err := s.connect(ctx, s.source.adminDB)
	if err != nil {
		return err
	}
	defer other.Close(context.WithoutCancel(ctx))
	ending, stop := context.WithCancel(ctx)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		for ending.Err() == nil {
			_, _ = other.Exec(ending, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datid = ANY($1)`, databases)
			time.Sleep(20 * time.Millisecond)
		}
	}()
	for deadline := time.Now().Add(renameTime); ; {
		if err = s.prepared(ctx, databases...); err != nil {
			break
		}
		err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
			var n int
			if err := tx.QueryRow(ctx, names).Scan(&n); err != nil {
				return err
			}
			if n != len(moves) {
				return failedf(backupwork.FailedInUse, "somebody gave a database another name")
			}
			for _, m := range moves {
				if _, err := tx.Exec(ctx, "ALTER DATABASE "+ident(m.From)+" RENAME TO "+ident(m.To)); err != nil {
					return err
				}
			}
			for _, statement := range statements {
				if _, err := tx.Exec(ctx, statement); err != nil {
					return err
				}
			}
			done()
			return nil
		})
		// 55006: somebody is in one of them. 55P03: somebody holds a lock on one.
		if !hasCode(err, "55006", "55P03") || time.Now().After(deadline) || ctx.Err() != nil {
			break
		}
	}
	stop()
	<-ended
	if err == nil {
		done()
		return nil
	}
	// The answer to COMMIT can be lost.
	if s.admin.IsClosed() {
		again, connErr := s.connect(ctx, s.source.adminDB)
		if connErr != nil {
			return errors.Join(err, connErr)
		}
		s.admin = again
	}
	if changed, askErr := s.moved(ctx, moves); askErr != nil || changed {
		return askErr
	}
	if hasCode(err, "55006", "55P03") {
		return failed(backupwork.FailedInUse, withoutText(err))
	}
	return withoutText(err)
}

// aside are the statements that close a database to all applications and give it to
// redgres_admin.
func aside(name string, was held) []string {
	database := "DATABASE " + ident(name)
	from := []string{"PUBLIC", ident(was.Owner)}
	for _, g := range was.Grants {
		if to := ident(g.To); g.To != "" && !slices.Contains(from, to) {
			from = append(from, to)
		}
	}
	return []string{
		"ALTER " + database + " OWNER TO " + ident(adminRole),
		"REVOKE ALL ON " + database + " FROM " + strings.Join(from, ", ") + " CASCADE",
	}
}

// back are the statements that undo aside.
func back(name string, was held) []string {
	database := "DATABASE " + ident(name)
	statements := []string{
		"ALTER " + database + " OWNER TO " + ident(was.Owner),
		"REVOKE ALL ON " + database + " FROM PUBLIC, " + ident(was.Owner) + " CASCADE",
	}
	for _, g := range was.Grants {
		statements = append(statements, grantTo(g.Right, database, g.To, g.Grantable))
	}
	return statements
}
