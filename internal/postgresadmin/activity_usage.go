package postgresadmin

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Which queries took the most time, and which tables take the most room (ADR-035).

const (
	// slowQueries is how many queries the page shows. More are read, because some of
	// them belong to nobody's project.
	slowQueries     = 20
	slowQueriesRead = 200

	// largestTables is how many tables the page shows, over all databases.
	largestTables = 20
	// tableDatabases is how many databases one look measures, tablesWait how long the
	// whole look may take, and tablesDatabaseWait one database.
	tableDatabases     = 100
	tablesWait         = 12 * time.Second
	tablesDatabaseWait = 3 * time.Second
)

// Whether PostgreSQL counts how long its queries take.
const (
	CountersOn = "on"
	// CountersOff: PostgreSQL has not loaded pg_stat_statements.
	CountersOff = "off"
	// CountersHidden: it counts, and the console has no way to read it yet.
	CountersHidden = "hidden"
)

// SlowQueries are the queries of the projects that took the most time together.
type SlowQueries struct {
	State string `json:"state"`
	// Since is when the counters began. It is null when nobody counts.
	Since *time.Time `json:"since"`
	// SeesAll is false when PostgreSQL hides the text of them.
	SeesAll bool        `json:"sees_all"`
	Queries []SlowQuery `json:"queries"`
}

// SlowQuery is one kind of query: the same text with other values counts as one.
type SlowQuery struct {
	Database string `json:"database"`
	User     string `json:"user"`
	Calls    int64  `json:"calls"`
	// MeanMS is how long one took on average, TotalMS all of them together, and
	// SharePercent how much of the time of all queries of the projects that is.
	MeanMS       float64 `json:"mean_ms"`
	TotalMS      float64 `json:"total_ms"`
	SharePercent float64 `json:"share_percent"`
	Rows         int64   `json:"rows"`
	Query        string  `json:"query"`
	Cut          bool    `json:"cut"`
}

// StatementTimes is what pg_stat_statements says.
type StatementTimes struct {
	State   string
	Since   *time.Time
	SeesAll bool
	Rows    []StatementTime
}

type StatementTime struct {
	Database       CatalogRow
	User           string
	Calls, Rows    int64
	TotalMS, AllMS float64
	Query          []byte // nil when it is hidden or cannot be read
}

// LargestTables are the largest tables of all project databases together.
type LargestTables struct {
	At     time.Time  `json:"at"`
	Tables []LargeOne `json:"tables"`
	// Unknown are the databases that could not be measured, so that a table of them may be
	// missing: no answer in time, as many connections as somebody allowed them, or closed
	// to the console.
	Unknown []string `json:"unknown"`
	// More says that there are more databases than one look measures.
	More bool `json:"more"`
}

type LargeOne struct {
	Database string `json:"database"`
	Schema   string `json:"schema"`
	Name     string `json:"name"`
	// SizeBytes includes IndexBytes and what PostgreSQL keeps of long values.
	SizeBytes  int64 `json:"size_bytes"`
	IndexBytes int64 `json:"index_bytes"`
	// EstimatedRows is null when PostgreSQL has neither an estimate nor a count.
	EstimatedRows *int64 `json:"estimated_rows"`
	// DeadRows were deleted or replaced, and still take room. VacuumLate says that there
	// are far more of them than PostgreSQL normally leaves.
	DeadRows   int64 `json:"dead_rows"`
	VacuumLate bool  `json:"vacuum_late"`
}

// TableUse is one table of one database.
type TableUse struct {
	Schema, Name          string
	SizeBytes, IndexBytes int64
	EstimatedRows         *int64
	DeadRows              int64
	VacuumLate            bool
}

// DatabaseSize is a database and its size. SizeBytes is null when the administrator may
// not know it.
type DatabaseSize struct {
	CatalogRow
	Bytes *int64
}

