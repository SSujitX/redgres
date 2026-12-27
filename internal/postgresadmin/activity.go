package postgresadmin

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// What PostgreSQL does right now, and the two ways to stop it (ADR-035).

const (
	// QuerySlow is how long a query runs before the page Activity shows it, and
	// TransactionForgotten for how long an open transaction does nothing before it is
	// called forgotten. An application that works ends one within milliseconds.
	QuerySlow            = time.Second
	TransactionForgotten = time.Minute

	// activitySessions is how many sessions one answer has.
	activitySessions = 200

	// activityWait bounds a look, activityStatement one statement of it. The page asks
	// again every few seconds, and looks must not pile up on a server that hangs.
	activityWait      = 5 * time.Second
	activityStatement = 4 * time.Second
	// endWait is how long the end of a query or a connection is waited for.
	endWait = 3 * time.Second
	endPoll = 150 * time.Millisecond
)

// What a session belongs to. Only the ones of a project can be ended here.
const (
	SessionProject       = "project"
	SessionRedgres       = "redgres"
	SessionAdministrator = "administrator"
	SessionVacuum        = "vacuum"
	SessionRestore       = "restore"
	SessionReplication   = "replication"
	SessionSystem        = "system"
	SessionOther         = "other"
)

// What a session does.
const (
	SessionRuns = "running"
	SessionOpen = "open" // a transaction is open, and nothing runs in it
	SessionIdle = "idle"
	SessionSays = "unknown" // it does not say what it does
)

// What a query waits for.
const (
	WaitsLock     = "lock"
	WaitsDisk     = "disk"
	WaitsClient   = "client" // the program does not take the answer
	WaitsTimer    = "timer"  // it was told to wait, with pg_sleep
	WaitsInternal = "internal"
)

// Activity is one look at what PostgreSQL does.
type Activity struct {
	At time.Time `json:"at"`
	// SeesAll is false when PostgreSQL hides the sessions of the roles that the
	// administrator does not belong to: it was never given pg_read_all_stats.
	SeesAll     bool              `json:"sees_all"`
	Connections ConnectionsInUse  `json:"connections"`
	Sessions    []ActivitySession `json:"sessions"`
	// More says that there are more such sessions than are in the list.
	More bool `json:"more"`
}

// ConnectionsInUse is how many connections PostgreSQL has left, and who uses them.
type ConnectionsInUse struct {
	Used int `json:"used"`
	Max  int `json:"max"`
	// Kept is how many of Max only administrators get.
	Kept      int                 `json:"kept"`
	Databases []ConnectionsOfBase `json:"databases"`
}

// ConnectionsOfBase counts the connections to one database: those that run a query, and
// those with an open transaction in which nothing runs.
type ConnectionsOfBase struct {
	Database string `json:"database"`
	Used     int    `json:"used"`
	Running  int    `json:"running"`
	Open     int    `json:"open"`
	Owner    string `json:"-"`
	// Project says that it is one of the databases that the console manages.
	Project bool `json:"project" db:"-"`
}

// ActivitySession is one session that runs a query for longer than a second, forgot its
// transaction, or holds another one back.
type ActivitySession struct {
	// ID names this very query of this very connection. PostgreSQL gives the number of a
	// process to another one later, and PgBouncer the connection to another program.
	ID       string `json:"id"`
	PID      int32  `json:"pid"`
	Who      string `json:"who"`
	Database string `json:"database"`
	User     string `json:"user"`
	// Program is what the client calls itself, Client its address or "local".
	Program string `json:"program"`
	Client  string `json:"client"`
	State   string `json:"state"`
	// Seconds is for how long that has been so, TransactionSeconds for how long its
	// transaction has been open. It is null without one.
	Seconds            int64  `json:"seconds"`
	TransactionSeconds *int64 `json:"transaction_seconds"`
	Waits              string `json:"waits"`
	// BlockedBy are the processes that hold it back. 0 is a transaction that was
	// prepared and never finished: it has no process.
	BlockedBy []int32 `json:"blocked_by"`
	// Blocks is true when another session waits for this one.
	Blocks bool `json:"blocks"`
	// Query is the start of the query that runs, or of the last one that ran. Texts in
	// quotes are left out.
	Query  string `json:"query"`
	Cut    bool   `json:"cut"`
	MayEnd bool   `json:"may_end"`
}

