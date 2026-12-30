package postgresadmin

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/operations"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const (
	projectRoleConnectionLimit = 20
	createCompensateTimeout    = 30 * time.Second

	// roleMarkerPrefix starts the comment on every role Redgres creates. The
	// rest is unique per operation, which proves later that this operation, and
	// not somebody else, created the role.
	roleMarkerPrefix   = "redgres "
	createMarkerPrefix = roleMarkerPrefix + "create "

	// closedAtFirst keeps every project out of a new database until LockConnect has run.
	// PostgreSQL gives PUBLIC the right to connect, and the console can be killed before it
	// takes that away. ALLOW_CONNECTIONS false would hide the database from the console.
	closedAtFirst = " CONNECTION LIMIT 0"
)

const insertCredentialSQL = `INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ($1, $2, now())`

const deleteCredentialSQL = `DELETE FROM public.project_credentials WHERE role_name = $1`

const databaseExistsSQL = `SELECT 1 FROM pg_database WHERE datname = $1`

const roleExistsSQL = `SELECT 1 FROM pg_roles WHERE rolname = $1`

const databaseOwnerSQL = `SELECT pg_catalog.pg_get_userbyid(datdba) FROM pg_catalog.pg_database WHERE datname = $1`

const databaseOwnedSQL = `SELECT EXISTS (SELECT 1 FROM pg_catalog.pg_database WHERE datname = $1 AND pg_catalog.pg_get_userbyid(datdba) = $2)`

// halfMadeSQL finds the databases that a killed console left before LockConnect: a role of
// create owns them and nothing else, nobody gets in, and nobody has touched their rights. The
// role was new, so a second database of it was made and closed by somebody else.
const halfMadeSQL = `
SELECT d.datname, r.rolname
FROM pg_catalog.pg_database d
JOIN pg_catalog.pg_roles r ON r.oid = d.datdba
WHERE d.datconnlimit = 0
  AND d.datacl IS NULL
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_database other WHERE other.datdba = d.datdba AND other.oid <> d.oid)
  AND pg_catalog.starts_with(pg_catalog.shobj_description(r.oid, 'pg_authid'), $1)
`

const databaseMissingSQL = `SELECT NOT EXISTS (SELECT 1 FROM pg_catalog.pg_database WHERE datname = $1)`

const roleMarkerSQL = `SELECT COALESCE(pg_catalog.shobj_description(oid, 'pg_authid'), '') FROM pg_catalog.pg_roles WHERE rolname = $1`

const roleUnusedSQL = `
SELECT r.rolcanlogin
  AND NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls)
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_database d WHERE d.datdba = r.oid)
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_auth_members m WHERE m.member = r.oid)
  AND NOT EXISTS (
    SELECT 1 FROM pg_catalog.pg_auth_members m
    WHERE m.roleid = r.oid AND pg_catalog.pg_get_userbyid(m.member) <> $2
  )
  AND NOT EXISTS (SELECT 1 FROM pg_catalog.pg_stat_activity a WHERE a.usesysid = r.oid)
FROM pg_catalog.pg_roles r
WHERE r.rolname = $1
`

// terminateDatabaseSQL ends only what PostgreSQL lets the restricted administrator end,
// because one refusal would fail the whole statement and leave all sessions. Workers of
// the server are left alone: CREATE and DROP DATABASE stop them themselves. A session of
// a superuser, or of a role made by hand, stays. PostgreSQL then says that the database
// is in use.
const terminateDatabaseSQL = `
SELECT pg_catalog.pg_terminate_backend(a.pid)
FROM pg_catalog.pg_stat_activity a
JOIN pg_catalog.pg_roles r ON r.oid = a.usesysid
WHERE a.datname = $1
  AND a.pid <> pg_catalog.pg_backend_pid()
  AND a.backend_type = 'client backend'
  AND pg_catalog.pg_has_role(a.usesysid, 'USAGE')
  AND (NOT r.rolsuper OR (SELECT me.rolsuper FROM pg_catalog.pg_roles me WHERE me.rolname = CURRENT_USER))
`

const ownedDatabaseCountSQL = `SELECT COUNT(*)::int FROM pg_database WHERE pg_catalog.pg_get_userbyid(datdba) = $1`

func quoteStringLiteral(value string) string {
	return "'" + strings.ReplaceAll(value, "'", "''") + "'"
}

