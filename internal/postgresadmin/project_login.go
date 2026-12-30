package postgresadmin

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"sync"

	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgproto3"
)

// ProjectLogin signs in to a project database as the role that owns it.
//
// Redgres touches project data only this way. Triggers, defaults, casts, row
// policies and index expressions belong to the project, and PostgreSQL runs them
// with the rights of whoever reads or changes a row. Switching the role inside
// an administrator session would not hold them back: a function can switch it
// back.
type ProjectLogin struct {
	Database string
	Role     string
	Password string
}

// String keeps the password out of whatever prints a login.
func (l ProjectLogin) String() string { return l.Role + "@" + l.Database }

func (l ProjectLogin) GoString() string { return l.String() }

// LoginRefused is a 409: Redgres cannot sign in as the role of a database.
type LoginRefused struct {
	Message string
}

func (e LoginRefused) Error() string { return e.Message }

func (LoginRefused) Unwrap() error { return ErrConflict }

func passwordMissing(role string) LoginRefused {
	return LoginRefused{Message: "Redgres opens tables as " + role + " and has no saved password for that role. Rotate the password to save a new one."}
}

func passwordStale(role string) LoginRefused {
	return LoginRefused{Message: "The saved password of " + role + " no longer works. Rotate the password to save a new one."}
}

func loginNotAllowed(role string) LoginRefused {
	return LoginRefused{Message: "PostgreSQL does not let " + role + " sign in to this database from Redgres."}
}

func connectionsUsed(role string) LoginRefused {
	return LoginRefused{Message: "All connections that " + role + " may hold are in use. Allow more on the page of the database, or try again in a moment."}
}

// mapLoginError tells the limit of the role from that of the whole server: only the
// first one can be changed on the page of the database.
func mapLoginError(err error, role string) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "28P01":
			return passwordStale(role)
		case "28000", "42501":
			return loginNotAllowed(role)
		case "53300":
			if pgErr.Routine == roleLimitRoutine {
				return connectionsUsed(role)
			}
		}
	}
	return unavailable(err)
}

// projectLogin reads the saved password of the role that owns a database.
func (s *Service) projectLogin(ctx context.Context, row CatalogRow) (ProjectLogin, error) {
	if row.Owner == "" {
		return ProjectLogin{}, ErrNotFound
	}
	if s.vaultKey == "" {
		return ProjectLogin{}, passwordMissing(row.Owner)
	}
	token, err := s.catalog.EncryptedPassword(ctx, row.Owner)
	if errors.Is(err, ErrNotFound) && !row.Managed() {
		// It cannot be rotated either.
		return ProjectLogin{}, NotManaged{Role: row.Owner}
	}
	if errors.Is(err, ErrNotFound) {
		return ProjectLogin{}, passwordMissing(row.Owner)
	}
	if err != nil {
		return ProjectLogin{}, unavailable(err)
	}
	plain, err := secrets.Decrypt(s.vaultKey, token)
	if err != nil || len(plain) == 0 {
		return ProjectLogin{}, passwordStale(row.Owner)
	}
	return ProjectLogin{Database: row.Name, Role: row.Owner, Password: string(plain)}, nil
}

const (
	readLockTimeout        = "3s"
	readStatementTimeout   = "18s"
	changeLockTimeout      = "3s"
	changeStatementTimeout = "60s"
	// truncateLockTimeout is longer, because it waits for every table of a
	// database. Every other session queues behind that wait.
	truncateLockTimeout = "10s"

	// maxMessageBytes holds the largest row Redgres asks for. Errors and notices
	// that project code raises can be far larger.
	maxMessageBytes = 4*maxRowBytes + 1<<20
	// maxNoticeBytes ends a session that talks. Notices are off, but project code
	// can turn them on again and send a large one for each value it casts. Errors
	// count as well.
	maxNoticeBytes = 1 << 20
)

// noticeBytes counts every text of a notice, whoever fills it, and something for
// the notice itself: many empty ones are work as well.
func noticeBytes(notice *pgconn.Notice) int {
	size := 128
	for _, text := range []string{
		notice.Severity, notice.SeverityUnlocalized, notice.File, notice.Routine,
		notice.Code, notice.Message, notice.Detail, notice.Hint, notice.Where, notice.InternalQuery,
		notice.SchemaName, notice.TableName, notice.ColumnName, notice.DataTypeName, notice.ConstraintName,
	} {
		size += len(text)
	}
	return size
}