// SessionFacts is what PostgreSQL says about one session.
type SessionFacts struct {
	PID                      int32
	Backend, Database, User  string
	Superuser, Replicates    bool
	Member                   bool // the administrator belongs to its role, or to all
	Own                      bool // the console itself opened it as the role of a project
	Program, Client          string
	State, WaitType          string
	BackendStart, QueryStart int64 // microseconds since 1970
	SinceQuery, SinceState   int64 // seconds
	SinceTransaction         *int64
	BlockedBy                []int32
	Blocks                   bool
	Query                    []byte
}

// ActivityFacts is the whole of it.
type ActivityFacts struct {
	At          time.Time
	SeesAll     bool
	Connections ConnectionsInUse
	Sessions    []SessionFacts // one more than activitySessions when there are more
}

// SessionID names one query of one connection: the process, when it began, and when its
// query began.
type SessionID struct {
	PID          int32
	BackendStart int64
	QueryStart   int64
}

var sessionIDPattern = regexp.MustCompile(`^([1-9][0-9]{0,9})-([1-9][0-9]{0,18})-([1-9][0-9]{0,18})$`)

func (id SessionID) String() string {
	return fmt.Sprintf("%d-%d-%d", id.PID, id.BackendStart, id.QueryStart)
}

// ParseSessionID reads the id of an ActivitySession.
func ParseSessionID(text string) (SessionID, error) {
	parts := sessionIDPattern.FindStringSubmatch(text)
	if parts == nil {
		return SessionID{}, ErrInvalidIdentifier
	}
	pid, err := strconv.ParseInt(parts[1], 10, 32)
	backend, backendErr := strconv.ParseInt(parts[2], 10, 64)
	query, queryErr := strconv.ParseInt(parts[3], 10, 64)
	if err != nil || backendErr != nil || queryErr != nil {
		return SessionID{}, ErrInvalidIdentifier
	}
	return SessionID{PID: int32(pid), BackendStart: backend, QueryStart: query}, nil
}

// EndedSession is a session that was asked to stop, for the audit and the answer.
type EndedSession struct {
	Database, User string
	Seconds        int64
	// Stopped is false when it was still there after endWait.
	Stopped bool
}

const (
	sessionGoneMessage     = "This has ended by itself in the meantime. Nothing was stopped."
	sessionKeptMessage     = "Redgres stops only the queries and connections of project users. This one belongs to PostgreSQL, to Redgres itself or to an administrator."
	nothingRunsMessage     = "No query runs in this connection, so there is nothing to cancel. End the connection instead."
	noConnectionsMessage   = "All connections of PostgreSQL are in use, so Redgres gets none either. It keeps trying."
	noRoomToMeasureMessage = "All connections of PostgreSQL are in use, so the tables cannot be measured now."
)

// SessionGone is a 409: the query or the connection is not the one that was shown.
type SessionGone struct{}

func (SessionGone) Error() string { return sessionGoneMessage }

func (SessionGone) Unwrap() error { return ErrConflict }

// NothingRuns is a 409: a query was to be canceled where none runs.
type NothingRuns struct{}

func (NothingRuns) Error() string { return nothingRunsMessage }

func (NothingRuns) Unwrap() error { return ErrConflict }

// SessionKept is a 403: the session does not belong to a project.
type SessionKept struct{}

func (SessionKept) Error() string { return sessionKeptMessage }

func (SessionKept) Unwrap() error { return ErrProtected }

// NoConnectionLeft is a 503: PostgreSQL answers, and has no connection for Redgres.
type NoConnectionLeft struct {
	Message string
}

func (e NoConnectionLeft) Error() string { return e.Message }

func (NoConnectionLeft) Unwrap() error { return ErrUnavailable }

func mapActivityError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "53300" {
		return NoConnectionLeft{Message: noConnectionsMessage}
	}
	return ErrUnavailable
}

