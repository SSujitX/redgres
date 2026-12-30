package postgresadmin

import (
	"cmp"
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

	// activityWait is how long a look waits for its turn, and activityStatement what
	// PostgreSQL allows one statement of it. activityWork bounds all of them together and
	// is longer than the slowest look: when it ends first, the connection is lost.
	activityWait      = 5 * time.Second
	activityStatement = 2500 * time.Millisecond
	activityWork      = 12 * time.Second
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
	// SessionByHand is a program whose role somebody made by hand. PostgreSQL does not let
	// the console act for that one, so it cannot end it either.
	SessionByHand = "by_hand"
	SessionOther  = "other"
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
	Locks       LocksInUse        `json:"locks"`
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

// LocksInUse is how much of the room is taken that PostgreSQL has for the locks of all
// databases together.
type LocksInUse struct {
	Percent int `json:"percent"`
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
// transaction, holds another one back, or fills the room for locks.
type ActivitySession struct {
	// ID names this connection, its transaction and its query. PostgreSQL gives the number
	// of a process to another one later, and PgBouncer the connection to another program.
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
	// Locks is how many locks it holds while the room for them gets short. It is 0 while
	// there is enough, and when these are few.
	Locks int64 `json:"locks"`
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
	TransactionStart         int64 // 0 without one
	SinceQuery, SinceState   int64 // seconds
	SinceTransaction         *int64
	BlockedBy                []int32
	Blocks                   bool
	Locks                    int64 // 0 when these are few
	Query                    []byte
}

// ActivityFacts is the whole of it.
type ActivityFacts struct {
	At          time.Time
	SeesAll     bool
	Connections ConnectionsInUse
	Locks       LocksInUse
	Sessions    []SessionFacts // one more than activitySessions when there are more
}

// SessionID names what one connection did in one look: the process, when it began, when
// its transaction began, or 0 without one, and when its query began.
type SessionID struct {
	PID              int32
	BackendStart     int64
	TransactionStart int64
	QueryStart       int64
}

var sessionIDPattern = regexp.MustCompile(`^([1-9][0-9]{0,9})-([1-9][0-9]{0,18})-(0|[1-9][0-9]{0,18})-([1-9][0-9]{0,18})$`)

func (id SessionID) String() string {
	return fmt.Sprintf("%d-%d-%d-%d", id.PID, id.BackendStart, id.TransactionStart, id.QueryStart)
}

// sameQuery is what CancelQuery stops.
func (id SessionID) sameQuery(now SessionFacts) bool { return id.QueryStart == now.QueryStart }

// sameTransaction is what EndSession stops, and says the same as the statement
// sameTransactionSQL. A job that holds a lock runs one query after the other in one
// transaction, so another query is still the same. And a procedure that saves after each
// part has one transaction after the other in one query, so that is the same, too, also in
// the moment between two of them.
//
// Whoever kept others waiting without a transaction holds a lock of the whole connection
// (pg_advisory_lock). That is still so while others wait for it, whatever runs in it now.
// The id of a session that fills the room for locks has no transaction, because such a
// lock outlives it. It is the same one while it holds many.
func (id SessionID) sameTransaction(now SessionFacts) bool {
	if id.TransactionStart > 0 {
		return id.TransactionStart == now.TransactionStart || (now.TransactionStart > 0 || now.state() == SessionRuns) && id.sameQuery(now)
	}
	return id.sameQuery(now) || now.Blocks || now.Locks > 0
}

// ParseSessionID reads the id of an ActivitySession.
func ParseSessionID(text string) (SessionID, error) {
	parts := sessionIDPattern.FindStringSubmatch(text)
	if parts == nil {
		return SessionID{}, ErrInvalidIdentifier
	}
	pid, err := strconv.ParseInt(parts[1], 10, 32)
	backend, backendErr := strconv.ParseInt(parts[2], 10, 64)
	transaction, transactionErr := strconv.ParseInt(parts[3], 10, 64)
	query, queryErr := strconv.ParseInt(parts[4], 10, 64)
	if err != nil || backendErr != nil || transactionErr != nil || queryErr != nil {
		return SessionID{}, ErrInvalidIdentifier
	}
	return SessionID{PID: int32(pid), BackendStart: backend, TransactionStart: transaction, QueryStart: query}, nil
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
	sessionMovedMessage    = "What this connection was doing has ended by itself, and the connection goes on. Nothing was stopped."
	sessionKeptMessage     = "Redgres stops only the queries and connections of project users. This one belongs to PostgreSQL, to Redgres itself or to an administrator."
	sessionByHandMessage   = "The user of this connection was made by hand, and Redgres has no rights on it. So nothing was stopped."
	nothingRunsMessage     = "No query runs in this connection, so there is nothing to cancel. End the connection instead."
	noConnectionsMessage   = "All connections of PostgreSQL are in use, so Redgres gets none either. It keeps trying."
	noRoomToMeasureMessage = "All connections of PostgreSQL are in use, so the tables cannot be measured now."
	noRoomForLocksMessage  = "PostgreSQL has no room for locks left, so Redgres gets no answer from it. It keeps trying."
)

// SessionGone is a 409: the query or the connection that was shown is over.
type SessionGone struct{}

func (SessionGone) Error() string { return sessionGoneMessage }

func (SessionGone) Unwrap() error { return ErrConflict }

// SessionMoved is a 409: the connection is still there, and neither in the transaction nor
// in the query that was shown.
type SessionMoved struct{}

func (SessionMoved) Error() string { return sessionMovedMessage }

func (SessionMoved) Unwrap() error { return ErrConflict }

// NothingRuns is a 409: a query was to be canceled where none runs.
type NothingRuns struct{}

func (NothingRuns) Error() string { return nothingRunsMessage }

func (NothingRuns) Unwrap() error { return ErrConflict }

// SessionKept is a 403: the session does not belong to a project, or to a user that the
// console has no rights on.
type SessionKept struct {
	ByHand bool
}

func (e SessionKept) Error() string {
	if e.ByHand {
		return sessionByHandMessage
	}
	return sessionKeptMessage
}

func (SessionKept) Unwrap() error { return ErrProtected }

// NoConnectionLeft is a 503: PostgreSQL answers, and has no connection for Redgres.
type NoConnectionLeft struct {
	Message string
}

func (e NoConnectionLeft) Error() string { return e.Message }

func (NoConnectionLeft) Unwrap() error { return ErrUnavailable }

// NoRoomForLocks is a 503: PostgreSQL answers, and has no room for the locks that the
// answer needs.
type NoRoomForLocks struct{}

func (NoRoomForLocks) Error() string { return noRoomForLocksMessage }

func (NoRoomForLocks) Unwrap() error { return ErrUnavailable }

// mapActivityError tells a full server from one database, or one role, that has as many
// connections as somebody allowed it (reachable.go).
func mapActivityError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == "53300" {
		switch pgErr.Routine {
		case databaseLimitRoutine:
			return ErrUnavailable
		case roleLimitRoutine:
			return NoConnectionLeft{Message: adminLimitMessage}
		}
		return NoConnectionLeft{Message: noConnectionsMessage}
	}
	if noRoomForLocks(err) {
		return NoRoomForLocks{}
	}
	return ErrUnavailable
}

// ActivitySource is the part of PostgreSQL behind the page Activity.
type ActivitySource interface {
	ActivityNow(ctx context.Context) (ActivityFacts, error)
	// SessionNow says what the connection does now, whatever it did before. It returns
	// ErrNotFound when the connection is gone.
	SessionNow(ctx context.Context, id SessionID) (SessionFacts, error)
	// CancelQuery and EndSession do nothing and return false unless the session still runs
	// the same query, or for EndSession is in the same transaction, and belongs to a role
	// that PostgreSQL lets the administrator stop.
	CancelQuery(ctx context.Context, id SessionID) (bool, error)
	EndSession(ctx context.Context, id SessionID) (bool, error)
	StatementTimes(ctx context.Context) (StatementTimes, error)
	DatabaseSizes(ctx context.Context) ([]DatabaseSize, error)
	LargestTables(ctx context.Context, database string, most int) ([]TableUse, error)
	LockUse(ctx context.Context) (LockUse, error)
}

// ActivityInventory is what the console offers of it.
type ActivityInventory interface {
	Activity(ctx context.Context) (Activity, error)
	CancelQuery(ctx context.Context, id SessionID) (EndedSession, error)
	EndConnection(ctx context.Context, id SessionID) (EndedSession, error)
	SlowQueries(ctx context.Context) (SlowQueries, error)
	LargestTables(ctx context.Context) (LargestTables, error)
	LockUse(ctx context.Context) (LockUse, error)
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
		// One plan for each statement, whatever its values are: to make another one,
		// PostgreSQL may need locks when there is no room for them (activity_locks.go).
		"plan_cache_mode": "force_generic_plan",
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

// watched asks through the one connection of the page. A request that is broken off, by a
// browser that goes elsewhere or by its limit, must not break off the question: pgx closes
// a connection in the middle of a statement, a website takes the place, and on a full
// server the page then sees nothing any more. So PostgreSQL ends a statement that takes
// too long, and only a server that does not answer at all costs the connection. Also the
// pool asks through it, whether it is still alive, before it gives it away.
func (c PoolCatalog) watched(ctx context.Context, ask func(context.Context, *pgxpool.Conn) error) error {
	pool := c.watch
	if pool == nil {
		pool = c.pool
	}
	if pool == nil {
		return ErrUnavailable
	}
	turn, cancel := context.WithTimeout(context.WithoutCancel(ctx), activityWait)
	defer cancel()
	conn, err := pool.Acquire(turn)
	if err != nil {
		return mapActivityError(err)
	}
	defer conn.Release()
	if ctx.Err() != nil {
		return ErrUnavailable // nobody waits for the answer any more
	}
	work, done := context.WithTimeout(context.WithoutCancel(ctx), activityWork)
	defer done()
	return ask(work, conn)
}

// The administrator may not see what kind of process a hidden session is. It still sees
// the user, and only sessions of a client have one next to a database.
const activityConnectionsSQL = `
SELECT
	datid,
	pg_catalog.count(*)::pg_catalog.int4,
	(pg_catalog.count(*) FILTER (WHERE state = 'active'))::pg_catalog.int4,
	(pg_catalog.count(*) FILTER (WHERE state LIKE 'idle in transaction%'))::pg_catalog.int4
FROM pg_catalog.pg_stat_get_activity(NULL)
WHERE ` + clientSessionSQL + `
GROUP BY datid
ORDER BY 2 DESC, 1
LIMIT 500
`

// sessionColumns are the facts about one row s of pg_stat_get_activity, which is what
// stands behind pg_stat_activity, without the names (activity_locks.go says why). The
// number of a process, its three starts and the query leave PostgreSQL in one row, so they
// belong together. Times are whole microseconds: rounded ones could never be compared
// again. Of the query it takes queryBytes, and counts bytes and not letters, because
// PostgreSQL refuses to count the letters of another encoding.
const sessionColumns = `
	s.pid,
	COALESCE(s.backend_type, ''),
	COALESCE(s.datid, 0::pg_catalog.oid),
	COALESCE(s.usesysid, 0::pg_catalog.oid),
	COALESCE(pg_catalog.pg_has_role(s.usesysid, 'USAGE'), false),
	COALESCE(s.application_name, ''),
	COALESCE(pg_catalog.host(s.client_addr), 'local'),
	COALESCE(s.state, ''),
	COALESCE(s.wait_event_type, ''),
	COALESCE((EXTRACT(EPOCH FROM s.backend_start) * 1000000)::pg_catalog.int8, 0),
	COALESCE((EXTRACT(EPOCH FROM s.xact_start) * 1000000)::pg_catalog.int8, 0),
	COALESCE((EXTRACT(EPOCH FROM s.query_start) * 1000000)::pg_catalog.int8, 0),
	COALESCE(GREATEST(EXTRACT(EPOCH FROM pg_catalog.clock_timestamp() - s.query_start), 0)::pg_catalog.int8, 0),
	COALESCE(GREATEST(EXTRACT(EPOCH FROM pg_catalog.clock_timestamp() - s.state_change), 0)::pg_catalog.int8, 0),
	CASE WHEN s.xact_start IS NOT NULL THEN GREATEST(EXTRACT(EPOCH FROM pg_catalog.clock_timestamp() - s.xact_start), 0)::pg_catalog.int8 END,
	COALESCE(pg_catalog.substring(pg_catalog.textsend(s.query), 1, 4096), '')`

// Whoever holds another one back is in the list, whatever it does: that is mostly a
// transaction that nobody ended. So is whoever fills the room for locks. pg_blocking_pids
// looks through all locks, so it is only asked for a session that waits for one, and the
// locks are only counted when $4 says that the room for them gets short.
const activitySessionsSQL = `
WITH seen AS MATERIALIZED (
	SELECT a.*, CASE WHEN a.wait_event_type = 'Lock' THEN pg_catalog.pg_blocking_pids(a.pid) ELSE '{}' END AS blocked_by
	FROM pg_catalog.pg_stat_get_activity(NULL) a
	WHERE a.pid <> pg_catalog.pg_backend_pid()
), holders AS MATERIALIZED (
	SELECT DISTINCT pg_catalog.unnest(blocked_by) AS pid FROM seen
), crowd AS MATERIALIZED (
	SELECT pid, pg_catalog.count(*) AS locks
	FROM (` + heldLocksSQL + ` AND $4::pg_catalog.bool) held
	GROUP BY pid
	HAVING pg_catalog.count(*) > ` + lockShareSQL + `
)
SELECT ` + sessionColumns + `,
	s.blocked_by,
	h.pid IS NOT NULL,
	COALESCE(c.locks, 0)
FROM seen s
LEFT JOIN holders h ON h.pid = s.pid
LEFT JOIN crowd c ON c.pid = s.pid
WHERE h.pid IS NOT NULL
   OR c.pid IS NOT NULL
   OR (s.backend_type IN ('client backend', 'autovacuum worker') AND (
	(s.state IN ('active', 'fastpath function call') AND s.query_start <= pg_catalog.clock_timestamp() - pg_catalog.make_interval(secs => $1))
	OR (s.state LIKE 'idle in transaction%' AND s.state_change <= pg_catalog.clock_timestamp() - pg_catalog.make_interval(secs => $2))))
ORDER BY (h.pid IS NOT NULL) DESC, c.locks DESC NULLS LAST, LEAST(s.query_start, s.state_change), s.pid
LIMIT $3
`

const (
	// sameConnectionSQL is true for the connection that the owner saw.
	sameConnectionSQL = `s.pid = $1
  AND (EXTRACT(EPOCH FROM s.backend_start) * 1000000)::pg_catalog.int8 = $2`

	// inTheWaySQL is true while another session waits for this one.
	inTheWaySQL = `EXISTS (SELECT FROM pg_catalog.pg_stat_get_activity(NULL) w WHERE w.wait_event_type = 'Lock' AND s.pid = ANY (pg_catalog.pg_blocking_pids(w.pid)))`

	sameQuerySQL = `(EXTRACT(EPOCH FROM s.query_start) * 1000000)::pg_catalog.int8 = $4`

	runsSQL = `s.state IN ('active', 'fastpath function call')`

	// sameTransactionSQL is SessionID.sameTransaction.
	sameTransactionSQL = `CASE WHEN $5::pg_catalog.int8 > 0
	THEN (EXTRACT(EPOCH FROM s.xact_start) * 1000000)::pg_catalog.int8 = $5 OR (s.xact_start IS NOT NULL OR ` + runsSQL + `) AND ` + sameQuerySQL + `
	ELSE ` + sameQuerySQL + ` OR ` + inTheWaySQL + ` OR ` + ownLocksSQL + ` > 0 END`
)

const sessionNowSQL = `
SELECT ` + sessionColumns + `, '{}'::pg_catalog.int4[], ` + inTheWaySQL + `, ` + ownLocksSQL + `
FROM pg_catalog.pg_stat_get_activity($1) s
WHERE ` + sameConnectionSQL

// The question and the signal are one statement. PostgreSQL itself looks at a process
// and then sends it a signal in just this way, so there is no shorter moment in which
// the number could change hands.
//
// PostgreSQL also refuses the session of a superuser, and one of a role that the
// administrator does not belong to. Asked first, that is an answer and not an error. $3
// are the roles that are no superuser and not for replication, asked just before.
const signalSessionSQL = `
FROM pg_catalog.pg_stat_get_activity($1) s
WHERE ` + sameConnectionSQL + `
  AND s.backend_type = 'client backend'
  AND s.usesysid = ANY ($3::pg_catalog.oid[])
  AND pg_catalog.pg_has_role(s.usesysid, 'USAGE')
  AND `

const (
	cancelQuerySQL = `SELECT pg_catalog.pg_cancel_backend(s.pid)` + signalSessionSQL + sameQuerySQL + ` AND ` + runsSQL
	endSessionSQL  = `SELECT pg_catalog.pg_terminate_backend(s.pid)` + signalSessionSQL + sameTransactionSQL
)

// scanSession is how pgx reads one session. The names come from known.
func scanSession(known names) pgx.RowToFunc[SessionFacts] {
	return func(row pgx.CollectableRow) (SessionFacts, error) {
		var facts SessionFacts
		var database, role uint32
		err := row.Scan(&facts.PID, &facts.Backend, &database, &role, &facts.Member,
			&facts.Program, &facts.Client, &facts.State, &facts.WaitType, &facts.BackendStart, &facts.TransactionStart, &facts.QueryStart,
			&facts.SinceQuery, &facts.SinceState, &facts.SinceTransaction, &facts.Query, &facts.BlockedBy, &facts.Blocks, &facts.Locks)
		known.complete(&facts, database, role)
		return facts, err
	}
}

func askServer(ctx context.Context, conn *pgxpool.Conn) (ActivityFacts, lockCount, error) {
	var out ActivityFacts
	var locks lockCount
	err := conn.QueryRow(ctx, activityServerSQL).Scan(&out.At, &out.SeesAll, &out.Connections.Max, &out.Connections.Kept,
		&locks.taken, &locks.room, &locks.database, &locks.role, &locks.asker.PID, &locks.asker.BackendStart)
	out.Locks.Percent = locks.percent()
	return out, locks, err
}

// ActivityNow asks for the connections and the sessions in one go. PostgreSQL answers both
// in one transaction, and there the list of the sessions stays the same.
func (c PoolCatalog) ActivityNow(ctx context.Context) (ActivityFacts, error) {
	var out ActivityFacts
	err := c.watched(ctx, func(ctx context.Context, conn *pgxpool.Conn) error {
		known, err := c.namesNow(ctx, conn)
		if err != nil {
			return mapActivityError(err)
		}
		var locks lockCount
		if out, locks, err = askServer(ctx, conn); err != nil {
			return mapActivityError(err)
		}
		batch := &pgx.Batch{}
		batch.Queue(activityConnectionsSQL)
		batch.Queue(activitySessionsSQL, QuerySlow.Seconds(), TransactionForgotten.Seconds(), activitySessions+1, locks.crowded())
		answers := conn.SendBatch(ctx, batch)
		defer answers.Close()

		rows, err := answers.Query()
		if err != nil {
			return mapActivityError(err)
		}
		out.Connections.Databases, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (ConnectionsOfBase, error) {
			var one ConnectionsOfBase
			var database uint32
			err := row.Scan(&database, &one.Used, &one.Running, &one.Open)
			base, named := known.bases[database]
			if one.Database, one.Owner = base.name, base.owner; !named {
				one.Database = unnamed
			}
			return one, err
		})
		if err != nil {
			return mapActivityError(err)
		}
		slices.SortStableFunc(out.Connections.Databases, func(a, b ConnectionsOfBase) int {
			return cmp.Or(cmp.Compare(b.Used, a.Used), cmp.Compare(a.Database, b.Database))
		})
		if rows, err = answers.Query(); err != nil {
			return mapActivityError(err)
		}
		if out.Sessions, err = pgx.CollectRows(rows, scanSession(known)); err != nil {
			return mapActivityError(err)
		}
		return nil
	})
	if err != nil {
		return ActivityFacts{}, err
	}
	for i := range out.Sessions {
		out.Sessions[i].Own = c.own.has(out.Sessions[i].PID)
	}
	return out, nil
}

func (c PoolCatalog) SessionNow(ctx context.Context, id SessionID) (SessionFacts, error) {
	var facts SessionFacts
	err := c.watched(ctx, func(ctx context.Context, conn *pgxpool.Conn) error {
		known, err := c.namesNow(ctx, conn)
		if err != nil {
			return mapActivityError(err)
		}
		rows, err := conn.Query(ctx, sessionNowSQL, id.PID, id.BackendStart)
		if err != nil {
			return mapActivityError(err)
		}
		facts, err = pgx.CollectOneRow(rows, scanSession(known))
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return mapActivityError(err)
		}
		return nil
	})
	if err != nil {
		return SessionFacts{}, err
	}
	facts.Own = c.own.has(facts.PID)
	return facts, nil
}