func formatCreateRole(owner, password string) (string, error) {
	quotedOwner, err := QuoteIdentifier(owner)
	if err != nil {
		return "", err
	}
	verifier, err := PasswordVerifier(password)
	if err != nil {
		return "", err
	}
	return "CREATE ROLE " + quotedOwner + " LOGIN NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION CONNECTION LIMIT " + strconv.Itoa(projectRoleConnectionLimit) + " PASSWORD " + quoteStringLiteral(verifier), nil
}

func formatRoleMarker(owner, marker string) (string, error) {
	quotedOwner, err := QuoteIdentifier(owner)
	if err != nil {
		return "", err
	}
	return "COMMENT ON ROLE " + quotedOwner + " IS " + quoteStringLiteral(marker), nil
}

func formatGrantSetRole(owner, admin string) (string, error) {
	quotedOwner, err := QuoteIdentifier(owner)
	if err != nil {
		return "", err
	}
	quotedAdmin, err := QuoteIdentifier(admin)
	if err != nil {
		return "", err
	}
	return "GRANT " + quotedOwner + " TO " + quotedAdmin + " WITH INHERIT TRUE, SET TRUE", nil
}

// Before 1.3.0 the installer made the server without an encoding (SQL_ASCII) on
// Ubuntu and Debian. Such a server counts and sorts bytes and keeps broken text.
const withoutEncodingSQL = `SELECT EXISTS (SELECT FROM pg_catalog.pg_database WHERE datname = 'template1' AND pg_catalog.pg_encoding_to_char(encoding) = 'SQL_ASCII')`

// Only template0 can be copied into another encoding. The builtin provider needs
// no language of the system.
const inUTF8 = " TEMPLATE template0 ENCODING 'UTF8' LOCALE_PROVIDER builtin BUILTIN_LOCALE 'C.UTF-8'"

// formatCreateDatabase takes the encoding of the server, unless it has none.
func formatCreateDatabase(database, owner string, withoutEncoding bool) (string, error) {
	quotedDB, err := QuoteIdentifier(database)
	if err != nil {
		return "", err
	}
	quotedOwner, err := QuoteIdentifier(owner)
	if err != nil {
		return "", err
	}
	sql := "CREATE DATABASE " + quotedDB + " OWNER " + quotedOwner + closedAtFirst
	if withoutEncoding {
		sql += inUTF8
	}
	return sql, nil
}

func formatRevokePublicConnect(database string) (string, error) {
	quotedDB, err := QuoteIdentifier(database)
	if err != nil {
		return "", err
	}
	return "REVOKE CONNECT ON DATABASE " + quotedDB + " FROM PUBLIC", nil
}

func formatGrantConnect(database, owner string) (string, error) {
	quotedDB, err := QuoteIdentifier(database)
	if err != nil {
		return "", err
	}
	quotedOwner, err := QuoteIdentifier(owner)
	if err != nil {
		return "", err
	}
	return "GRANT CONNECT ON DATABASE " + quotedDB + " TO " + quotedOwner, nil
}

func formatOpenDatabase(database string) (string, error) {
	quotedDB, err := QuoteIdentifier(database)
	if err != nil {
		return "", err
	}
	return "ALTER DATABASE " + quotedDB + " CONNECTION LIMIT -1", nil
}

func formatDropDatabase(database string) (string, error) {
	quotedDB, err := QuoteIdentifier(database)
	if err != nil {
		return "", err
	}
	return "DROP DATABASE IF EXISTS " + quotedDB, nil
}

func formatDropRole(owner string) (string, error) {
	quotedOwner, err := QuoteIdentifier(owner)
	if err != nil {
		return "", err
	}
	return "DROP ROLE IF EXISTS " + quotedOwner, nil
}

func skipGrantSetRole(admin, owner string) bool {
	return admin == "" || admin == "postgres" || admin == owner
}