// ActivitySource is the part of PostgreSQL behind the page Activity.
type ActivitySource interface {
	ActivityNow(ctx context.Context) (ActivityFacts, error)
	// SessionNow returns ErrNotFound when the session or its query is another one now.
	SessionNow(ctx context.Context, id SessionID) (SessionFacts, error)
	// CancelQuery and EndSession do nothing and return false unless the session is still
	// the same one and belongs to a role that PostgreSQL lets the administrator stop.
	CancelQuery(ctx context.Context, id SessionID) (bool, error)
	EndSession(ctx context.Context, id SessionID) (bool, error)
	StatementTimes(ctx context.Context) (StatementTimes, error)
	DatabaseSizes(ctx context.Context) ([]DatabaseSize, error)
	LargestTables(ctx context.Context, database string, most int) ([]TableUse, error)
}

// ActivityInventory is what the console offers of it.
type ActivityInventory interface {
	Activity(ctx context.Context) (Activity, error)
	CancelQuery(ctx context.Context, id SessionID) (EndedSession, error)
	EndConnection(ctx context.Context, id SessionID) (EndedSession, error)
	SlowQueries(ctx context.Context) (SlowQueries, error)
	LargestTables(ctx context.Context) (LargestTables, error)
}

// ownSessions are the connections that the console opened as the role of a project, to
// read or change rows for the owner. PostgreSQL cannot tell them from those of the
// website, and the name a program gives itself proves nothing.
type ownSessions struct {
	mu   sync.Mutex
	pids map[uint32]int
}

func (o *ownSessions) add(pid uint32) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.pids == nil {
		o.pids = map[uint32]int{}
	}
	o.pids[pid]++
}

func (o *ownSessions) remove(pid uint32) {
	if o == nil {
		return
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.pids[pid]--; o.pids[pid] <= 0 {
		delete(o.pids, pid)
	}
}

func (o *ownSessions) has(pid int32) bool {
	if o == nil {
		return false
	}
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.pids[uint32(pid)] > 0
}

// watchPoolConfig is the one connection of the page Activity. It is opened at the start
// and kept, because the page is needed most when the websites have taken all others.
func watchPoolConfig(cfg config.Config, password string) (*pgxpool.Config, error) {
	poolCfg, err := adminPoolConfig(cfg, password)
	if err != nil {
		return nil, err
	}
	poolCfg.MaxConns, poolCfg.MinConns = 1, 1
	// Given back once an hour, it could be taken by a website and never come back.
	poolCfg.MaxConnLifetime = 365 * 24 * time.Hour
	poolCfg.HealthCheckPeriod = 15 * time.Second
	for name, value := range map[string]string{
		"search_path": "pg_catalog",
		// The text of a query is in the encoding of its database. PostgreSQL must not
		// refuse the whole list because one website has another one.
		"client_encoding":     "SQL_ASCII",
		"statement_timeout":   strconv.FormatInt(activityStatement.Milliseconds(), 10),
		"lock_timeout":        "1000",
		"transaction_timeout": "0", "idle_session_timeout": "0", "idle_in_transaction_session_timeout": "0",
	} {
		poolCfg.ConnConfig.RuntimeParams[name] = value
	}
	return poolCfg, nil
}

// connectWatchPool returns at once. The pool opens its connection by itself, and again
// when PostgreSQL was restarted.
func connectWatchPool(ctx context.Context, cfg config.Config, password string) (*pgxpool.Pool, error) {
	poolCfg, err := watchPoolConfig(cfg, password)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, ErrUnavailable
	}
	return pool, nil
}

func (c PoolCatalog) watcher(ctx context.Context) (*pgxpool.Conn, error) {
	pool := c.watch
	if pool == nil {
		pool = c.pool
	}
	if pool == nil {
		return nil, ErrUnavailable
	}
	conn, err := pool.Acquire(ctx)
	if err != nil {
		return nil, mapActivityError(err)
	}
	return conn, nil
}

