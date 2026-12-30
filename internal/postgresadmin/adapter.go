package postgresadmin

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/SSujitX/redgres/internal/securefile"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// catalogSQL asks nothing that PostgreSQL refuses to a role without rights on a
// database: one refusal would fail the whole list. That is why a session whose kind is
// hidden counts too. The sizes are a question of their own, see roomSQL.
//
// The console may act for an owner when it has the rights of that role, may become it
// and may change it. Create and a restore see to that. PostgreSQL goes through all roles of
// the console for each question about the last one, so with hundreds of roles the row that
// gives the right directly is looked up first.
const catalogSQL = `
SELECT
	d.datname,
	pg_catalog.pg_get_userbyid(d.datdba),
	d.datcollate,
	d.datctype,
	d.datlocprovider::text,
	d.datlocale,
	d.datallowconn,
	d.datistemplate,
	COALESCE(c.n, 0),
	EXISTS (
		SELECT 1
		FROM aclexplode(COALESCE(d.datacl, acldefault('d', d.datdba))) acl
		WHERE acl.grantee = 0
		  AND acl.privilege_type = 'CONNECT'
	),
	r.rolsuper,
	r.rolcanlogin,
	r.rolcreatedb,
	r.rolcreaterole,
	r.rolreplication,
	NOT (
		pg_catalog.pg_has_role(r.oid, 'USAGE')
		AND pg_catalog.pg_has_role(r.oid, 'SET')
		AND CASE
			WHEN EXISTS (
				SELECT FROM pg_catalog.pg_auth_members m
				WHERE m.roleid = r.oid AND m.admin_option AND m.member = me.oid
			) THEN true
			ELSE pg_catalog.pg_has_role(r.oid, 'MEMBER WITH ADMIN OPTION')
		END
	),
	r.rolconnlimit
FROM pg_database d
JOIN pg_roles r ON r.oid = d.datdba
JOIN pg_roles me ON me.rolname = CURRENT_USER
LEFT JOIN (
	SELECT datname, count(*)::int AS n
	FROM pg_stat_activity
	WHERE ` + clientSessionSQL + `
	  AND pid <> pg_backend_pid()
	GROUP BY datname
) c ON c.datname = d.datname
`

// clientSessionSQL is true for a session of a client in pg_stat_activity. PostgreSQL
// hides the kind of a session from a role that has no rights on its user, but still
// shows that there is a user, and only sessions of clients have one next to a database.
const clientSessionSQL = `datid IS NOT NULL AND usesysid IS NOT NULL AND (backend_type IS NULL OR backend_type = 'client backend')`

// A session whose kind is hidden hides its address, too. It may come from anywhere, so
// it must not look like one of this server.
const listConnectionGroupsSQL = `
SELECT
	datname,
	usename,
	CASE WHEN backend_type IS NULL THEN '` + hiddenClient + `' ELSE COALESCE(client_addr::text, 'local') END,
	COALESCE(application_name, ''),
	state,
	count(*)::int
FROM pg_stat_activity
WHERE ` + clientSessionSQL + `
  AND pid <> pg_backend_pid()
GROUP BY datname, usename, client_addr, application_name, state, backend_type IS NULL
ORDER BY datname, usename, client_addr
`

const (
	connectTimeout = 5 * time.Second
	// readTimeout keeps every read below the 30 second HTTP write timeout.
	readTimeout  = 20 * time.Second
	vaultTimeout = 10 * time.Second
)

type PoolCatalog struct {
	pool   *pgxpool.Pool
	pooled *pgxpool.Pool
	// watch is the one connection of the page Activity, and own the connections of the
	// console as the role of a project: see activity.go.
	watch *pgxpool.Pool
	own   *ownSessions
	last  *lastNames
}