func (s *Service) Create(ctx context.Context, database, owner string) (CreatedDatabase, error) {
	if err := ValidateIdentifier(database); err != nil {
		return CreatedDatabase{}, err
	}
	if err := ValidateIdentifier(owner); err != nil {
		return CreatedDatabase{}, err
	}
	if s == nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	if s.policy.NewDatabaseDenied(database) || s.policy.NewOwnerDenied(owner) {
		return CreatedDatabase{}, ErrProtected
	}
	if s.catalog == nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	if s.vaultKey == "" {
		return CreatedDatabase{}, ErrUnavailable
	}

	unlock, err := s.lock(ctx, mutationCreate, databaseResource(database), roleResource(owner))
	if err != nil {
		return CreatedDatabase{}, err
	}
	defer unlock()

	existsDB, err := s.catalog.DatabaseExists(ctx, database)
	if err != nil {
		return CreatedDatabase{}, mapCatalogError(err)
	}
	if existsDB {
		return CreatedDatabase{}, Conflict{Field: conflictFieldDatabase}
	}
	if err := s.clearLeftoverRole(ctx, owner); err != nil {
		return CreatedDatabase{}, err
	}

	password, err := GeneratePassword()
	if err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	token, err := secrets.Encrypt(s.vaultKey, []byte(password))
	if err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	id, err := operations.NewID()
	if err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	marker := createMarkerPrefix + id

	fail := func(cause error) (CreatedDatabase, error) {
		s.compensateCreate(ctx, database, owner, marker)
		return CreatedDatabase{}, mapCatalogError(cause)
	}

	if err := s.catalog.CreateRole(ctx, owner, password, token, marker); err != nil {
		if errors.Is(err, errOutcomeUnknown) {
			return fail(err)
		}
		return CreatedDatabase{}, mapCatalogError(err)
	}
	if admin := s.policy.AdminUser(); !skipGrantSetRole(admin, owner) {
		if err := s.catalog.GrantSetRole(ctx, owner, admin); err != nil {
			return fail(err)
		}
	}
	if err := s.catalog.CreateDatabase(ctx, database, owner); err != nil {
		return fail(err)
	}
	if err := s.catalog.LockConnect(ctx, database, owner); err != nil {
		return fail(err)
	}
	return CreatedDatabase{Database: database, Owner: owner, Password: password}, nil
}

// FinishCreates gives the databases whose creation a killed console cut short what they
// lack. Their roles and saved passwords are complete, because they come first. A copy is
// not finished here: Reconcile takes it back.
func (s *Service) FinishCreates(ctx context.Context, finished func(ProjectDatabase)) error {
	if s == nil || s.catalog == nil {
		return nil
	}
	// Somebody who holds a database in an open transaction must not hold up the worker.
	ctx, cancel := context.WithTimeout(ctx, readTimeout)
	defer cancel()
	found, err := s.catalog.HalfMadeDatabases(ctx)
	if err != nil {
		return mapCatalogError(err)
	}
	var failed error
	for _, half := range found {
		if done, err := s.finishCreate(ctx, half); err != nil {
			failed = err
		} else if done {
			finished(half)
		}
	}
	return failed
}

func (s *Service) finishCreate(ctx context.Context, half ProjectDatabase) (bool, error) {
	if s.policy.DatabaseDenied(half.Database) || s.policy.OwnerDenied(half.Owner) {
		return false, nil
	}
	unlock, err := s.lock(ctx, mutationCreate, databaseResource(half.Database), roleResource(half.Owner))
	if err != nil {
		return false, nil // it is being made at this moment
	}
	defer unlock()
	found, err := s.catalog.HalfMadeDatabases(ctx)
	if err != nil || !slices.Contains(found, half) {
		return false, err
	}
	if err := s.catalog.LockConnect(ctx, half.Database, half.Owner); err != nil {
		return false, mapCatalogError(err)
	}
	return true, nil
}

// clearLeftoverRole removes what an interrupted drop or create left behind for
// this role name: a role Redgres manages that nothing uses, or a vault row
// without a role. Any other existing role is a conflict.
func (s *Service) clearLeftoverRole(ctx context.Context, owner string) error {
	marker, exists, err := s.catalog.RoleMarker(ctx, owner)
	if err != nil {
		return mapCatalogError(err)
	}
	// An unreachable vault fails later, when the credential is stored.
	saved, vaultErr := s.catalog.SavedRoleNames(ctx, []string{owner})
	_, hasCredential := saved[owner]
	if exists {
		if !strings.HasPrefix(marker, roleMarkerPrefix) && !hasCredential {
			return Conflict{Field: conflictFieldOwner}
		}
		unused, err := s.catalog.RoleUnused(ctx, owner, s.policy.AdminUser())
		if err != nil {
			return mapCatalogError(err)
		}
		// PostgreSQL itself refuses the drop while the role owns objects or
		// holds privileges in any database.
		if !unused || s.catalog.DropRole(ctx, owner) != nil {
			return Conflict{Field: conflictFieldOwner}
		}
	}
	if vaultErr == nil && hasCredential {
		if err := s.catalog.DeleteCredential(ctx, owner); err != nil {
			return unavailable(err)
		}
	}
	return nil
}

func (s *Service) compensateCreate(ctx context.Context, database, owner, marker string) {
	cctx, cancel := detached(ctx, createCompensateTimeout)
	defer cancel()
	for s.removeCreated(cctx, database, owner, marker) != nil {
		if !waitOutcome(cctx) {
			return
		}
	}
}

