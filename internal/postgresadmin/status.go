package postgresadmin

import (
	"context"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// ServerStatus is what PostgreSQL says about itself.
type ServerStatus struct {
	Version       string `json:"version"`
	UptimeSeconds int64  `json:"uptime_seconds"`
	// Connections counts every session that takes one of MaxConnections, the ones
	// of this console and of the postgres user too.
	Connections    int `json:"connections"`
	MaxConnections int `json:"max_connections"`
	// Kept is how many of them websites never get: the ones for postgres and the console.
	Kept      int     `json:"-"`
	LatencyMS float64 `json:"latency_ms"`
	// CacheHitPercent is missing on a server that has not read anything yet.
	CacheHitPercent *float64 `json:"cache_hit_percent,omitempty"`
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

const serverStatusSQL = `
SELECT
	pg_catalog.current_setting('server_version'),
	EXTRACT(EPOCH FROM pg_catalog.clock_timestamp() - pg_catalog.pg_postmaster_start_time())::bigint,
	(
		SELECT count(*)::int
		FROM pg_catalog.pg_stat_activity
		WHERE ` + clientSessionSQL + `
	),
	pg_catalog.current_setting('max_connections')::int,
	pg_catalog.current_setting('superuser_reserved_connections')::int + pg_catalog.current_setting('reserved_connections')::int,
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
		return ServerStatus{}, unavailable(err)
	}
	defer conn.Release()
	start := time.Now()
	if err := conn.Ping(ctx); err != nil {
		return ServerStatus{}, unavailable(err)
	}
	status := ServerStatus{LatencyMS: milliseconds(time.Since(start))}
	var version string
	if err := conn.QueryRow(ctx, serverStatusSQL).Scan(
		&version, &status.UptimeSeconds, &status.Connections, &status.MaxConnections, &status.Kept, &status.CacheHitPercent,
	); err != nil {
		return ServerStatus{}, ErrUnavailable
	}
	maxConnectionsSeen.Store(int64(status.MaxConnections))
	// "18.7 (Ubuntu 18.7-1.pgdg24.04+5)"
	status.Version, _, _ = strings.Cut(version, " ")
	return status, nil
}

// Status says nothing about the size of the databases: to add up their files can
// take longer than a question about the state may. List does that.
func (s *Service) Status(ctx context.Context) (ServerStatus, error) {
	if s == nil || s.catalog == nil {
		return ServerStatus{}, ErrNotConfigured
	}
	status, err := s.catalog.ServerStatus(ctx)
	if err != nil {
		return ServerStatus{}, mapCatalogError(err)
	}
	return status, nil
}

const (
	poolerListsSQL  = "SHOW LISTS"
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
		return PoolerStatus{}, unavailable(err)
	}
	defer conn.Release()
	start := time.Now()
	version, err := poolerRows(ctx, conn, pooledShowVersionSQL)
	if err != nil {
		return PoolerStatus{}, unavailable(err)
	}
	latency := milliseconds(time.Since(start))
	settings, err := poolerRows(ctx, conn, poolerConfigSQL)
	if err != nil {
		return PoolerStatus{}, unavailable(err)
	}
	pools, err := poolerRows(ctx, conn, poolerPoolsSQL)
	if err != nil {
		return PoolerStatus{}, unavailable(err)
	}
	stats, err := poolerRows(ctx, conn, poolerStatsSQL)
	if err != nil {
		return PoolerStatus{}, unavailable(err)
	}
	status, err := readPoolerStatus(version, settings, pools, stats)
	if err != nil {
		return PoolerStatus{}, unavailable(err)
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

type poolerQuerier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// poolerRoom counts as PgBouncer does before it lets a client in: every client is one,
// those of the console too. Without the numbers it stays with the answer that there was.
func poolerRoom(lists, settings []map[string]string) error {
	used, counted := poolerNumber(lists, "list", "used_clients", "items")
	most, limited := poolerNumber(settings, "key", "max_client_conn", "value")
	if counted && limited && used >= most {
		return Unavailable{Reason: ReasonTooManyConnections, Message: poolerFullMessage, Limit: most}
	}
	return nil
}

func poolerNumber(rows []map[string]string, column, name, value string) (int, bool) {
	for _, row := range rows {
		if row[column] == name {
			number, err := strconv.Atoi(row[value])
			return number, err == nil
		}
	}
	return 0, false
}

// poolerRows reads an answer of the console by the names of its columns, because
// every version of PgBouncer adds some. The simple protocol sends all as text.
func poolerRows(ctx context.Context, console poolerQuerier, sql string) ([]map[string]string, error) {
	rows, err := console.Query(ctx, sql)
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
				return PoolerStatus{}, unavailable(err)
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
			return 0, unavailable(err)
		}
		sum += value
	}
	return sum, nil
}

func milliseconds(d time.Duration) float64 {
	return float64(d.Microseconds()) / 1000
}