// The counters are of the whole server, and any database can show them that has the
// extension. The console reads them only in its own, the database postgres, where the
// root job or the installer makes the extension. In the database of a project, its owner
// could put a function of his own in the place of this one, and it would run with the
// rights of the administrator (ADR-015, point 9). So it also has to be made by a
// superuser, in a schema and a database that belong to one.
//
// Settings of a library are only there when PostgreSQL loaded it.
const countersSQL = `
SELECT
	EXISTS (SELECT FROM pg_catalog.pg_settings WHERE name = 'pg_stat_statements.max'),
	pg_catalog.pg_has_role('pg_read_all_stats', 'USAGE'),
	COALESCE((
		SELECT n.nspname::pg_catalog.text
		FROM pg_catalog.pg_extension e
		JOIN pg_catalog.pg_roles eo ON eo.oid = e.extowner AND eo.rolsuper
		JOIN pg_catalog.pg_namespace n ON n.oid = e.extnamespace
		JOIN pg_catalog.pg_roles so ON so.oid = n.nspowner AND (so.rolsuper OR so.rolname = 'pg_database_owner')
		JOIN pg_catalog.pg_database d ON d.datname = pg_catalog.current_database()
		JOIN pg_catalog.pg_roles o ON o.oid = d.datdba AND o.rolsuper
		WHERE e.extname = 'pg_stat_statements'
		  AND pg_catalog.has_schema_privilege(n.oid, 'USAGE')
	), '')
`

// The queries of superusers and of the console itself are no website's. sum() counts
// before LIMIT does, so it is the time of all the others together.
const statementTimesSQL = `
SELECT
	d.datname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(d.datdba)::pg_catalog.text,
	d.datallowconn,
	d.datistemplate,
	o.rolsuper,
	r.rolname::pg_catalog.text,
	s.calls,
	s.rows,
	s.total_exec_time,
	pg_catalog.sum(s.total_exec_time) OVER (),
	pg_catalog.substring(pg_catalog.textsend(s.query), 1, 4096)
FROM %[1]s.pg_stat_statements($1::pg_catalog.bool) s
JOIN pg_catalog.pg_database d ON d.oid = s.dbid
JOIN pg_catalog.pg_roles o ON o.oid = d.datdba
JOIN pg_catalog.pg_roles r ON r.oid = s.userid
WHERE s.toplevel
  AND NOT r.rolsuper
  AND r.rolname <> SESSION_USER
  AND NOT o.rolsuper
ORDER BY s.total_exec_time DESC, s.queryid
LIMIT $2
`

const countersSinceSQL = `SELECT stats_reset FROM %[1]s.pg_stat_statements_info()`

func (c PoolCatalog) StatementTimes(ctx context.Context) (StatementTimes, error) {
	out := StatementTimes{State: CountersOff}
	err := c.watched(ctx, func(ctx context.Context, conn *pgxpool.Conn) error {
		var loaded bool
		var schema string
		if err := conn.QueryRow(ctx, countersSQL).Scan(&loaded, &out.SeesAll, &schema); err != nil {
			return mapActivityError(err)
		}
		if !loaded {
			return nil
		}
		if out.State = CountersHidden; schema == "" {
			return nil
		}
		place := pgx.Identifier{schema}.Sanitize()
		if err := conn.QueryRow(ctx, fmt.Sprintf(countersSinceSQL, place)).Scan(&out.Since); err != nil {
			return mapActivityError(err)
		}
		read := func(texts bool) error {
			rows, err := conn.Query(ctx, fmt.Sprintf(statementTimesSQL, place), texts, slowQueriesRead)
			if err != nil {
				return err
			}
			out.Rows, err = pgx.CollectRows(rows, func(row pgx.CollectableRow) (StatementTime, error) {
				var one StatementTime
				err := row.Scan(&one.Database.Name, &one.Database.Owner, &one.Database.AllowConn, &one.Database.IsTemplate, &one.Database.OwnerIsSuperuser,
					&one.User, &one.Calls, &one.Rows, &one.TotalMS, &one.AllMS, &one.Query)
				return one, err
			})
			return err
		}
		err := read(true)
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22021" {
			// One query of a database without an encoding is no text for this one, and
			// PostgreSQL then gives none of them. The numbers count more than the texts.
			err = read(false)
		}
		if err != nil {
			return mapActivityError(err)
		}
		out.State = CountersOn
		return nil
	})
	if err != nil {
		return StatementTimes{}, err
	}
	return out, nil
}