// removeCreated drops exactly what one create or duplicate made. The marker
// proves the role is its own and with it the saved password, and a database counts
// as its own only while that role owns it. The role goes last, because it carries
// the proof.
func (s *Service) removeCreated(ctx context.Context, database, owner, marker string) error {
	if s.policy.OwnerDenied(owner) {
		return nil
	}
	found, exists, err := s.catalog.RoleMarker(ctx, owner)
	if err != nil {
		return unavailable(err)
	}
	if !exists || marker == "" || found != marker {
		return nil
	}
	if !s.policy.DatabaseDenied(database) {
		databaseOwner, exists, err := s.catalog.DatabaseOwner(ctx, database)
		if err != nil {
			return unavailable(err)
		}
		if exists && databaseOwner == owner {
			if err := s.catalog.TerminateAndDropDatabase(ctx, database); err != nil {
				return unavailable(err)
			}
		}
	}
	n, err := s.catalog.OwnedDatabaseCount(ctx, owner)
	if err != nil {
		return unavailable(err)
	}
	if n > 0 {
		return nil
	}
	saved, err := s.catalog.SavedRoleNames(ctx, []string{owner})
	if err != nil {
		return unavailable(err)
	}
	if _, present := saved[owner]; present {
		if err := s.catalog.DeleteCredential(ctx, owner); err != nil {
			return unavailable(err)
		}
	}
	if err := s.catalog.DropRole(ctx, owner); err != nil {
		return unavailable(err)
	}
	return nil
}

func (c PoolCatalog) execSimple(ctx context.Context, sql string) error {
	if c.pool == nil {
		return ErrUnavailable
	}
	conn, err := c.pool.Acquire(ctx)
	if err != nil {
		return unavailable(err)
	}
	defer conn.Release()
	results := conn.Conn().PgConn().Exec(ctx, sql)
	_, err = results.ReadAll()
	if err != nil {
		return mapCreateSQLError(err)
	}
	return nil
}

func mapCreateSQLError(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		switch pgErr.Code {
		case "23505", "42710":
			return Conflict{Field: conflictFieldOwner}
		case "42P04":
			return Conflict{Field: conflictFieldDatabase}
		case "55006": // CREATE DATABASE from a template, or DROP DATABASE
			return MutationBlocked{Message: databaseInUseMessage}
		}
	}
	return unavailable(err)
}

func (c PoolCatalog) existsQuery(ctx context.Context, sql, name string) (bool, error) {
	if c.pool == nil {
		return false, ErrUnavailable
	}
	var n int
	err := c.pool.QueryRow(ctx, sql, name).Scan(&n)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, unavailable(err)
	}
	return true, nil
}

func (c PoolCatalog) DatabaseExists(ctx context.Context, name string) (bool, error) {
	if err := ValidateIdentifier(name); err != nil {
		return false, err
	}
	return c.existsQuery(ctx, databaseExistsSQL, name)
}

func (c PoolCatalog) RoleExists(ctx context.Context, name string) (bool, error) {
	if err := ValidateIdentifier(name); err != nil {
		return false, err
	}
	return c.existsQuery(ctx, roleExistsSQL, name)
}

func (c PoolCatalog) queryNamed(ctx context.Context, sql, name string) (string, bool, error) {
	if err := ValidateIdentifier(name); err != nil {
		return "", false, err
	}
	if c.pool == nil {
		return "", false, ErrUnavailable
	}
	var value string
	err := c.pool.QueryRow(ctx, sql, name).Scan(&value)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, unavailable(err)
	}
	return value, true, nil
}

func (c PoolCatalog) DatabaseOwner(ctx context.Context, name string) (string, bool, error) {
	return c.queryNamed(ctx, databaseOwnerSQL, name)
}

func (c PoolCatalog) RoleMarker(ctx context.Context, name string) (string, bool, error) {
	return c.queryNamed(ctx, roleMarkerSQL, name)
}

func (c PoolCatalog) RoleUnused(ctx context.Context, name, admin string) (bool, error) {
	if err := ValidateIdentifier(name); err != nil {
		return false, err
	}
	if c.pool == nil {
		return false, ErrUnavailable
	}
	var unused bool
	if err := c.pool.QueryRow(ctx, roleUnusedSQL, name, admin).Scan(&unused); err != nil {
		return false, unavailable(err)
	}
	return unused, nil
}

func (c PoolCatalog) CreateRole(ctx context.Context, owner, password, encrypted, marker string) error {
	create, err := formatCreateRole(owner, password)
	if err != nil {
		return err
	}
	comment, err := formatRoleMarker(owner, marker)
	if err != nil {
		return err
	}
	return c.execVault(ctx, vaultStatement{sql: create}, vaultStatement{sql: comment}, vaultStatement{insertCredentialSQL, []any{owner, encrypted}})
}

