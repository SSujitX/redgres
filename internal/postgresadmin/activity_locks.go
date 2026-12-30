package postgresadmin

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// PostgreSQL has room for a fixed number of locks, for all databases together, and no
// limit for one role (ADR-033, addition of 2026-12-30). When one website has taken all of
// it, nobody can sign in any more, and whoever is signed in gets an error from every
// question that needs a lock. That is each one that reads the list of the databases or of
// the roles, and so also the view pg_stat_activity.
//
// The page Activity and the look of the alerts have to work just then. So the statements
// on their one connection ask only functions, which need no lock, and the names come from
// the last time that PostgreSQL gave them. PostgreSQL also has to know each statement
// before: to read and to plan one it looks at its own catalog, and that takes locks.
// LockUse, which the alerts ask every minute, sees to both.

// crowdedPercent is from where the page Activity shows the connections that hold many
// locks. Many is more than lockShareSQL.
const crowdedPercent = 50

// LockUse is how much of the room for locks is taken, and who holds the most.
type LockUse struct {
	Percent        int
	Database, User string
}

// lockShareSQL is how many locks PostgreSQL makes room for with each connection. While all
// of them keep to it, there is room. So somebody with more is there when it is full.
const lockShareSQL = `pg_catalog.current_setting('max_locks_per_transaction')::pg_catalog.int8`

// lockRoomSQL is how many locks fit, as PostgreSQL counts them when it starts. Before
// PostgreSQL 19 it can take some more out of a reserve that others use too.
const lockRoomSQL = `(` + lockShareSQL + ` * (
		pg_catalog.current_setting('max_connections')::pg_catalog.int8
		+ COALESCE(pg_catalog.current_setting('autovacuum_worker_slots', true), pg_catalog.current_setting('autovacuum_max_workers'))::pg_catalog.int8
		+ pg_catalog.current_setting('max_worker_processes')::pg_catalog.int8
		+ pg_catalog.current_setting('max_wal_senders')::pg_catalog.int8
		+ pg_catalog.current_setting('max_prepared_transactions')::pg_catalog.int8
		+ 2))`

// heldLocksSQL is each lock that takes room, once for each connection that holds it or
// waits for it. A lock with fastpath has its room in the connection itself. The one that
// this statement has for itself comes along, so that there is always a row, and
// PostgreSQL has gone through all of this before there is no room.
const heldLocksSQL = `
	SELECT DISTINCT
		pid,
		pg_catalog.hash_record_extended(ROW(locktype, database, relation, page, tuple, virtualxid, transactionid, classid, objid, objsubid), 0) AS lock
	FROM pg_catalog.pg_lock_status()
	WHERE (NOT fastpath OR pid = pg_catalog.pg_backend_pid())`

// activityServerSQL is what the page and the alerts ask first. There is room for twice as
// many holders as for locks. Many connections that use the same table with thousands of
// partitions fill that first. Who holds the most can also be a transaction that was
// prepared and never finished. It has no connection, and so no database and no role here.
const activityServerSQL = `
WITH held AS MATERIALIZED (` + heldLocksSQL + `
), holders AS (
	SELECT pid, pg_catalog.count(*) AS locks FROM held GROUP BY pid
)
SELECT
	pg_catalog.clock_timestamp(),
	pg_catalog.pg_has_role('pg_read_all_stats', 'USAGE'),
	pg_catalog.current_setting('max_connections')::pg_catalog.int4,
	pg_catalog.current_setting('superuser_reserved_connections')::pg_catalog.int4
		+ pg_catalog.current_setting('reserved_connections')::pg_catalog.int4,
	(SELECT GREATEST(pg_catalog.count(DISTINCT lock), (pg_catalog.count(*) + 1) / 2) FROM held),
	` + lockRoomSQL + `,
	COALESCE(most.datid, 0::pg_catalog.oid),
	COALESCE(most.usesysid, 0::pg_catalog.oid),
	pg_catalog.pg_backend_pid(),
	(SELECT (EXTRACT(EPOCH FROM backend_start) * 1000000)::pg_catalog.int8 FROM pg_catalog.pg_stat_get_activity(pg_catalog.pg_backend_pid()))
FROM (SELECT) one
LEFT JOIN LATERAL (
	SELECT s.datid, s.usesysid
	FROM holders h
	LEFT JOIN pg_catalog.pg_stat_get_activity(NULL) s ON s.pid = h.pid
	GROUP BY s.datid, s.usesysid
	ORDER BY pg_catalog.sum(h.locks) DESC, s.datid, s.usesysid
	LIMIT 1
) most ON true
`

// ownLocksSQL is how many locks the connection s holds, or 0 when that is not much.
const ownLocksSQL = `(
		SELECT CASE WHEN pg_catalog.count(*) > ` + lockShareSQL + ` THEN pg_catalog.count(*) ELSE 0 END
		FROM (` + heldLocksSQL + ` AND pid = s.pid) own
	)`

// lockCount is how much of the room is taken, whose sessions hold the most, and which
// session asked.
type lockCount struct {
	taken, room    int64
	database, role uint32
	asker          SessionID
}

func (l lockCount) percent() int {
	if l.room <= 0 {
		return 0
	}
	return int(min(100, l.taken*100/l.room))
}

// crowded says that the page names the connections that hold many locks.
func (l lockCount) crowded() bool { return l.percent() >= crowdedPercent }

// noRoomForLocks is where PostgreSQL finds that all of it is taken. The same code stands
// for a server without memory.
func noRoomForLocks(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "53200" && pgErr.Routine == "LockAcquireExtended"
}

// names are the databases and the roles, by the number that a session has of them.
type names struct {
	bases map[uint32]baseName
	roles map[uint32]roleName
}