const activityServerSQL = `
SELECT
	pg_catalog.clock_timestamp(),
	pg_catalog.pg_has_role('pg_read_all_stats', 'USAGE'),
	pg_catalog.current_setting('max_connections')::pg_catalog.int4,
	pg_catalog.current_setting('superuser_reserved_connections')::pg_catalog.int4
		+ pg_catalog.current_setting('reserved_connections')::pg_catalog.int4
`

// The administrator may not see what kind of process a hidden session is. It still sees
// the user, and only sessions of a client have one next to a database.
const activityConnectionsSQL = `
SELECT
	COALESCE(datname::pg_catalog.text, ''),
	pg_catalog.count(*)::pg_catalog.int4,
	(pg_catalog.count(*) FILTER (WHERE state = 'active'))::pg_catalog.int4,
	(pg_catalog.count(*) FILTER (WHERE state LIKE 'idle in transaction%'))::pg_catalog.int4,
	COALESCE((SELECT pg_catalog.pg_get_userbyid(d.datdba)::pg_catalog.text FROM pg_catalog.pg_database d WHERE d.oid = datid), '')
FROM pg_catalog.pg_stat_activity
WHERE datid IS NOT NULL
  AND usesysid IS NOT NULL
  AND (backend_type IS NULL OR backend_type = 'client backend')
GROUP BY datid, datname
ORDER BY 2 DESC, 1
LIMIT 500
`

// sessionColumns are the facts about one row s of pg_stat_activity and its role r. The
// number of a process, both starts and the query leave PostgreSQL in one row, so they
// belong together. Times are whole microseconds: rounded ones could never be compared
// again. Of the query it takes queryBytes, and counts bytes and not letters, because
// PostgreSQL refuses to count the letters of another encoding.
const sessionColumns = `
	s.pid,
	COALESCE(s.backend_type, ''),
	COALESCE(s.datname::pg_catalog.text, ''),
	COALESCE(s.usename::pg_catalog.text, ''),
	COALESCE(r.rolsuper, false),
	COALESCE(r.rolreplication, false),
	COALESCE(pg_catalog.pg_has_role(s.usesysid, 'USAGE'), false),
	COALESCE(s.application_name, ''),
	COALESCE(pg_catalog.host(s.client_addr), 'local'),
	COALESCE(s.state, ''),
	COALESCE(s.wait_event_type, ''),
	COALESCE((EXTRACT(EPOCH FROM s.backend_start) * 1000000)::pg_catalog.int8, 0),
	COALESCE((EXTRACT(EPOCH FROM s.query_start) * 1000000)::pg_catalog.int8, 0),
	COALESCE(GREATEST(EXTRACT(EPOCH FROM pg_catalog.clock_timestamp() - s.query_start), 0)::pg_catalog.int8, 0),
	COALESCE(GREATEST(EXTRACT(EPOCH FROM pg_catalog.clock_timestamp() - s.state_change), 0)::pg_catalog.int8, 0),
	GREATEST(EXTRACT(EPOCH FROM pg_catalog.clock_timestamp() - s.xact_start), 0)::pg_catalog.int8,
	COALESCE(pg_catalog.substring(pg_catalog.textsend(s.query), 1, 4096), '')`

// Whoever holds another one back is in the list, whatever it does: that is mostly a
// transaction that nobody ended. pg_blocking_pids looks through all locks, so it is only
// asked for a session that waits for one.
const activitySessionsSQL = `
WITH seen AS MATERIALIZED (
	SELECT a.*, CASE WHEN a.wait_event_type = 'Lock' THEN pg_catalog.pg_blocking_pids(a.pid) ELSE '{}' END AS blocked_by
	FROM pg_catalog.pg_stat_activity a
	WHERE a.pid <> pg_catalog.pg_backend_pid()
), holders AS MATERIALIZED (
	SELECT DISTINCT pg_catalog.unnest(blocked_by) AS pid FROM seen
)
SELECT ` + sessionColumns + `,
	s.blocked_by,
	h.pid IS NOT NULL
FROM seen s
LEFT JOIN holders h ON h.pid = s.pid
LEFT JOIN pg_catalog.pg_roles r ON r.oid = s.usesysid
WHERE h.pid IS NOT NULL
   OR (s.backend_type IN ('client backend', 'autovacuum worker') AND (
	(s.state IN ('active', 'fastpath function call') AND s.query_start <= pg_catalog.clock_timestamp() - pg_catalog.make_interval(secs => $1))
	OR (s.state LIKE 'idle in transaction%' AND s.state_change <= pg_catalog.clock_timestamp() - pg_catalog.make_interval(secs => $2))))
ORDER BY (h.pid IS NOT NULL) DESC, LEAST(s.query_start, s.state_change), s.pid
LIMIT $3
`