// Open refuses settings that cannot work, and asks PostgreSQL nothing: the console has to
// start also while PostgreSQL does not answer. Every connection checks which PostgreSQL it
// has reached.
func Open(ctx context.Context, cfg config.Config) (*Service, func(), error) {
	policy := NewPolicy(cfg)
	noop := func() {}
	if !cfg.PostgresConfigured() {
		if cfg.Production() {
			return nil, noop, errors.New("REDGRES_POSTGRES_HOST: production requires a complete administrative connection")
		}
		return NewService(nil, policy), noop, nil
	}
	password, err := readPasswordFile(cfg.PostgresPasswordFile, cfg.Production())
	if err != nil {
		return nil, noop, err
	}
	vaultKey, err := loadVaultKey(cfg)
	if err != nil {
		password = ""
		return nil, noop, err
	}
	pool, err := connectPool(ctx, cfg, password)
	if err != nil {
		password = ""
		return nil, noop, err
	}
	var pooled *pgxpool.Pool
	if cfg.PostgresPooledPort != "" {
		pooled, err = connectPooledPool(ctx, cfg, password)
		if err != nil {
			password = ""
			pool.Close()
			return nil, noop, err
		}
	}
	watch, err := connectWatchPool(ctx, cfg, password)
	password = ""
	if err != nil {
		if pooled != nil {
			pooled.Close()
		}
		pool.Close()
		return nil, noop, err
	}
	closer := func() {
		watch.Close()
		if pooled != nil {
			pooled.Close()
		}
		pool.Close()
	}
	svc := NewServiceWithVaultKey(PoolCatalog{pool: pool, pooled: pooled, watch: watch, own: &ownSessions{}, last: &lastNames{}}, policy, vaultKey)
	return svc, closer, nil
}

func connectPool(ctx context.Context, cfg config.Config, password string) (*pgxpool.Pool, error) {
	poolCfg, err := adminPoolConfig(cfg, password)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, ErrUnavailable
	}
	return pool, nil
}

func connectPooledPool(ctx context.Context, cfg config.Config, password string) (*pgxpool.Pool, error) {
	poolCfg, err := pooledPoolConfig(cfg, password)
	if err != nil {
		return nil, err
	}
	pool, err := pgxpool.NewWithConfig(ctx, poolCfg)
	if err != nil {
		return nil, ErrUnavailable
	}
	return pool, nil
}

func adminPoolConfig(cfg config.Config, password string) (*pgxpool.Config, error) {
	if _, err := strconv.ParseUint(cfg.PostgresPort, 10, 16); err != nil {
		return nil, errors.New("REDGRES_POSTGRES_PORT: invalid value")
	}
	// The port must be part of the keyword DSN. pgx builds the sslmode=prefer
	// plaintext fallback from the parsed DSN, so a post-parse ConnConfig.Port
	// mutation is lost and the fallback dials the default port (5432).
	poolCfg, err := pgxpool.ParseConfig(keywordConnInfo(cfg) + " port=" + cfg.PostgresPort)
	if err != nil {
		return nil, ErrUnavailable
	}
	poolCfg.ConnConfig.Password = password
	onlyServer(&poolCfg.ConnConfig.Config, cfg, false)
	// In a cluster that began with PostgreSQL 14 or older every project may put functions
	// and operators into the schema public of this database. PostgreSQL takes one that fits
	// better than its own, and it would run with the rights of the console.
	poolCfg.ConnConfig.RuntimeParams["search_path"] = "pg_catalog"
	// The connections to one database are made from this configuration, too. PostgreSQL says
	// its version by itself when it lets somebody in, so this costs nothing.
	poolCfg.ConnConfig.AfterConnect = func(_ context.Context, conn *pgconn.PgConn) error {
		return checkServerVersion(conn.ParameterStatus("server_version"), cfg.PostgresExpectedMajor)
	}
	// A restart of PostgreSQL ends the connections that the pool keeps. Each is tried before
	// it is lent, so the first request afterwards gets a new one and nothing is sent twice.
	poolCfg.ShouldPing = func(context.Context, pgxpool.ShouldPingParams) bool { return true }
	poolCfg.MaxConns = 4
	poolCfg.MinConns = 0
	poolCfg.MaxConnLifetime = time.Hour
	return poolCfg, nil
}

func pooledPoolConfig(cfg config.Config, password string) (*pgxpool.Config, error) {
	if _, err := strconv.ParseUint(cfg.PostgresPooledPort, 10, 16); err != nil {
		return nil, errors.New("REDGRES_POSTGRES_POOLED_PORT: invalid value")
	}
	// Port must be in the keyword DSN (see adminPoolConfig for the fallback
	// port-loss rationale).
	poolCfg, err := pgxpool.ParseConfig(keywordPooledConnInfo(cfg) + " port=" + cfg.PostgresPooledPort)
	if err != nil {
		return nil, ErrUnavailable
	}
	poolCfg.ConnConfig.Password = password
	onlyServer(&poolCfg.ConnConfig.Config, cfg, true)
	poolCfg.ConnConfig.DefaultQueryExecMode = pgx.QueryExecModeSimpleProtocol
	poolCfg.ShouldPing = func(context.Context, pgxpool.ShouldPingParams) bool { return false }
	poolCfg.MaxConns = 4
	poolCfg.MinConns = 0
	poolCfg.MaxConnLifetime = time.Hour
	return poolCfg, nil
}