// SlowQueries are the queries of project databases that took the most time since the
// counters began.
func (s *Service) SlowQueries(ctx context.Context) (SlowQueries, error) {
	if s == nil || s.catalog == nil {
		return SlowQueries{}, ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, activityWait)
	defer cancel()
	times, err := s.catalog.StatementTimes(ctx)
	if err != nil {
		return SlowQueries{}, mapCatalogError(err)
	}
	out := SlowQueries{State: times.State, SeesAll: times.SeesAll, Queries: []SlowQuery{}}
	if times.Since != nil {
		since := times.Since.UTC()
		out.Since = &since
	}
	for _, one := range times.Rows {
		if len(out.Queries) == slowQueries {
			break
		}
		if !s.policy.Manageable(one.Database) || s.policy.OwnerDenied(one.User) || one.Calls < 1 {
			continue
		}
		query := SlowQuery{Database: readable(one.Database.Name), User: readable(one.User), Calls: one.Calls, TotalMS: one.TotalMS, Rows: one.Rows}
		query.MeanMS = one.TotalMS / float64(one.Calls)
		if one.AllMS > 0 {
			query.SharePercent = 100 * one.TotalMS / one.AllMS
		}
		if string(one.Query) != "<insufficient privilege>" {
			query.Query, query.Cut = startOfQuery(one.Query)
		}
		out.Queries = append(out.Queries, query)
	}
	return out, nil
}

// PostgreSQL refuses the whole statement when it asks for the size of one database that
// the administrator may not know.
const databaseSizesSQL = `
SELECT
	d.datname::pg_catalog.text,
	pg_catalog.pg_get_userbyid(d.datdba)::pg_catalog.text,
	d.datallowconn,
	d.datistemplate,
	r.rolsuper,
	CASE WHEN pg_catalog.has_database_privilege(d.oid, 'CONNECT') OR pg_catalog.pg_has_role('pg_read_all_stats', 'USAGE')
		THEN pg_catalog.pg_database_size(d.oid) END
FROM pg_catalog.pg_database d
JOIN pg_catalog.pg_roles r ON r.oid = d.datdba
WHERE d.datallowconn AND NOT r.rolsuper
`

func (c PoolCatalog) DatabaseSizes(ctx context.Context) ([]DatabaseSize, error) {
	if c.pool == nil {
		return nil, ErrUnavailable
	}
	conn, err := c.pool.Acquire(ctx)
	if err != nil {
		return nil, mapActivityError(err)
	}
	defer conn.Release()
	rows, err := conn.Query(ctx, databaseSizesSQL)
	if err != nil {
		return nil, mapActivityError(err)
	}
	out, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (DatabaseSize, error) {
		var one DatabaseSize
		err := row.Scan(&one.Name, &one.Owner, &one.AllowConn, &one.IsTemplate, &one.OwnerIsSuperuser, &one.Bytes)
		return one, err
	})
	if err != nil {
		return nil, mapActivityError(err)
	}
	return out, nil
}