// sameProcess is true for exactly the query that the owner saw.
const sameProcess = `s.pid = $1
  AND (EXTRACT(EPOCH FROM s.backend_start) * 1000000)::pg_catalog.int8 = $2
  AND (EXTRACT(EPOCH FROM s.query_start) * 1000000)::pg_catalog.int8 = $3`

const sessionNowSQL = `
SELECT ` + sessionColumns + `, '{}'::pg_catalog.int4[], false
FROM pg_catalog.pg_stat_activity s
LEFT JOIN pg_catalog.pg_roles r ON r.oid = s.usesysid
WHERE ` + sameProcess

// The question and the signal are one statement. PostgreSQL itself looks at a process
// and then sends it a signal in just this way, so there is no shorter moment in which
// the number could change hands.
//
// PostgreSQL also refuses the session of a superuser, and one of a role that the
// administrator does not belong to. Asked first, that is an answer and not an error.
const signalSessionSQL = `
FROM pg_catalog.pg_stat_activity s
JOIN pg_catalog.pg_roles r ON r.oid = s.usesysid
WHERE ` + sameProcess + `
  AND s.backend_type = 'client backend'
  AND NOT r.rolsuper
  AND NOT r.rolreplication
  AND pg_catalog.pg_has_role(s.usesysid, 'USAGE')`

const (
	cancelQuerySQL = `SELECT pg_catalog.pg_cancel_backend(s.pid)` + signalSessionSQL + ` AND s.state IN ('active', 'fastpath function call')`
	endSessionSQL  = `SELECT pg_catalog.pg_terminate_backend(s.pid)` + signalSessionSQL
)

func scanSession(row pgx.CollectableRow) (SessionFacts, error) {
	var facts SessionFacts
	err := row.Scan(&facts.PID, &facts.Backend, &facts.Database, &facts.User, &facts.Superuser, &facts.Replicates, &facts.Member,
		&facts.Program, &facts.Client, &facts.State, &facts.WaitType, &facts.BackendStart, &facts.QueryStart,
		&facts.SinceQuery, &facts.SinceState, &facts.SinceTransaction, &facts.Query, &facts.BlockedBy, &facts.Blocks)
	return facts, err
}

// ActivityNow asks three questions in one go. PostgreSQL answers them in one transaction,
// and there the list of the sessions stays the same.
func (c PoolCatalog) ActivityNow(ctx context.Context) (ActivityFacts, error) {
	conn, err := c.watcher(ctx)
	if err != nil {
		return ActivityFacts{}, err
	}
	defer conn.Release()
	batch := &pgx.Batch{}
	batch.Queue(activityServerSQL)
	batch.Queue(activityConnectionsSQL)
	batch.Queue(activitySessionsSQL, QuerySlow.Seconds(), TransactionForgotten.Seconds(), activitySessions+1)
	answers := conn.SendBatch(ctx, batch)
	defer answers.Close()

	var out ActivityFacts
	use := &out.Connections
	if err := answers.QueryRow().Scan(&out.At, &out.SeesAll, &use.Max, &use.Kept); err != nil {
		return ActivityFacts{}, mapActivityError(err)
	}
	rows, err := answers.Query()
	if err != nil {
		return ActivityFacts{}, mapActivityError(err)
	}
	if use.Databases, err = pgx.CollectRows(rows, pgx.RowToStructByPos[ConnectionsOfBase]); err != nil {
		return ActivityFacts{}, mapActivityError(err)
	}
	if rows, err = answers.Query(); err != nil {
		return ActivityFacts{}, mapActivityError(err)
	}
	if out.Sessions, err = pgx.CollectRows(rows, scanSession); err != nil {
		return ActivityFacts{}, mapActivityError(err)
	}
	for i := range out.Sessions {
		out.Sessions[i].Own = c.own.has(out.Sessions[i].PID)
	}
	return out, nil
}