func keywordConnInfo(cfg config.Config) string {
	return keywordConnInfoForDB(cfg, cfg.PostgresDatabase)
}

func keywordPooledConnInfo(cfg config.Config) string {
	return keywordConnInfoForDB(cfg, "pgbouncer")
}

func keywordConnInfoForDB(cfg config.Config, dbname string) string {
	parts := []string{
		"host=" + keywordValue(cfg.PostgresHost),
		"user=" + keywordValue(cfg.PostgresUser),
		"dbname=" + keywordValue(dbname),
		"sslmode=" + keywordValue(cfg.PostgresSSLMode),
		"connect_timeout=10",
		"application_name=redgres",
	}
	if cfg.PostgresSSLRootCert != "" {
		parts = append(parts, "sslrootcert="+quoteKeyword(cfg.PostgresSSLRootCert))
	}
	// While PostgreSQL or PgBouncer is down, any account of this server can listen on its port, and
	// sslmode=require takes every certificate. Whoever does must not get the password by asking for
	// it in clear. onlyServer looks who it is, but not at every port.
	if ip := net.ParseIP(cfg.PostgresHost); cfg.PostgresHost == "localhost" || ip != nil && ip.IsLoopback() {
		parts = append(parts, "require_auth=!password")
	}
	return strings.Join(parts, " ")
}

func keywordValue(value string) string {
	if strings.ContainsAny(value, " \\'") {
		return quoteKeyword(value)
	}
	return value
}

func quoteKeyword(value string) string {
	return "'" + strings.ReplaceAll(value, `'`, `\'`) + "'"
}

func readPasswordFile(path string, production bool) (string, error) {
	raw, err := readSecretFile(path, "REDGRES_POSTGRES_PASSWORD_FILE", production)
	if err != nil {
		return "", err
	}
	password := string(raw)
	for i := range raw {
		raw[i] = 0
	}
	return password, nil
}

func readSecretFile(path, envName string, production bool) ([]byte, error) {
	raw, err := readSecretBytes(path, envName, production)
	if err != nil {
		return nil, err
	}
	trimmed := strings.TrimRight(string(raw), "\r\n")
	for i := range raw {
		raw[i] = 0
	}
	if trimmed == "" {
		return nil, errors.New(envName + ": is empty")
	}
	out := []byte(trimmed)
	return out, nil
}

func readSecretBytes(path, envName string, production bool) ([]byte, error) {
	raw, err := securefile.ReadRegularInfo(path, func(info fs.FileInfo) error {
		if production && info.Mode().Perm()&0o077 != 0 && !trustedSystemdVaultCredential(path, envName, info) {
			return errors.New(envName + ": must not be group or world accessible")
		}
		return nil
	})
	if err != nil {
		if errors.Is(err, securefile.ErrNotRegular) {
			return nil, errors.New(envName + ": must be a regular file")
		}
		if strings.HasPrefix(err.Error(), envName+":") {
			return nil, err
		}
		return nil, errors.New(envName + ": is unavailable")
	}
	return raw, nil
}

// VaultKeyFile returns the file with the key of the vault, byte for byte, for the
// download of a backup. Without a vault it is nil.
func VaultKeyFile(cfg config.Config) ([]byte, error) {
	path := strings.TrimSpace(cfg.LegacyVaultSecretFile)
	if path == "" {
		return nil, nil
	}
	return readSecretBytes(path, "REDGRES_LEGACY_VAULT_SECRET_FILE", cfg.Production())
}

func loadVaultKey(cfg config.Config) (string, error) {
	path := strings.TrimSpace(cfg.LegacyVaultSecretFile)
	if path == "" {
		return "", nil
	}
	raw, err := readSecretFile(path, "REDGRES_LEGACY_VAULT_SECRET_FILE", cfg.Production())
	if err != nil {
		return "", err
	}
	key := secrets.DeriveVaultKey(string(raw))
	for i := range raw {
		raw[i] = 0
	}
	return key, nil
}

