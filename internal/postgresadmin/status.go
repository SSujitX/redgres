package postgresadmin

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// ServerStatus is what PostgreSQL says about itself.
type ServerStatus struct {
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	// Connections counts every session that takes one of MaxConnections, the ones
	// of this console and of the postgres user too.
	Connections    int     `json:"connections"`
	MaxConnections int     `json:"max_connections"`
	LatencyMS      float64 `json:"latency_ms"`
	// CacheHitPercent is missing on a server that has not read anything yet.
	CacheHitPercent *float64 `json:"cache_hit_percent,omitempty"`
	// Databases and SizeBytes are of the project databases, the same as in their
	// list. Both are missing when PostgreSQL could not add up the files in time.
	Databases *int   `json:"databases,omitempty"`
	SizeBytes *int64 `json:"size_bytes,omitempty"`
}

// PoolerStatus is what PgBouncer says about itself. Its own console, where the
// answers come from, is not counted.
type PoolerStatus struct {
	Version string `json:"version"`
	// PoolMode is session, transaction or statement.
	PoolMode          string  `json:"pool_mode"`
	Clients           int     `json:"clients"`
	MaxClients        int     `json:"max_clients"`
	ServerConnections int     `json:"server_connections"`
	WaitingClients    int     `json:"waiting_clients"`
	QueriesPerSecond  int64   `json:"queries_per_second"`
	LatencyMS         float64 `json:"latency_ms"`
}

// The administrator is no superuser, so PostgreSQL hides from it what kind of
// process a session of postgres is. It still shows the user, and only sessions of
// a client have one next to a database.
const serverStatusSQL = `
SELECT
	pg_catalog.current_setting('server_version'),
	EXTRACT(EPOCH FROM pg_catalog.clock_timestamp() - pg_catalog.pg_postmaster_start_time())::bigint,
	(
		SELECT count(*)::int
		FROM pg_catalog.pg_stat_activity
		WHERE datid IS NOT NULL
		  AND usesysid IS NOT NULL
		  AND (backend_type IS NULL OR backend_type = 'client backend')
	),
	pg_catalog.current_setting('max_connections')::int,
	(
		SELECT (100.0 * sum(blks_hit) / NULLIF(sum(blks_hit) + sum(blks_read), 0))::float8
		FROM pg_catalog.pg_stat_database
	)
`

func (c PoolCatalog) ServerStatus(ctx context.Context) (ServerStatus, error) {
	if c.pool == nil {
		return ServerStatus{}, ErrUnavailable
	}
	conn, err := c.pool.Acquire(ctx)
	if err != nil {
		return ServerStatus{}, ErrUnavailable
	}
	defer conn.Release()
	start := time.Now()
	if err := conn.Ping(ctx); err != nil {
		return ServerStatus{}, ErrUnavailable
	}
	status := ServerStatus{LatencyMS: milliseconds(time.Since(start))}
	var version string
	if err := conn.QueryRow(ctx, serverStatusSQL).Scan(
		&version, &status.UptimeSeconds, &status.Connections, &status.MaxConnections, &status.CacheHitPercent,
	); err != nil {
		return ServerStatus{}, ErrUnavailable
	}
	// "18.7 (Ubuntu 18.7-1.pgdg24.04+5)"
	status.Version, _, _ = strings.Cut(version, " ")
	return status, nil
}

// Status returns the state of PostgreSQL. The databases are left out when only
// they could not be read.
func (s *Service) Status(ctx context.Context) (ServerStatus, error) {
	if s == nil || s.catalog == nil {
		return ServerStatus{}, ErrNotConfigured
	}
	status, err := s.catalog.ServerStatus(ctx)
	if err != nil {
		return ServerStatus{}, mapCatalogError(err)
	}
	rows, err := s.catalog.List(ctx)
	if err != nil {
		return status, nil
	}
	databases, size := 0, int64(0)
	for _, row := range rows {
		if s.policy.Manageable(row) {
			databases++
			size += row.SizeBytes
		}
	}
	status.Databases, status.SizeBytes = &databases, &size
	return status, nil
}

const (
	poolerConfigSQL = "SHOW CONFIG"
	poolerPoolsSQL  = "SHOW POOLS"
	poolerStatsSQL  = "SHOW STATS"
	poolerConsole   = "pgbouncer"
)

