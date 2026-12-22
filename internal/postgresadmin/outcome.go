package postgresadmin

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	outcomeTimeout      = 10 * time.Second
	outcomePollInterval = 250 * time.Millisecond
	closeTimeout        = 5 * time.Second
)

// errOutcomeUnknown means the server may have applied a statement whose reply
// was lost. Callers must treat the change as possibly present.
var errOutcomeUnknown = fmt.Errorf("statement outcome unknown: %w", ErrUnavailable)

const currentTransactionSQL = `SELECT pg_catalog.pg_current_xact_id()::text`

const transactionStatusSQL = `SELECT COALESCE(pg_catalog.pg_xact_status($1::text::pg_catalog.xid8), '')`

// detached outlives a canceled request, so work that must not stop halfway
// keeps its own bound.
func detached(ctx context.Context, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), timeout)
}

func closeConn(conn *pgx.Conn) {
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	_ = conn.Close(ctx)
}

// serverRejected reports a definitive statement error: the server answered and
// rolled the statement back. FATAL answers, lost connections and expired
// contexts are ambiguous.
func serverRejected(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.SeverityUnlocalized == "ERROR"
}

// runTx runs statements in one transaction and returns nil exactly when the
// transaction committed, also when the reply to COMMIT was lost. Errors from
// statements are returned unchanged and mean nothing was applied.
func (c PoolCatalog) runTx(ctx context.Context, conn *pgx.Conn, statements func(tx pgx.Tx) error) error {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return ErrUnavailable
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
		defer cancel()
		_ = tx.Rollback(rctx)
	}()
	var xid string
	if err := tx.QueryRow(ctx, currentTransactionSQL).Scan(&xid); err != nil {
		return ErrUnavailable
	}
	if err := statements(tx); err != nil {
		return err
	}
	err = tx.Commit(ctx)
	if err == nil || serverRejected(err) || errors.Is(err, pgx.ErrTxCommitRollback) {
		return err
	}
	// Closing first makes the server finish or abort an open transaction.
	closeConn(conn)
	return c.transactionOutcome(ctx, xid)
}

func (c PoolCatalog) transactionOutcome(ctx context.Context, xid string) error {
	octx, cancel := detached(ctx, outcomeTimeout)
	defer cancel()
	for {
		var status string
		if err := c.pool.QueryRow(octx, transactionStatusSQL, xid).Scan(&status); err == nil {
			switch status {
			case "committed":
				return nil
			case "aborted":
				return ErrUnavailable
			}
		}
		if !waitOutcome(octx) {
			return errOutcomeUnknown
		}
	}
}

func waitOutcome(ctx context.Context) bool {
	select {
	case <-ctx.Done():
		return false
	case <-time.After(outcomePollInterval):
		return true
	}
}

// adminTx is runTx on a connection of the administrative pool.
func (c PoolCatalog) adminTx(ctx context.Context, statements ...string) error {
	if c.pool == nil {
		return ErrUnavailable
	}
	conn, err := c.pool.Acquire(ctx)
	if err != nil {
		return ErrUnavailable
	}
	defer conn.Release()
	err = c.runTx(ctx, conn.Conn(), func(tx pgx.Tx) error {
		for _, sql := range statements {
			if _, err := tx.Exec(ctx, sql); err != nil {
				return mapCreateSQLError(err)
			}
		}
		return nil
	})
	if err == nil || errors.Is(err, ErrUnavailable) || errors.Is(err, ErrConflict) {
		return err
	}
	return mapCreateSQLError(err)
}

type databaseCommand struct {
	sql string
	// prefix identifies the statement in pg_stat_activity.
	prefix string
	// stop ends the server process that received the statement. DROP DATABASE must be left to finish:
	// interrupting it leaves an unusable database behind.
	stop bool
	// applied reports whether the intended result is in place.
	applied func(context.Context) (bool, error)
}

const databaseCommandBackendSQL = `
SELECT CASE WHEN $3 THEN pg_catalog.pg_terminate_backend(pid) ELSE false END
FROM pg_catalog.pg_stat_activity
WHERE pid = $1
  AND usename = session_user
  AND ($3 OR (state = 'active' AND pg_catalog.starts_with(query, $2)))
`

// execDatabaseCommand runs CREATE or DROP DATABASE, which cannot be part of a
// transaction. When the reply is lost it waits until the server process is done
// and then inspects the result instead of guessing.
func (c PoolCatalog) execDatabaseCommand(ctx context.Context, command databaseCommand) error {
	if c.pool == nil {
		return ErrUnavailable
	}
	conn, err := c.pool.Acquire(ctx)
	if err != nil {
		return ErrUnavailable
	}
	pid := conn.Conn().PgConn().PID()
	_, err = conn.Conn().PgConn().Exec(ctx, command.sql).ReadAll()
	conn.Release()
	if err == nil {
		return nil
	}
	if serverRejected(err) {
		return mapCreateSQLError(err)
	}
	octx, cancel := detached(ctx, outcomeTimeout)
	defer cancel()
	for {
		tag, err := c.pool.Exec(octx, databaseCommandBackendSQL, int32(pid), command.prefix, command.stop)
		if err == nil && tag.RowsAffected() == 0 {
			applied, err := command.applied(octx)
			if err == nil {
				if applied {
					return nil
				}
				return ErrUnavailable
			}
		}
		if !waitOutcome(octx) {
			return errOutcomeUnknown
		}
	}
}