// checkServerVersion refuses a PostgreSQL that nobody tested Redgres with, and one that is
// not the one that the settings expect. version is "19.1 (Ubuntu 19.1-1.pgdg24.04+2)" or
// "19beta1". It is no secret, so the message may name it.
func checkServerVersion(version string, expected int) error {
	digits := len(version) - len(strings.TrimLeft(version, "0123456789"))
	major, err := strconv.Atoi(version[:digits])
	message := ""
	switch {
	case err != nil:
		message = "PostgreSQL does not say which version it is, so Redgres does not use it."
	case !release.SupportedPostgreSQLMajor(major):
		message = fmt.Sprintf("PostgreSQL %d runs, and this version of Redgres does not work with it.", major)
	case expected != 0 && expected != major:
		message = fmt.Sprintf("PostgreSQL %d runs, but the settings of Redgres expect %d (REDGRES_POSTGRES_EXPECTED_MAJOR).", major, expected)
	default:
		return nil
	}
	return Unavailable{Reason: ReasonWrongVersion, Message: message}
}

func (c PoolCatalog) Ping(ctx context.Context) error {
	if c.pool == nil {
		return ErrUnavailable
	}
	if err := c.pool.Ping(ctx); err != nil {
		return unavailable(err)
	}
	return nil
}

const pooledShowVersionSQL = "SHOW VERSION"

// PingPooled asks the console of PgBouncer. That is the one database that a full
// PgBouncer still lets in, so whether an application gets in has to be counted.
func (c PoolCatalog) PingPooled(ctx context.Context) error {
	if c.pooled == nil {
		return ErrNotConfigured
	}
	lists, err := poolerRows(ctx, c.pooled, poolerListsSQL)
	if err != nil {
		// A restart of PgBouncer leaves dead connections behind, and this pool does not
		// check one before it lends it out.
		c.pooled.Reset()
		lists, err = poolerRows(ctx, c.pooled, poolerListsSQL)
	}
	if err != nil {
		return unavailable(err)
	}
	settings, err := poolerRows(ctx, c.pooled, poolerConfigSQL)
	if err != nil {
		return unavailable(err)
	}
	return poolerRoom(lists, settings)
}

func (c PoolCatalog) List(ctx context.Context) ([]CatalogRow, error) {
	rows, err := c.pool.Query(ctx, catalogSQL+" ORDER BY d.datname")
	if err != nil {
		return nil, unavailable(err)
	}
	defer rows.Close()
	var out []CatalogRow
	for rows.Next() {
		row, err := scanCatalogRow(rows)
		if err != nil {
			return nil, unavailable(err)
		}
		out = append(out, row)
	}
	if rows.Err() != nil {
		return nil, unavailable(rows.Err())
	}
	return out, nil
}

const tableSearchPath = "pg_catalog,information_schema,pg_temp"

// listTablesSQL reads the catalog. information_schema.tables leaves out every table that
// the console has no rights on, and a database with only such tables looks empty. The
// owner of the database is the user that the application signs in as. What an extension
// keeps for itself is no table of the project. PostgreSQL has no answer about a table
// that is made or deleted at this moment, and one without an answer would fail the list.
const listTablesSQL = `
SELECT
	n.nspname,
	c.relname,
	pg_catalog.pg_get_userbyid(c.relowner),
	t.readable,
	t.extension
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
JOIN pg_catalog.pg_database d ON d.datname = pg_catalog.current_database()
CROSS JOIN LATERAL (
	SELECT
		pg_catalog.has_schema_privilege(d.datdba, n.oid, 'USAGE') AND pg_catalog.has_table_privilege(d.datdba, c.oid, 'SELECT') AS readable,
		EXISTS (
			SELECT 1
			FROM pg_catalog.pg_depend e
			WHERE e.classid = 'pg_catalog.pg_class'::pg_catalog.regclass
			  AND e.objid = c.oid
			  AND e.deptype = 'e'
		) AS extension
) t
WHERE c.relkind IN ('r', 'p')
  AND c.relpersistence <> 't'
  AND t.readable IS NOT NULL
  AND (t.readable OR NOT t.extension)
  AND n.nspname NOT IN ('pg_catalog', 'information_schema')
ORDER BY n.nspname, c.relname
LIMIT 501
`