func (c PoolCatalog) PoolerStatus(ctx context.Context) (PoolerStatus, error) {
	// It also throws away the connections that a restart of PgBouncer has left dead.
	if err := c.PingPooled(ctx); err != nil {
		return PoolerStatus{}, err
	}
	conn, err := c.pooled.Acquire(ctx)
	if err != nil {
		return PoolerStatus{}, ErrUnavailable
	}
	defer conn.Release()
	start := time.Now()
	version, err := poolerRows(ctx, conn, pooledShowVersionSQL)
	if err != nil {
		return PoolerStatus{}, ErrUnavailable
	}
	latency := milliseconds(time.Since(start))
	settings, err := poolerRows(ctx, conn, poolerConfigSQL)
	if err != nil {
		return PoolerStatus{}, ErrUnavailable
	}
	pools, err := poolerRows(ctx, conn, poolerPoolsSQL)
	if err != nil {
		return PoolerStatus{}, ErrUnavailable
	}
	stats, err := poolerRows(ctx, conn, poolerStatsSQL)
	if err != nil {
		return PoolerStatus{}, ErrUnavailable
	}
	status, err := readPoolerStatus(version, settings, pools, stats)
	if err != nil {
		return PoolerStatus{}, ErrUnavailable
	}
	status.LatencyMS = latency
	return status, nil
}

func (s *Service) PoolerStatus(ctx context.Context) (PoolerStatus, error) {
	if s == nil || s.catalog == nil {
		return PoolerStatus{}, ErrNotConfigured
	}
	status, err := s.catalog.PoolerStatus(ctx)
	if err != nil {
		return PoolerStatus{}, mapCatalogError(err)
	}
	return status, nil
}

// poolerRows reads an answer of the console by the names of its columns, because
// every version of PgBouncer adds some. The simple protocol sends all as text.
func poolerRows(ctx context.Context, conn *pgxpool.Conn, sql string) ([]map[string]string, error) {
	rows, err := conn.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []map[string]string
	for rows.Next() {
		row := map[string]string{}
		for i, value := range rows.RawValues() {
			row[rows.FieldDescriptions()[i].Name] = string(value)
		}
		out = append(out, row)
	}
	return out, rows.Err()
}

var poolerVersion = regexp.MustCompile(`[0-9]+(?:\.[0-9]+)+`)

func readPoolerStatus(version, settings, pools, stats []map[string]string) (PoolerStatus, error) {
	var status PoolerStatus
	if len(version) > 0 {
		status.Version = poolerVersion.FindString(version[0]["version"])
	}
	if status.Version == "" {
		return PoolerStatus{}, ErrUnavailable
	}
	var err error
	for _, setting := range settings {
		switch setting["key"] {
		case "pool_mode":
			status.PoolMode = setting["value"]
		case "max_client_conn":
			if status.MaxClients, err = strconv.Atoi(setting["value"]); err != nil {
				return PoolerStatus{}, ErrUnavailable
			}
		}
	}
	if status.MaxClients == 0 || (status.PoolMode != "session" && status.PoolMode != "transaction" && status.PoolMode != "statement") {
		return PoolerStatus{}, ErrUnavailable
	}
	for _, pool := range pools {
		if pool["database"] == poolerConsole {
			continue
		}
		waiting, err := sumColumns(pool, "cl_waiting")
		if err != nil {
			return PoolerStatus{}, err
		}
		active, err := sumColumns(pool, "cl_active")
		if err != nil {
			return PoolerStatus{}, err
		}
		servers, err := sumColumns(pool, "sv_active", "sv_idle", "sv_used", "sv_tested", "sv_login")
		if err != nil {
			return PoolerStatus{}, err
		}
		status.WaitingClients += waiting
		status.Clients += active + waiting
		status.ServerConnections += servers
	}
	for _, database := range stats {
		if database["database"] == poolerConsole {
			continue
		}
		queries, err := sumColumns(database, "avg_query_count")
		if err != nil {
			return PoolerStatus{}, err
		}
		status.QueriesPerSecond += int64(queries)
	}
	return status, nil
}

func sumColumns(row map[string]string, names ...string) (int, error) {
	sum := 0
	for _, name := range names {
		value, err := strconv.Atoi(row[name])
		if err != nil {
			return 0, ErrUnavailable
		}
		sum += value
	}
	return sum, nil
}

func milliseconds(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}