func (c PoolCatalog) SessionNow(ctx context.Context, id SessionID) (SessionFacts, error) {
	conn, err := c.watcher(ctx)
	if err != nil {
		return SessionFacts{}, err
	}
	defer conn.Release()
	rows, err := conn.Query(ctx, sessionNowSQL, id.PID, id.BackendStart, id.QueryStart)
	if err != nil {
		return SessionFacts{}, mapActivityError(err)
	}
	facts, err := pgx.CollectOneRow(rows, scanSession)
	if errors.Is(err, pgx.ErrNoRows) {
		return SessionFacts{}, ErrNotFound
	}
	if err != nil {
		return SessionFacts{}, mapActivityError(err)
	}
	facts.Own = c.own.has(facts.PID)
	return facts, nil
}

func (c PoolCatalog) CancelQuery(ctx context.Context, id SessionID) (bool, error) {
	return c.signalSession(ctx, cancelQuerySQL, id)
}

func (c PoolCatalog) EndSession(ctx context.Context, id SessionID) (bool, error) {
	return c.signalSession(ctx, endSessionSQL, id)
}

func (c PoolCatalog) signalSession(ctx context.Context, sql string, id SessionID) (bool, error) {
	conn, err := c.watcher(ctx)
	if err != nil {
		return false, err
	}
	defer conn.Release()
	var sent bool
	err = conn.QueryRow(ctx, sql, id.PID, id.BackendStart, id.QueryStart).Scan(&sent)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, mapActivityError(err)
	}
	return sent, nil
}

// who says what a session belongs to. Whatever is not clearly a program of a project is
// something else, and then nothing here ends it.
func (p Policy) who(facts SessionFacts) string {
	switch {
	case facts.Backend == "autovacuum worker":
		return SessionVacuum
	case facts.Backend == "walsender" || facts.Replicates && !facts.Superuser:
		return SessionReplication
	case facts.User == "" || facts.Backend != "client backend" && facts.Backend != "":
		return SessionSystem
	case facts.Own || facts.User == p.adminUser:
		return SessionRedgres
	case strings.HasPrefix(facts.Database, backupwork.RestoreDatabasePrefix), strings.HasPrefix(facts.User, backupwork.RestoreRolePrefix):
		return SessionRestore
	case facts.Superuser:
		return SessionAdministrator
	case !facts.Member || facts.Backend == "" || p.OwnerDenied(facts.User) || p.DatabaseDenied(facts.Database):
		return SessionOther
	}
	return SessionProject
}

func (facts SessionFacts) state() string {
	switch {
	case facts.State == "active" || facts.State == "fastpath function call":
		return SessionRuns
	case strings.HasPrefix(facts.State, "idle in transaction"):
		return SessionOpen
	case facts.State == "idle":
		return SessionIdle
	}
	return SessionSays
}

// waits is only said of a query that runs. A session in which nothing runs always waits
// for its program.
func (facts SessionFacts) waits() string {
	if facts.state() != SessionRuns {
		return ""
	}
	switch facts.WaitType {
	case "":
		return ""
	case "Lock":
		return WaitsLock
	case "IO":
		return WaitsDisk
	case "Client":
		return WaitsClient
	case "Timeout":
		return WaitsTimer
	}
	return WaitsInternal
}