type baseName struct{ name, owner string }

// unnamed stands for a database or a role that was made after the last look at the names.
const unnamed = "?"

type roleName struct {
	name                  string
	superuser, replicates bool
}

// lastNames are the ones that PostgreSQL gave last.
type lastNames struct {
	mu    sync.Mutex
	names names
}

// pg_get_userbyid and pg_has_role ask the memory of the connection. After this PostgreSQL
// has every role in it, and can tell without a lock whose session it is asked to end.
const namesSQL = `
SELECT true, oid, datname::pg_catalog.text, pg_catalog.pg_get_userbyid(datdba)::pg_catalog.text, false, false, false
FROM pg_catalog.pg_database
UNION ALL
SELECT false, oid, pg_catalog.pg_get_userbyid(oid)::pg_catalog.text, '', rolsuper, rolreplication, pg_catalog.pg_has_role(oid, 'USAGE')
FROM pg_catalog.pg_roles
`

func readNames(ctx context.Context, conn *pgxpool.Conn) (names, error) {
	out := names{bases: map[uint32]baseName{}, roles: map[uint32]roleName{}}
	rows, err := conn.Query(ctx, namesSQL)
	if err != nil {
		return out, err
	}
	var isBase, superuser, replicates, member bool
	var id uint32
	var name, owner string
	_, err = pgx.ForEachRow(rows, []any{&isBase, &id, &name, &owner, &superuser, &replicates, &member}, func() error {
		if isBase {
			out.bases[id] = baseName{name, owner}
		} else {
			out.roles[id] = roleName{name, superuser, replicates}
		}
		return nil
	})
	return out, err
}

// namesNow asks for the names each time. Without room for its locks it takes the last ones.
func (c PoolCatalog) namesNow(ctx context.Context, conn *pgxpool.Conn) (names, error) {
	found, err := readNames(ctx, conn)
	if c.last == nil {
		return found, err
	}
	c.last.mu.Lock()
	defer c.last.mu.Unlock()
	if noRoomForLocks(err) && c.last.names.roles != nil {
		return c.last.names, nil
	}
	if err == nil {
		c.last.names = found
	}
	return found, err
}

// learnNames is for a database that was just made. Its website can fill the room for locks
// before the next look, and then PostgreSQL does not say any more whose connections these are.
func (c PoolCatalog) learnNames(ctx context.Context) {
	_ = c.watched(ctx, func(ctx context.Context, conn *pgxpool.Conn) error {
		_, err := c.namesNow(ctx, conn)
		return err
	})
}

// ordinary are the roles that are neither a superuser nor for copies of the server.
func (n names) ordinary() []uint32 {
	out := make([]uint32, 0, len(n.roles))
	for id, one := range n.roles {
		if !one.superuser && !one.replicates {
			out = append(out, id)
		}
	}
	return out
}

// complete puts the names to the numbers. What has no name yet is not one of a project.
func (n names) complete(facts *SessionFacts, database, role uint32) {
	base, baseKnown := n.bases[database]
	one, roleKnown := n.roles[role]
	facts.Database, facts.User, facts.Superuser, facts.Replicates = base.name, one.name, one.superuser, one.replicates
	if role == 0 {
		return
	}
	if !baseKnown && database != 0 {
		facts.Database, facts.Backend = unnamed, ""
	}
	if !roleKnown {
		facts.User, facts.Backend = unnamed, ""
	}
}

// LockUse also lets PostgreSQL go once through what the page Activity asks, about the
// session that asks, so that it knows those statements when it has no room for locks.
func (c PoolCatalog) LockUse(ctx context.Context) (LockUse, error) {
	var out LockUse
	var now lockCount
	var known names
	err := c.watched(ctx, func(ctx context.Context, conn *pgxpool.Conn) error {
		var err error
		if known, err = c.namesNow(ctx, conn); err != nil {
			return mapActivityError(err)
		}
		if _, now, err = askServer(ctx, conn); err != nil {
			return mapActivityError(err)
		}
		out = LockUse{Percent: now.percent(), Database: known.bases[now.database].name, User: known.roles[now.role].name}
		return nil
	})
	if err != nil {
		return LockUse{}, err
	}
	// No query and no transaction began at this time, so nothing gets a signal.
	const never = 1
	self, roles := now.asker, slices.Collect(maps.Keys(known.roles))
	var page, buttons pgx.Batch
	page.Queue(activityConnectionsSQL)
	page.Queue(activitySessionsSQL, QuerySlow.Seconds(), TransactionForgotten.Seconds(), 1, now.crowded())
	buttons.Queue(sessionNowSQL, self.PID, self.BackendStart)
	buttons.Queue(cancelQuerySQL, self.PID, self.BackendStart, roles, never)
	buttons.Queue(endSessionSQL, self.PID, self.BackendStart, roles, never, never)
	for _, ready := range []*pgx.Batch{&page, &buttons} {
		// What was counted is true also when this fails, for example because it is too late.
		_ = c.watched(ctx, func(ctx context.Context, conn *pgxpool.Conn) error { return conn.SendBatch(ctx, ready).Close() })
	}
	return out, nil
}

// LockUse is how much of the room for locks is taken, for the alerts.
func (s *Service) LockUse(ctx context.Context) (LockUse, error) {
	if s == nil || s.catalog == nil {
		return LockUse{}, ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, activityWait)
	defer cancel()
	use, err := s.catalog.LockUse(ctx)
	if errors.As(err, new(NoRoomForLocks)) {
		return LockUse{Percent: 100}, nil // it says so itself, and cannot say who
	}
	if err != nil {
		return LockUse{}, mapCatalogError(err)
	}
	use.Database, use.User = readable(use.Database), readable(use.User)
	return use, nil
}