// PostgreSQL measures a table with a lock on it that waits for a migration, and then the
// page would wait with it, just when somebody looks for what is in the way. So such a
// table counts with the pages that PostgreSQL noted at the last VACUUM.
//
// Partitions are added up under the table they belong to. PostgreSQL clears a table by
// itself when more than autovacuum_vacuum_threshold rows and a part of the others are
// dead; twice as many, and at least 10,000, are late.
const largestTablesSQL = `
WITH locked AS MATERIALIZED (
	SELECT DISTINCT l.relation
	FROM pg_catalog.pg_locks l
	JOIN pg_catalog.pg_database d ON d.oid = l.database
	WHERE l.locktype = 'relation' AND l.mode = 'AccessExclusiveLock' AND d.datname = pg_catalog.current_database()
), one AS MATERIALIZED (
	SELECT
		c.oid,
		COALESCE(pg_catalog.pg_partition_root(c.oid)::pg_catalog.oid, c.oid) AS root,
		c.relkind,
		c.relpages,
		c.reltuples,
		c.reltoastrelid,
		EXISTS (
			SELECT FROM locked
			WHERE locked.relation IN (c.oid, c.reltoastrelid)
			   OR locked.relation IN (SELECT i.indexrelid FROM pg_catalog.pg_index i WHERE i.indrelid IN (c.oid, c.reltoastrelid))
		) AS locked
	FROM pg_catalog.pg_class c
	JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
	WHERE c.relkind IN ('r', 'm')
	  AND c.relpersistence <> 't'
	  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
	ORDER BY c.relpages DESC, c.oid DESC
	LIMIT 5000
), measured AS (
	SELECT
		one.root,
		CASE WHEN one.locked THEN (one.relpages + noted.toast + noted.indexes) * noted.page
			ELSE pg_catalog.pg_total_relation_size(one.oid) END AS bytes,
		CASE WHEN one.locked THEN noted.indexes * noted.page
			ELSE pg_catalog.pg_indexes_size(one.oid) END AS index_bytes,
		CASE
			WHEN one.reltuples >= 0 AND one.reltuples < 'Infinity' THEN one.reltuples::pg_catalog.float8
			WHEN one.relkind <> 'r' THEN NULL
			ELSE NULLIF(pg_catalog.pg_stat_get_live_tuples(one.oid), 0)
		END AS rows,
		COALESCE(pg_catalog.pg_stat_get_dead_tuples(one.oid), 0) AS dead
	FROM one
	CROSS JOIN LATERAL (
		SELECT
			pg_catalog.current_setting('block_size')::pg_catalog.int8 AS page,
			COALESCE((SELECT t.relpages FROM pg_catalog.pg_class t WHERE t.oid = one.reltoastrelid), 0)::pg_catalog.int8 AS toast,
			COALESCE((SELECT pg_catalog.sum(x.relpages) FROM pg_catalog.pg_index i JOIN pg_catalog.pg_class x ON x.oid = i.indexrelid
				WHERE i.indrelid = one.oid), 0)::pg_catalog.int8 AS indexes
	) noted
)
SELECT
	n.nspname::pg_catalog.text,
	c.relname::pg_catalog.text,
	COALESCE(pg_catalog.sum(m.bytes), 0)::pg_catalog.int8,
	COALESCE(pg_catalog.sum(m.index_bytes), 0)::pg_catalog.int8,
	CASE WHEN pg_catalog.bool_and(m.rows IS NOT NULL) THEN LEAST(pg_catalog.sum(m.rows), 9007199254740991)::pg_catalog.int8 END,
	pg_catalog.sum(m.dead)::pg_catalog.int8,
	pg_catalog.bool_or(m.dead >= 10000 AND m.dead > 2 * (
		pg_catalog.current_setting('autovacuum_vacuum_threshold')::pg_catalog.float8
		+ pg_catalog.current_setting('autovacuum_vacuum_scale_factor')::pg_catalog.float8 * COALESCE(m.rows, 0)))
FROM measured m
JOIN pg_catalog.pg_class c ON c.oid = m.root
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
GROUP BY c.oid, n.nspname, c.relname
ORDER BY 3 DESC, 1, 2
LIMIT $1
`