// limitNotices closes a session that sent more than maxNoticeBytes of notices
// and errors.
func limitNotices(config *pgconn.Config) {
	heard := 0
	config.OnNotice = func(conn *pgconn.PgConn, notice *pgconn.Notice) {
		heard += noticeBytes(notice)
		if heard > maxNoticeBytes {
			_ = conn.Conn().Close()
		}
	}
	keep := config.OnPgError
	config.OnPgError = func(conn *pgconn.PgConn, pgErr *pgconn.PgError) bool {
		heard += noticeBytes((*pgconn.Notice)(pgErr))
		return heard <= maxNoticeBytes && (keep == nil || keep(conn, pgErr))
	}
}

// projectConn is a session as the role of a project database. It starts with
// only pg_catalog in its search path, so that Redgres' own questions about a
// table cannot find an operator of the project first. Statements that touch rows
// run with the search path of the role, because triggers and casts expect it.
type projectConn struct {
	*pgx.Conn
	catalog    PoolCatalog
	login      ProjectLogin
	searchPath string
}

// takeSearchPathSQL reads the path before it changes it.
const takeSearchPathSQL = `
WITH role AS MATERIALIZED (SELECT pg_catalog.current_setting('search_path') AS path)
SELECT role.path FROM role WHERE pg_catalog.set_config('search_path', 'pg_catalog, pg_temp', false) IS NOT NULL`

// projectConfig bounds what project code can do to a session. PostgreSQL itself gives
// up on a read shortly before readTimeout; a canceled request alone could leave a long
// scan running on the server.
func (c PoolCatalog) projectConfig(login ProjectLogin) *pgx.ConnConfig {
	connCfg := c.targetConfig(login.Database)
	connCfg.User, connCfg.Password = login.Role, login.Password
	connCfg.RuntimeParams["lock_timeout"] = readLockTimeout
	connCfg.RuntimeParams["statement_timeout"] = readStatementTimeout
	connCfg.RuntimeParams["client_min_messages"] = "error"
	connCfg.BuildFrontend = func(r io.Reader, w io.Writer) *pgproto3.Frontend {
		frontend := pgproto3.NewFrontend(r, w)
		frontend.SetMaxBodyLen(maxMessageBytes)
		return frontend
	}
	limitNotices(&connCfg.Config)
	return connCfg
}

// connectProject opens a short-lived connection as the role of the database.
func (c PoolCatalog) connectProject(ctx context.Context, login ProjectLogin) (*projectConn, error) {
	if c.pool == nil {
		return nil, ErrUnavailable
	}
	connCfg := c.projectConfig(login)
	connectCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(connectCtx, connCfg)
	if err != nil {
		return nil, mapLoginError(err, login.Role)
	}
	project := &projectConn{Conn: conn, catalog: c, login: login}
	c.own.add(conn.PgConn().PID())
	if err := conn.QueryRow(connectCtx, takeSearchPathSQL).Scan(&project.searchPath); err != nil {
		project.close()
		return nil, unavailable(err)
	}
	return project, nil
}

// useProjectPath is for reading rows, which needs no transaction.
func (p *projectConn) useProjectPath(ctx context.Context) error {
	_, err := p.Exec(ctx, "SELECT pg_catalog.set_config('search_path', $1, false)", p.searchPath)
	return err
}

// change runs statements in one transaction. An application may hold a lock on
// the rows or the table: a change gives up early and says so instead of hanging
// until the request ends. When the transaction is over, the session is back at
// its own search path and limits.
func (p *projectConn) change(ctx context.Context, lockTimeout string, statements func(tx pgx.Tx) error) error {
	return p.catalog.runTx(ctx, p.Conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `SELECT
	pg_catalog.set_config('search_path', $1, true),
	pg_catalog.set_config('lock_timeout', $2, true),
	pg_catalog.set_config('statement_timeout', $3, true)`, p.searchPath, lockTimeout, changeStatementTimeout); err != nil {
			return err
		}
		return statements(tx)
	})
}

const endProjectSessionSQL = `
SELECT pg_catalog.pg_terminate_backend(pid)
FROM pg_catalog.pg_stat_activity
WHERE pid = $1 AND usename = $2 AND datname = $3`

var sessionLeftOnce sync.Once

// close also ends the server side of a session that was given up in the middle
// of a statement. Project code can catch a cancellation and go on, and would
// keep one of the few connections of its role. PostgreSQL allows this to a
// superuser and to a member of the role, which the administrator is for every
// role Redgres created.
func (p *projectConn) close() {
	abandoned := p.IsClosed()
	pid := p.PgConn().PID()
	defer p.catalog.own.remove(pid)
	closeConn(p.Conn)
	if !abandoned || pid == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), closeTimeout)
	defer cancel()
	if _, err := p.catalog.pool.Exec(ctx, endProjectSessionSQL, int32(pid), p.login.Role, p.login.Database); err != nil {
		sessionLeftOnce.Do(func() {
			slog.Warn("postgres.project_session_left", slog.String("role", p.login.Role), slog.String("database", p.login.Database))
		})
	}
}