func (p Policy) session(facts SessionFacts) ActivitySession {
	out := ActivitySession{
		ID:       SessionID{PID: facts.PID, BackendStart: facts.BackendStart, QueryStart: facts.QueryStart}.String(),
		PID:      facts.PID,
		Who:      p.who(facts),
		Database: readable(facts.Database), User: readable(facts.User), Program: readable(facts.Program), Client: facts.Client,
		State:              facts.state(),
		Seconds:            facts.SinceState,
		TransactionSeconds: facts.SinceTransaction,
		Waits:              facts.waits(),
		BlockedBy:          []int32{},
		Blocks:             facts.Blocks,
	}
	if out.State == SessionRuns {
		out.Seconds = facts.SinceQuery
	}
	// Processes of one query can stand in the way together, and then count several times.
	for _, pid := range facts.BlockedBy {
		if !slices.Contains(out.BlockedBy, pid) {
			out.BlockedBy = append(out.BlockedBy, pid)
		}
	}
	if string(facts.Query) != "<insufficient privilege>" {
		out.Query, out.Cut = startOfQuery(facts.Query)
	}
	// Without the start of a query nobody can say later that it is still the same one.
	out.MayEnd = out.Who == SessionProject && facts.BackendStart > 0 && facts.QueryStart > 0
	return out
}

// readable is for names. They are bytes of a database with any encoding.
func readable(name string) string { return strings.ToValidUTF8(name, "\uFFFD") }

// Activity is what PostgreSQL does right now that takes long, stands in the way or was
// forgotten, and how many connections are left.
func (s *Service) Activity(ctx context.Context) (Activity, error) {
	if s == nil || s.catalog == nil {
		return Activity{}, ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, activityWait)
	defer cancel()
	facts, err := s.catalog.ActivityNow(ctx)
	if err != nil {
		return Activity{}, mapCatalogError(err)
	}
	out := Activity{At: facts.At.UTC(), SeesAll: facts.SeesAll, Connections: facts.Connections, Sessions: []ActivitySession{}}
	if len(facts.Sessions) > activitySessions {
		facts.Sessions, out.More = facts.Sessions[:activitySessions], true
	}
	for _, session := range facts.Sessions {
		out.Sessions = append(out.Sessions, s.policy.session(session))
	}
	out.Connections.Databases = []ConnectionsOfBase{}
	for _, base := range facts.Connections.Databases {
		// Somebody is connected, so it is open for connections.
		base.Project = s.policy.Manageable(CatalogRow{Name: base.Database, Owner: base.Owner, AllowConn: true})
		base.Database = readable(base.Database)
		out.Connections.Used += base.Used
		out.Connections.Databases = append(out.Connections.Databases, base)
	}
	return out, nil
}

// CancelQuery ends the query of a project and leaves its connection.
func (s *Service) CancelQuery(ctx context.Context, id SessionID) (EndedSession, error) {
	return s.stopSession(ctx, id, true)
}

// EndConnection ends a connection of a project with all it does. PostgreSQL takes its
// open transaction back.
func (s *Service) EndConnection(ctx context.Context, id SessionID) (EndedSession, error) {
	return s.stopSession(ctx, id, false)
}

func (s *Service) stopSession(ctx context.Context, id SessionID, query bool) (EndedSession, error) {
	if s == nil || s.catalog == nil {
		return EndedSession{}, ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, activityWait+endWait)
	defer cancel()
	facts, err := s.catalog.SessionNow(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return EndedSession{}, SessionGone{}
	}
	if err != nil {
		return EndedSession{}, mapCatalogError(err)
	}
	shown := s.policy.session(facts)
	out := EndedSession{Database: shown.Database, User: shown.User, Seconds: shown.Seconds}
	signal := s.catalog.EndSession
	switch {
	case !shown.MayEnd:
		return out, SessionKept{}
	case query && shown.State != SessionRuns:
		return out, NothingRuns{}
	case query:
		signal = s.catalog.CancelQuery
	}
	sent, err := signal(ctx, id)
	if err != nil {
		return out, mapCatalogError(err)
	}
	if !sent {
		return out, SessionGone{}
	}
	out.Stopped = s.stopped(ctx, id, query)
	return out, nil
}

// stopped waits until the session is gone, or runs another query or none. PostgreSQL
// only says that it sent the signal. A query looks for it now and then, and one that
// writes a lot to a slow disk can take a while.
func (s *Service) stopped(ctx context.Context, id SessionID, query bool) bool {
	for deadline := time.Now().Add(endWait); ; {
		facts, err := s.catalog.SessionNow(ctx, id)
		if errors.Is(err, ErrNotFound) || err == nil && query && facts.state() != SessionRuns {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(endPoll):
		}
	}
}