func (c PoolCatalog) LargestTables(ctx context.Context, database string, most int) ([]TableUse, error) {
	if c.pool == nil {
		return nil, ErrUnavailable
	}
	target := c.administratorConfig(database)
	target.RuntimeParams["lock_timeout"] = "500"
	target.RuntimeParams["statement_timeout"] = "2500"
	conn, err := pgx.ConnectConfig(ctx, target)
	if err != nil {
		return nil, mapActivityError(err)
	}
	defer closeConn(conn)
	rows, err := conn.Query(ctx, largestTablesSQL, most)
	if err != nil {
		return nil, ErrUnavailable
	}
	out, err := pgx.CollectRows(rows, pgx.RowToStructByPos[TableUse])
	if err != nil {
		return nil, ErrUnavailable
	}
	return out, nil
}

// LargestTables looks through the project databases, the largest first, and stops where
// a whole database is smaller than the last table of the list. Each needs a connection
// of its own, so they are asked one after the other.
func (s *Service) LargestTables(ctx context.Context) (LargestTables, error) {
	if s == nil || s.catalog == nil {
		return LargestTables{}, ErrNotConfigured
	}
	ctx, cancel := context.WithTimeout(ctx, tablesWait)
	defer cancel()
	first, done := context.WithTimeout(ctx, activityWait)
	sizes, err := s.catalog.DatabaseSizes(first)
	done()
	if err != nil {
		return LargestTables{}, measureError(err)
	}
	out := LargestTables{At: time.Now().UTC(), Tables: []LargeOne{}, Unknown: []string{}}
	sizes = slices.DeleteFunc(sizes, func(one DatabaseSize) bool { return !s.policy.Manageable(one.CatalogRow) })
	slices.SortFunc(sizes, func(a, b DatabaseSize) int {
		return cmp.Or(cmp.Compare(sizeOrMost(b), sizeOrMost(a)), cmp.Compare(a.Name, b.Name))
	})
	if len(sizes) > tableDatabases {
		sizes, out.More = sizes[:tableDatabases], true
	}
	for _, one := range sizes {
		if len(out.Tables) == largestTables && sizeOrMost(one) <= out.Tables[largestTables-1].SizeBytes {
			out.More = false // no database that is left can hold a larger table
			break
		}
		tables, err := []TableUse(nil), ctx.Err()
		if err == nil {
			look, done := context.WithTimeout(ctx, tablesDatabaseWait)
			tables, err = s.catalog.LargestTables(look, one.Name, largestTables)
			done()
		}
		if full := (NoConnectionLeft{}); errors.As(err, &full) && len(out.Tables) == 0 {
			return LargestTables{}, measureError(err)
		}
		if err != nil {
			out.Unknown = append(out.Unknown, one.Name)
			continue
		}
		for _, table := range tables {
			out.Tables = append(out.Tables, LargeOne{
				Database: one.Name, Schema: table.Schema, Name: table.Name,
				SizeBytes: table.SizeBytes, IndexBytes: table.IndexBytes,
				EstimatedRows: table.EstimatedRows, DeadRows: table.DeadRows, VacuumLate: table.VacuumLate,
			})
		}
		slices.SortStableFunc(out.Tables, func(a, b LargeOne) int { return cmp.Compare(b.SizeBytes, a.SizeBytes) })
		out.Tables = out.Tables[:min(len(out.Tables), largestTables)]
	}
	slices.Sort(out.Unknown)
	return out, nil
}

func measureError(err error) error {
	if full := (NoConnectionLeft{}); errors.As(err, &full) && full.Message == noConnectionsMessage {
		return NoConnectionLeft{Message: noRoomToMeasureMessage}
	}
	return mapCatalogError(err)
}

// sizeOrMost puts a database whose size nobody may know in front: it could hold
// anything.
func sizeOrMost(one DatabaseSize) int64 {
	if one.Bytes == nil {
		return 1<<63 - 1
	}
	return *one.Bytes
}