func (c PoolCatalog) targetConfig(database string) *pgx.ConnConfig {
	connCfg := c.pool.Config().ConnConfig.Copy()
	params := make(map[string]string, len(connCfg.RuntimeParams)+16)
	for key, value := range connCfg.RuntimeParams {
		params[key] = value
	}
	// The one of the pool is for its own database. A project keeps what its user has.
	delete(params, "search_path")
	// Values are rendered as text and sent back, so both directions must agree.
	params["datestyle"] = "ISO"
	params["intervalstyle"] = "postgres"
	params["bytea_output"] = "hex"
	params["extra_float_digits"] = "1"
	params["client_encoding"] = "UTF8"
	// Whoever owns the database can give it defaults that would stop a session.
	params["local_preload_libraries"] = ""
	params["transaction_timeout"] = "0"
	params["idle_session_timeout"] = "0"
	params["idle_in_transaction_session_timeout"] = "0"
	connCfg.RuntimeParams = params
	connCfg.Database = database
	return connCfg
}

// administratorConfig also keeps the defaults of the database from taking the
// rights of the administrator away or changing how names are written.
func (c PoolCatalog) administratorConfig(database string) *pgx.ConnConfig {
	connCfg := c.targetConfig(database)
	connCfg.RuntimeParams["search_path"] = tableSearchPath
	connCfg.RuntimeParams["role"] = "none"
	connCfg.RuntimeParams["quote_all_identifiers"] = "off"
	connCfg.RuntimeParams["statement_timeout"] = "0"
	connCfg.RuntimeParams["lock_timeout"] = "0"
	connCfg.RuntimeParams["default_transaction_read_only"] = "off"
	return connCfg
}

// connectTarget opens a short-lived connection to one database as the
// administrator. It must only read the system catalogs there: see ProjectLogin.
// Only connecting is bounded here; the caller's context bounds the statements
// that follow.
func (c PoolCatalog) connectTarget(ctx context.Context, database string) (*pgx.Conn, error) {
	if c.pool == nil {
		return nil, ErrUnavailable
	}
	connectCtx, cancel := context.WithTimeout(ctx, connectTimeout)
	defer cancel()
	conn, err := pgx.ConnectConfig(connectCtx, c.administratorConfig(database))
	if err != nil {
		return nil, targetError(err, databaseClosedMessage)
	}
	if _, err := conn.Exec(connectCtx, "SELECT pg_catalog.set_config('search_path', $1, false)", tableSearchPath); err != nil {
		closeConn(conn)
		return nil, unavailable(err)
	}
	return conn, nil
}

// targetError knows that PostgreSQL refuses a sign-in with 42501 only when the user has
// no CONNECT right on the database.
func targetError(err error, closed string) error {
	reason := unavailable(err)
	if refused, ok := reason.(Unavailable); ok && refused.Reason == ReasonPermissionDenied {
		refused.Message = closed
		return refused
	}
	return reason
}

// connectVault bounds connect plus statements, because every vault operation
// touches at most a few hundred short rows.
func (c PoolCatalog) connectVault(ctx context.Context) (*pgx.Conn, context.Context, context.CancelFunc, error) {
	vctx, cancel := context.WithTimeout(ctx, vaultTimeout)
	conn, err := c.connectTarget(vctx, vaultDatabase)
	if err != nil {
		cancel()
		return nil, nil, func() {}, targetError(err, vaultClosedMessage)
	}
	return conn, vctx, func() {
		closeConn(conn)
		cancel()
	}, nil
}

func (c PoolCatalog) ListTables(ctx context.Context, database string) ([]TableItem, error) {
	if err := ValidateIdentifier(database); err != nil {
		return nil, err
	}
	conn, err := c.connectTarget(ctx, database)
	if err != nil {
		return nil, err
	}
	defer closeConn(conn)
	rows, err := conn.Query(ctx, listTablesSQL)
	if err != nil {
		return nil, unavailable(err)
	}
	defer rows.Close()
	var out []TableItem
	for rows.Next() {
		if len(out) >= listCap+1 {
			break
		}
		var item TableItem
		if err := rows.Scan(&item.Schema, &item.Name, &item.Owner, &item.Readable, &item.Extension); err != nil {
			return nil, unavailable(err)
		}
		out = append(out, item)
	}
	if rows.Err() != nil {
		return nil, unavailable(rows.Err())
	}
	return out, nil
}