func (c PoolCatalog) CancelQuery(ctx context.Context, id SessionID) (bool, error) {
	return c.signalSession(ctx, cancelQuerySQL, id, id.QueryStart)
}

func (c PoolCatalog) EndSession(ctx context.Context, id SessionID) (bool, error) {
	return c.signalSession(ctx, endSessionSQL, id, id.QueryStart, id.TransactionStart)
}

func (c PoolCatalog) signalSession(ctx context.Context, sql string, id SessionID, starts ...any) (bool, error) {
	var sent bool
	err := c.watched(ctx, func(ctx context.Context, conn *pgxpool.Conn) error {
		known, err := c.namesNow(ctx, conn)
		if err != nil {
			return mapActivityError(err)
		}
		err = conn.QueryRow(ctx, sql, append([]any{id.PID, id.BackendStart, known.ordinary()}, starts...)...).Scan(&sent)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return mapActivityError(err)
		}
		return nil
	})
	return sent, err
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
	case facts.Backend == "" || p.OwnerDenied(facts.User) || p.DatabaseDenied(facts.Database):
		return SessionOther
	case !facts.Member:
		return SessionByHand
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
		ID:       SessionID{PID: facts.PID, BackendStart: facts.BackendStart, TransactionStart: facts.TransactionStart, QueryStart: facts.QueryStart}.String(),
		PID:      facts.PID,
		Who:      p.who(facts),
		Database: readable(facts.Database), User: readable(facts.User), Program: readable(facts.Program), Client: facts.Client,
		State:              facts.state(),
		Seconds:            facts.SinceState,
		TransactionSeconds: facts.SinceTransaction,
		Waits:              facts.waits(),
		BlockedBy:          []int32{},
		Blocks:             facts.Blocks,
		Locks:              facts.Locks,
	}
	if facts.Locks > 0 {
		out.ID = SessionID{PID: facts.PID, BackendStart: facts.BackendStart, QueryStart: facts.QueryStart}.String()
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
	out := Activity{At: facts.At.UTC(), SeesAll: facts.SeesAll, Connections: facts.Connections, Locks: facts.Locks, Sessions: []ActivitySession{}}
	if len(facts.Sessions) > activitySessions {
		facts.Sessions, out.More = facts.Sessions[:activitySessions], true
	}
	for _, session := range facts.Sessions {
		out.Sessions = append(out.Sessions, s.policy.session(session))
	}
	out.Connections.Databases = []ConnectionsOfBase{}
	for _, base := range facts.Connections.Databases {
		// Somebody is connected, so it is open for connections. One without a name has no owner here.
		base.Project = base.Owner != "" && s.policy.Manageable(CatalogRow{Name: base.Database, Owner: base.Owner, AllowConn: true})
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
	signal, same, other := s.catalog.EndSession, id.sameTransaction, error(SessionMoved{})
	if query {
		signal, same, other = s.catalog.CancelQuery, id.sameQuery, SessionGone{}
	}
	switch {
	case !same(facts):
		return out, other
	case !shown.MayEnd:
		return out, SessionKept{ByHand: shown.Who == SessionByHand}
	case query && shown.State != SessionRuns:
		return out, NothingRuns{}
	}
	sent, err := signal(ctx, id)
	if err != nil {
		return out, mapCatalogError(err)
	}
	if !sent {
		return out, other
	}
	out.Stopped = s.stopped(ctx, id, query)
	return out, nil
}

// stopped waits until the connection is gone, or runs another query or none. PostgreSQL
// only says that it sent the signal. A query looks for it now and then, and one that
// writes a lot to a slow disk can take a while.
func (s *Service) stopped(ctx context.Context, id SessionID, query bool) bool {
	for deadline := time.Now().Add(endWait); ; {
		facts, err := s.catalog.SessionNow(ctx, id)
		if errors.Is(err, ErrNotFound) || err == nil && query && (facts.state() != SessionRuns || !id.sameQuery(facts)) {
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