func (c PoolCatalog) GrantSetRole(ctx context.Context, owner, admin string) error {
	sql, err := formatGrantSetRole(owner, admin)
	if err != nil {
		return err
	}
	return c.execSimple(ctx, sql)
}

func (c PoolCatalog) CreateDatabase(ctx context.Context, database, owner string) error {
	if c.pool == nil {
		return ErrUnavailable
	}
	var withoutEncoding bool
	if err := c.pool.QueryRow(ctx, withoutEncodingSQL).Scan(&withoutEncoding); err != nil {
		return unavailable(err)
	}
	sql, err := formatCreateDatabase(database, owner, withoutEncoding)
	if err != nil {
		return err
	}
	return c.createDatabase(ctx, sql, database, owner)
}

// createDatabase treats the database as created when the new role owns it. That
// role was made moments earlier by this operation, so nobody else could have
// created a database for it.
func (c PoolCatalog) createDatabase(ctx context.Context, sql, database, owner string) error {
	return c.execDatabaseCommand(ctx, databaseCommand{
		sql:        sql,
		prefix:     "CREATE DATABASE",
		stop:       true,
		resultSQL:  databaseOwnedSQL,
		resultArgs: []any{database, owner},
	})
}

func (c PoolCatalog) HalfMadeDatabases(ctx context.Context) ([]ProjectDatabase, error) {
	if c.pool == nil {
		return nil, ErrUnavailable
	}
	rows, err := c.pool.Query(ctx, halfMadeSQL, createMarkerPrefix)
	if err != nil {
		return nil, unavailable(err)
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[ProjectDatabase])
	if err != nil {
		return nil, unavailable(err)
	}
	return found, nil
}

// LockConnect lets only the owner in. Until then nobody could connect, see closedAtFirst.
func (c PoolCatalog) LockConnect(ctx context.Context, database, owner string) error {
	revoke, err := formatRevokePublicConnect(database)
	if err != nil {
		return err
	}
	grant, err := formatGrantConnect(database, owner)
	if err != nil {
		return err
	}
	open, err := formatOpenDatabase(database)
	if err != nil {
		return err
	}
	if err := c.adminTx(ctx, revoke, grant, open); err != nil {
		return err
	}
	c.learnNames(ctx)
	return nil
}

type vaultStatement struct {
	sql  string
	args []any
}

// execVault runs statements in one transaction of the vault. A role belongs to the whole
// server and not to one database, so a role and its saved password can change there
// together: whatever stops it, both are the old ones or both are the new ones.
func (c PoolCatalog) execVault(ctx context.Context, statements ...vaultStatement) error {
	conn, vctx, closeVault, err := c.connectVault(ctx)
	if err != nil {
		return err
	}
	defer closeVault()
	return c.runTx(vctx, conn, func(tx pgx.Tx) error {
		for _, statement := range statements {
			if _, err := tx.Exec(vctx, statement.sql, statement.args...); err != nil {
				return mapCreateSQLError(err)
			}
		}
		return nil
	})
}

func (c PoolCatalog) DeleteCredential(ctx context.Context, role string) error {
	if err := ValidateIdentifier(role); err != nil {
		return err
	}
	return c.execVault(ctx, vaultStatement{deleteCredentialSQL, []any{role}})
}

func (c PoolCatalog) TerminateAndDropDatabase(ctx context.Context, database string) error {
	if err := ValidateIdentifier(database); err != nil {
		return err
	}
	if c.pool == nil {
		return ErrUnavailable
	}
	_, _ = c.pool.Exec(ctx, terminateDatabaseSQL, database)
	sql, err := formatDropDatabase(database)
	if err != nil {
		return err
	}
	return c.execSimple(ctx, sql)
}

func (c PoolCatalog) OwnedDatabaseCount(ctx context.Context, owner string) (int, error) {
	if err := ValidateIdentifier(owner); err != nil {
		return 0, err
	}
	if c.pool == nil {
		return 0, ErrUnavailable
	}
	var n int
	if err := c.pool.QueryRow(ctx, ownedDatabaseCountSQL, owner).Scan(&n); err != nil {
		return 0, unavailable(err)
	}
	return n, nil
}

func (c PoolCatalog) DropRole(ctx context.Context, owner string) error {
	sql, err := formatDropRole(owner)
	if err != nil {
		return err
	}
	return c.execSimple(ctx, sql)
}