// tableSizesSQL adds up the partitions of a partitioned table, which holds no
// rows of its own. reltuples is -1 until the first ANALYZE, which a small table
// may never get. PostgreSQL also counts what was inserted and deleted, but it
// forgets that in a crash: a count of 0 for a table that has pages is no answer.
// Since PostgreSQL 18 the owner of a table can store any number, also NaN and
// Infinity, so the sum stops at the largest number a browser keeps exactly.
const tableSizesSQL = `
SELECT want.place, size.estimate, size.bytes
FROM unnest($1::text[], $2::text[]) WITH ORDINALITY AS want(schema, name, place)
JOIN pg_catalog.pg_namespace n ON n.nspname = want.schema
JOIN pg_catalog.pg_class c ON c.relnamespace = n.oid AND c.relname = want.name
CROSS JOIN LATERAL (
	SELECT
		CASE WHEN pg_catalog.bool_and(part.rows IS NOT NULL) THEN LEAST(pg_catalog.sum(part.rows), 9007199254740991)::pg_catalog.int8 END AS estimate,
		COALESCE(pg_catalog.sum(pg_catalog.pg_total_relation_size(part.oid)), 0)::pg_catalog.int8 AS bytes
	FROM (
		SELECT l.oid, CASE
			WHEN l.reltuples >= 0 AND l.reltuples < 'Infinity' THEN l.reltuples::pg_catalog.float8
			WHEN l.relkind <> 'r' THEN NULL
			WHEN pg_catalog.pg_relation_size(l.oid) = 0 THEN 0
			ELSE NULLIF(pg_catalog.pg_stat_get_live_tuples(l.oid), 0)
		END AS rows
		FROM pg_catalog.pg_class l
		WHERE (c.relkind <> 'p' AND l.oid = c.oid)
		   OR (c.relkind = 'p' AND l.oid IN (SELECT t.relid FROM pg_catalog.pg_partition_tree(c.oid) t WHERE t.isleaf))
	) part
) size
`

func (c PoolCatalog) TableSizes(ctx context.Context, database string, tables []TableItem) error {
	if err := ValidateIdentifier(database); err != nil {
		return err
	}
	conn, err := c.connectTarget(ctx, database)
	if err != nil {
		return err
	}
	defer closeConn(conn)
	// Reading a size waits for a table that a migration holds. The list must
	// not wait with it, so it shows no sizes then.
	if _, err := conn.Exec(ctx, "SELECT pg_catalog.set_config('lock_timeout', '1s', false), pg_catalog.set_config('statement_timeout', '5s', false)"); err != nil {
		return unavailable(err)
	}
	schemas, names := make([]string, len(tables)), make([]string, len(tables))
	for i, item := range tables {
		schemas[i], names[i] = item.Schema, item.Name
	}
	rows, err := conn.Query(ctx, tableSizesSQL, schemas, names)
	if err != nil {
		return mapSizeError(err)
	}
	defer rows.Close()
	for rows.Next() {
		var place int64
		var estimate, size *int64
		if err := rows.Scan(&place, &estimate, &size); err != nil {
			return unavailable(err)
		}
		tables[place-1].EstimatedRows, tables[place-1].SizeBytes = estimate, size
	}
	return mapSizeError(rows.Err())
}

// mapSizeError forgives sizes that were locked or took too long.
func mapSizeError(err error) error {
	var pgErr *pgconn.PgError
	if err == nil || (errors.As(err, &pgErr) && (pgErr.Code == "55P03" || pgErr.Code == "57014")) {
		return nil
	}
	return ErrUnavailable
}

func (c PoolCatalog) Lookup(ctx context.Context, name string) (CatalogRow, error) {
	row, err := scanCatalogRow(c.pool.QueryRow(ctx, catalogSQL+" WHERE d.datname = $1", name))
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return CatalogRow{}, ErrNotFound
		}
		return CatalogRow{}, unavailable(err)
	}
	return row, nil
}

func (c PoolCatalog) ListConnectionGroups(ctx context.Context) ([]ConnectionGroup, error) {
	if c.pool == nil {
		return nil, ErrUnavailable
	}
	rows, err := c.pool.Query(ctx, listConnectionGroupsSQL)
	if err != nil {
		return nil, unavailable(err)
	}
	defer rows.Close()
	out := make([]ConnectionGroup, 0)
	for rows.Next() {
		var (
			database    *string
			user        *string
			client      string
			application *string
			state       *string
			count       int
		)
		if err := rows.Scan(&database, &user, &client, &application, &state, &count); err != nil {
			return nil, unavailable(err)
		}
		group := ConnectionGroup{Client: client, Count: count}
		if database != nil {
			group.Database = *database
		}
		if user != nil {
			group.User = *user
		}
		if application != nil {
			group.Application = *application
		}
		if state != nil {
			group.State = *state
		}
		out = append(out, displayConnectionGroup(group))
	}
	if rows.Err() != nil {
		return nil, unavailable(rows.Err())
	}
	return out, nil
}

const vaultDatabase = "database_console_vault"

// savedRoleNamesSQL is existence-only. $1 is a non-nil []string, encoded as
// PostgreSQL text[] by pgx v5.10.0 TryWrapSliceEncodePlan (pgtype/pgtype.go).
const savedRoleNamesSQL = `SELECT role_name FROM public.project_credentials WHERE role_name = ANY($1)`

func uniqueRoleNames(roles []string, max int) []string {
	seen := make(map[string]struct{}, len(roles))
	out := make([]string, 0, len(roles))
	for _, role := range roles {
		if _, ok := seen[role]; ok {
			continue
		}
		seen[role] = struct{}{}
		out = append(out, role)
		if max > 0 && len(out) >= max {
			break
		}
	}
	return out
}

func mapVaultError(err error) error {
	if err == nil {
		return nil
	}
	var known Unavailable
	if errors.As(err, &known) {
		return known
	}
	return ErrVaultUnavailable
}

func (c PoolCatalog) SavedRoleNames(ctx context.Context, roles []string) (map[string]struct{}, error) {
	if len(roles) == 0 {
		return map[string]struct{}{}, nil
	}
	unique := uniqueRoleNames(roles, listCap)
	if len(unique) == 0 {
		return map[string]struct{}{}, nil
	}
	conn, vctx, closeVault, err := c.connectVault(ctx)
	if err != nil {
		return nil, mapVaultError(err)
	}
	defer closeVault()
	rows, err := conn.Query(vctx, savedRoleNamesSQL, unique)
	if err != nil {
		return nil, mapVaultError(err)
	}
	defer rows.Close()
	out := make(map[string]struct{})
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, mapVaultError(err)
		}
		out[name] = struct{}{}
	}
	if err := rows.Err(); err != nil {
		return nil, mapVaultError(err)
	}
	return out, nil
}

const systemIdentifierSQL = `SELECT system_identifier FROM pg_control_system()`

func formatSystemIdentifier(id int64) string {
	return strconv.FormatInt(id, 10)
}

func (c PoolCatalog) SystemIdentifier(ctx context.Context) (string, error) {
	if c.pool == nil {
		return "", ErrUnavailable
	}
	var id int64
	if err := c.pool.QueryRow(ctx, systemIdentifierSQL).Scan(&id); err != nil {
		return "", unavailable(err)
	}
	return formatSystemIdentifier(id), nil
}

const encryptedPasswordSQL = `SELECT encrypted_password FROM public.project_credentials WHERE role_name = $1`

func (c PoolCatalog) EncryptedPassword(ctx context.Context, role string) (string, error) {
	if err := ValidateIdentifier(role); err != nil {
		return "", err
	}
	conn, vctx, closeVault, err := c.connectVault(ctx)
	if err != nil {
		return "", unavailable(err)
	}
	defer closeVault()
	var token string
	if err := conn.QueryRow(vctx, encryptedPasswordSQL, role).Scan(&token); err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return "", ErrNotFound
		}
		return "", unavailable(err)
	}
	if token == "" {
		return "", ErrNotFound
	}
	return token, nil
}

type rowScanner interface {
	Scan(dest ...any) error
}

func scanCatalogRow(scanner rowScanner) (CatalogRow, error) {
	var row CatalogRow
	if err := scanner.Scan(
		&row.Name,
		&row.Owner,
		&row.Collation,
		&row.CType,
		&row.LocaleProvider,
		&row.Locale,
		&row.AllowConn,
		&row.IsTemplate,
		&row.ConnectionCount,
		&row.PublicCanConnect,
		&row.OwnerIsSuperuser,
		&row.OwnerCanLogin,
		&row.OwnerCreatedb,
		&row.OwnerCreaterole,
		&row.OwnerReplication,
		&row.OwnerForeign,
		&row.OwnerConnectionLimit,
	); err != nil {
		return CatalogRow{}, err
	}
	return row, nil
}
