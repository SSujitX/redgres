package postgresadmin

import (
	"context"
	"errors"

	"github.com/SSujitX/redgres/internal/operations"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
)

const ownershipSnapshotSQL = `
SELECT
	pg_catalog.pg_get_userbyid(d.datdba),
	COALESCE(d.datacl::text, '')
FROM pg_database d
WHERE d.datname = $1
`

// Clone transfer excludes only direct extension members (pg_depend.deptype = 'e').
// These queries do not infer subsidiary/internal dependency closure.
//
// Intentionally left with their source owner: objects of protected or superuser
// roles, SECURITY DEFINER routines, extensions themselves (PostgreSQL has no
// ALTER EXTENSION ... OWNER), foreign servers and user mappings (they carry
// another system's access), event triggers and operator classes (superuser
// only), and default privileges (they belong to the role, not to an object).
const cloneNamespaceSQL = `
SELECT n.nspname, pg_catalog.pg_get_userbyid(n.nspowner), COALESCE(r.rolsuper, false)
FROM pg_catalog.pg_namespace n
LEFT JOIN pg_catalog.pg_roles r ON r.oid = n.nspowner
WHERE n.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast')
  AND n.nspname !~ '^pg_(toast|temp)'
  AND pg_catalog.pg_get_userbyid(n.nspowner) <> $1
  AND NOT EXISTS (
    SELECT 1
    FROM pg_catalog.pg_depend d
    WHERE d.classid = 'pg_catalog.pg_namespace'::pg_catalog.regclass
      AND d.objid = n.oid
      AND d.deptype = 'e'
  )
`

// cloneRelationSQL omits indexes and sequences linked to a column (serial is
// deptype 'a', identity is 'i'). Both follow ALTER TABLE ... OWNER, and
// PostgreSQL rejects changing a linked sequence on its own.
const cloneRelationSQL = `
SELECT
	n.nspname,
	c.relname,
	c.relkind,
	pg_catalog.pg_get_userbyid(c.relowner),
	COALESCE(r.rolsuper, false)
FROM pg_catalog.pg_class c
JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
LEFT JOIN pg_catalog.pg_roles r ON r.oid = c.relowner
WHERE n.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast')
  AND n.nspname !~ '^pg_(toast|temp)'
  AND c.relkind IN ('r', 'p', 'v', 'm', 'S', 'f')
  AND pg_catalog.pg_get_userbyid(c.relowner) <> $1
  AND NOT EXISTS (
    SELECT 1
    FROM pg_catalog.pg_depend d
    WHERE d.classid = 'pg_catalog.pg_class'::pg_catalog.regclass
      AND d.objid = c.oid
      AND d.deptype = 'e'
  )
  AND NOT EXISTS (
    SELECT 1
    FROM pg_catalog.pg_depend d
    WHERE c.relkind = 'S'
      AND d.classid = 'pg_catalog.pg_class'::pg_catalog.regclass
      AND d.objid = c.oid
      AND d.refclassid = 'pg_catalog.pg_class'::pg_catalog.regclass
      AND d.refobjsubid <> 0
      AND d.deptype IN ('a', 'i')
  )
ORDER BY
  CASE c.relkind
    WHEN 'S' THEN 1
    WHEN 'r' THEN 2
    WHEN 'p' THEN 2
    WHEN 'f' THEN 2
    WHEN 'v' THEN 3
    WHEN 'm' THEN 3
    ELSE 4
  END,
  n.nspname,
  c.relname
`

const cloneTypeSQL = `
SELECT
	n.nspname,
	t.typname,
	pg_catalog.pg_get_userbyid(t.typowner),
	COALESCE(r.rolsuper, false)
FROM pg_catalog.pg_type t
JOIN pg_catalog.pg_namespace n ON n.oid = t.typnamespace
LEFT JOIN pg_catalog.pg_roles r ON r.oid = t.typowner
WHERE n.nspname NOT IN ('pg_catalog', 'information_schema', 'pg_toast')
  AND t.typtype IN ('b', 'c', 'd', 'e', 'r')
  AND NOT (t.typlen = -1 AND t.typelem <> 0)
  AND (
    t.typrelid = 0
    OR EXISTS (
      SELECT 1 FROM pg_catalog.pg_class c
      WHERE c.oid = t.typrelid AND c.relkind = 'c'
    )
  )
  AND pg_catalog.pg_get_userbyid(t.typowner) <> $1
  AND NOT EXISTS (
    SELECT 1
    FROM pg_catalog.pg_depend d
    WHERE d.classid = 'pg_catalog.pg_type'::pg_catalog.regclass
      AND d.objid = t.oid
      AND d.deptype = 'e'
  )
`

const cloneProcSQL = `
SELECT
	n.nspname,
	p.proname,
	pg_catalog.pg_get_function_identity_arguments(p.oid),
	p.prokind,
	pg_catalog.pg_get_userbyid(p.proowner),
	COALESCE(r.rolsuper, false)
FROM pg_catalog.pg_proc p
JOIN pg_catalog.pg_namespace n ON n.oid = p.pronamespace
LEFT JOIN pg_catalog.pg_roles r ON r.oid = p.proowner
WHERE n.nspname NOT IN ('pg_catalog', 'information_schema')
  AND pg_catalog.pg_get_userbyid(p.proowner) <> $1
  AND NOT p.prosecdef
  AND NOT EXISTS (
    SELECT 1
    FROM pg_catalog.pg_depend d
    WHERE d.classid = 'pg_catalog.pg_proc'::pg_catalog.regclass
      AND d.objid = p.oid
      AND d.deptype = 'e'
  )
`

// cloneOtherSQL lists the remaining kinds an ordinary owner can create.
// pg_identify_object returns an identity that is already quoted by PostgreSQL.
const cloneOtherSQL = `
SELECT
	i.type,
	i.identity,
	r.rolname,
	r.rolsuper
FROM pg_catalog.pg_shdepend s
JOIN pg_catalog.pg_roles r ON r.oid = s.refobjid
CROSS JOIN LATERAL pg_catalog.pg_identify_object(s.classid, s.objid, 0) i
WHERE s.dbid = (SELECT oid FROM pg_catalog.pg_database WHERE datname = pg_catalog.current_database())
  AND s.refclassid = 'pg_catalog.pg_authid'::pg_catalog.regclass
  AND s.deptype = 'o'
  AND r.rolname <> $1
  AND i.type = ANY($2)
  AND NOT EXISTS (
    SELECT 1
    FROM pg_catalog.pg_depend d
    WHERE d.classid = s.classid
      AND d.objid = s.objid
      AND d.deptype = 'e'
  )
ORDER BY i.type, i.identity
`

var cloneOtherKindSQL = map[string]string{
	"collation":                 "ALTER COLLATION",
	"conversion":                "ALTER CONVERSION",
	"large object":              "ALTER LARGE OBJECT",
	"operator":                  "ALTER OPERATOR",
	"publication":               "ALTER PUBLICATION",
	"statistics object":         "ALTER STATISTICS",
	"text search configuration": "ALTER TEXT SEARCH CONFIGURATION",
	"text search dictionary":    "ALTER TEXT SEARCH DICTIONARY",
}

const cloneRoleAccessSQL = `
SELECT
	session_user = $1,
	COALESCE(r.rolsuper, false),
	pg_catalog.pg_has_role(session_user, $2, 'MEMBER'),
	pg_catalog.pg_has_role(session_user, $2, 'USAGE')
FROM pg_catalog.pg_roles r
WHERE r.rolname = session_user
`

func formatCreateDatabaseTemplate(database, source, owner string) (string, error) {
	quotedDB, err := QuoteIdentifier(database)
	if err != nil {
		return "", err
	}
	quotedSource, err := QuoteIdentifier(source)
	if err != nil {
		return "", err
	}
	quotedOwner, err := QuoteIdentifier(owner)
	if err != nil {
		return "", err
	}
	return "CREATE DATABASE " + quotedDB + " TEMPLATE " + quotedSource + " OWNER " + quotedOwner, nil
}

func formatAlterSchemaOwner(schema, newOwner string) (string, error) {
	quotedSchema, err := QuoteCatalogIdentifier(schema)
	if err != nil {
		return "", err
	}
	quotedOwner, err := QuoteIdentifier(newOwner)
	if err != nil {
		return "", err
	}
	return "ALTER SCHEMA " + quotedSchema + " OWNER TO " + quotedOwner, nil
}

func formatAlterRelationOwner(relkind, schema, name, newOwner string) (string, error) {
	kind, ok := cloneRelationKindSQL[relkind]
	if !ok {
		return "", ErrUnavailable
	}
	quotedSchema, err := QuoteCatalogIdentifier(schema)
	if err != nil {
		return "", err
	}
	quotedName, err := QuoteCatalogIdentifier(name)
	if err != nil {
		return "", err
	}
	quotedOwner, err := QuoteIdentifier(newOwner)
	if err != nil {
		return "", err
	}
	return kind + " " + quotedSchema + "." + quotedName + " OWNER TO " + quotedOwner, nil
}

func formatAlterTypeOwner(schema, name, newOwner string) (string, error) {
	quotedSchema, err := QuoteCatalogIdentifier(schema)
	if err != nil {
		return "", err
	}
	quotedName, err := QuoteCatalogIdentifier(name)
	if err != nil {
		return "", err
	}
	quotedOwner, err := QuoteIdentifier(newOwner)
	if err != nil {
		return "", err
	}
	return "ALTER TYPE " + quotedSchema + "." + quotedName + " OWNER TO " + quotedOwner, nil
}

func formatAlterRoutineOwner(prokind, schema, name, identityArgs, newOwner string) (string, error) {
	kind := cloneProcKindSQL[prokind]
	if kind == "" {
		kind = "ALTER FUNCTION"
	}
	quotedSchema, err := QuoteCatalogIdentifier(schema)
	if err != nil {
		return "", err
	}
	quotedName, err := QuoteCatalogIdentifier(name)
	if err != nil {
		return "", err
	}
	quotedOwner, err := QuoteIdentifier(newOwner)
	if err != nil {
		return "", err
	}
	if prokind == "a" && identityArgs == "" {
		identityArgs = "*"
	}
	return kind + " " + quotedSchema + "." + quotedName + "(" + identityArgs + ") OWNER TO " + quotedOwner, nil
}

// formatAlterOtherOwner takes the identity from pg_identify_object, never from a request.
func formatAlterOtherOwner(kind, identity, newOwner string) (string, error) {
	command, ok := cloneOtherKindSQL[kind]
	if !ok || identity == "" {
		return "", ErrUnavailable
	}
	quotedOwner, err := QuoteIdentifier(newOwner)
	if err != nil {
		return "", err
	}
	return command + " " + identity + " OWNER TO " + quotedOwner, nil
}

var cloneRelationKindSQL = map[string]string{
	"r": "ALTER TABLE",
	"p": "ALTER TABLE",
	"v": "ALTER VIEW",
	"m": "ALTER MATERIALIZED VIEW",
	"S": "ALTER SEQUENCE",
	"f": "ALTER FOREIGN TABLE",
}

var cloneProcKindSQL = map[string]string{
	"f": "ALTER FUNCTION",
	"w": "ALTER FUNCTION",
	"p": "ALTER PROCEDURE",
	"a": "ALTER AGGREGATE",
}

func skipCloneObjectOwner(policy Policy, owner string) bool {
	return policy.OwnerDenied(owner)
}

func skipCloneTransferOwner(skipOwner func(string) bool, owner string, ownerIsSuperuser bool) bool {
	if ownerIsSuperuser {
		return true
	}
	return skipOwner != nil && skipOwner(owner)
}

func formatGrantTemporaryCatalogRole(owner, admin string) (string, error) {
	quotedOwner, err := QuoteCatalogIdentifier(owner)
	if err != nil {
		return "", err
	}
	quotedAdmin, err := QuoteIdentifier(admin)
	if err != nil {
		return "", err
	}
	return "GRANT " + quotedOwner + " TO " + quotedAdmin + " WITH INHERIT TRUE, SET FALSE", nil
}

func formatRevokeCatalogRole(owner, admin string) (string, error) {
	quotedOwner, err := QuoteCatalogIdentifier(owner)
	if err != nil {
		return "", err
	}
	quotedAdmin, err := QuoteIdentifier(admin)
	if err != nil {
		return "", err
	}
	return "REVOKE " + quotedOwner + " FROM " + quotedAdmin, nil
}

type cloneRoleExecutor interface {
	QueryRoleAccess(ctx context.Context, admin, owner string) (sessionMatches, superuser, member, usage bool, err error)
	Exec(ctx context.Context, sql string) error
}

type pgxCloneRoleExecutor struct {
	tx pgx.Tx
}

func (e pgxCloneRoleExecutor) QueryRoleAccess(ctx context.Context, admin, owner string) (bool, bool, bool, bool, error) {
	var sessionMatches, superuser, member, usage bool
	err := e.tx.QueryRow(ctx, cloneRoleAccessSQL, admin, owner).Scan(
		&sessionMatches,
		&superuser,
		&member,
		&usage,
	)
	return sessionMatches, superuser, member, usage, err
}

func (e pgxCloneRoleExecutor) Exec(ctx context.Context, sql string) error {
	_, err := e.tx.Exec(ctx, sql)
	return err
}

type cloneMembershipManager struct {
	exec      cloneRoleExecutor
	admin     string
	resolved  map[string]struct{}
	temporary []string
}

func newCloneMembershipManager(exec cloneRoleExecutor, admin string) *cloneMembershipManager {
	return &cloneMembershipManager{
		exec:     exec,
		admin:    admin,
		resolved: make(map[string]struct{}),
	}
}

func (m *cloneMembershipManager) ensure(ctx context.Context, owner string) error {
	if m == nil || m.exec == nil {
		return ErrUnavailable
	}
	if _, ok := m.resolved[owner]; ok {
		return nil
	}
	sessionMatches, superuser, member, usage, err := m.exec.QueryRoleAccess(ctx, m.admin, owner)
	if err != nil || !sessionMatches {
		return ErrUnavailable
	}
	if superuser || usage {
		m.resolved[owner] = struct{}{}
		return nil
	}
	if member {
		return ErrUnavailable
	}
	grant, err := formatGrantTemporaryCatalogRole(owner, m.admin)
	if err != nil {
		return err
	}
	if err := m.exec.Exec(ctx, grant); err != nil {
		reason := unavailable(err)
		if refused, ok := reason.(Unavailable); ok && refused.Reason == ReasonPermissionDenied {
			return MutationBlocked{Message: foreignPartMessage(owner)}
		}
		return reason
	}
	m.resolved[owner] = struct{}{}
	m.temporary = append(m.temporary, owner)
	return nil
}

func (m *cloneMembershipManager) release(ctx context.Context) error {
	if m == nil || m.exec == nil {
		return ErrUnavailable
	}
	var failed bool
	for i := len(m.temporary) - 1; i >= 0; i-- {
		revoke, err := formatRevokeCatalogRole(m.temporary[i], m.admin)
		if err != nil {
			failed = true
			continue
		}
		if err := m.exec.Exec(ctx, revoke); err != nil {
			failed = true
		}
	}
	if failed {
		return ErrUnavailable
	}
	return nil
}

// PrepareDuplicate validates a duplicate request without locking or DDL.
// HTTP enqueue calls this before InsertQueued so a missing vault key or
// unreachable vault fails closed with 503 before any operations row.
func (s *Service) PrepareDuplicate(ctx context.Context, source, database, owner string) error {
	if err := ValidateIdentifier(source); err != nil {
		return err
	}
	if err := ValidateIdentifier(database); err != nil {
		return err
	}
	if err := ValidateIdentifier(owner); err != nil {
		return err
	}
	if s == nil {
		return ErrUnavailable
	}
	if s.policy.NewDatabaseDenied(database) || s.policy.NewOwnerDenied(owner) {
		return ErrProtected
	}
	if s.catalog == nil {
		return ErrUnavailable
	}
	if s.policy.DatabaseDenied(source) {
		return ErrNotFound
	}

	row, err := s.catalog.Lookup(ctx, source)
	if err != nil {
		return mapCatalogError(err)
	}
	if row.Owner == "" || !row.AllowConn || (row.IsTemplate && row.OwnerIsSuperuser) {
		return ErrNotFound
	}
	if !s.policy.Manageable(row) && s.policy.DatabaseDenied(row.Name) {
		return ErrNotFound
	}
	if row.OwnerIsSuperuser || !row.OwnerCanLogin || s.policy.OwnerDenied(row.Owner) {
		return ErrProtected
	}
	if !row.Managed() {
		return NotManaged{Role: row.Owner}
	}
	if owner == row.Owner {
		return FieldError{Field: conflictFieldOwner, Message: duplicateSameOwnerMessage}
	}
	if s.vaultKey == "" {
		return ErrUnavailable
	}

	existsDB, err := s.catalog.DatabaseExists(ctx, database)
	if err != nil {
		return mapCatalogError(err)
	}
	if existsDB {
		return Conflict{Field: conflictFieldDatabase}
	}
	existsRole, err := s.catalog.RoleExists(ctx, owner)
	if err != nil {
		return mapCatalogError(err)
	}
	if existsRole {
		return Conflict{Field: conflictFieldOwner}
	}
	saved, err := s.catalog.SavedRoleNames(ctx, []string{owner})
	if err != nil {
		return unavailable(err)
	}
	if _, present := saved[owner]; present {
		return Conflict{Field: conflictFieldOwner}
	}
	return nil
}

func duplicateMarker(operationID string) string {
	return roleMarkerPrefix + "duplicate " + operationID
}

// Duplicate runs one clone in the caller's context. The queue worker uses the
// same steps with durable phases and durable compensation.
func (s *Service) Duplicate(ctx context.Context, source, database, owner string) (CreatedDatabase, error) {
	if s == nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	unlock, err := s.lock(ctx, mutationDuplicate, duplicateResources(source, database, owner)...)
	if err != nil {
		return CreatedDatabase{}, err
	}
	defer unlock()
	if err := s.PrepareDuplicate(ctx, source, database, owner); err != nil {
		return CreatedDatabase{}, err
	}
	id, err := operations.NewID()
	if err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	marker := duplicateMarker(id)
	created, err := s.cloneDatabase(ctx, source, database, owner, marker, func(context.Context, operations.Phase) error { return nil })
	if err != nil {
		s.compensateCreate(ctx, database, owner, marker, true)
		return CreatedDatabase{}, err
	}
	return created, nil
}

// cloneDatabase creates the role, the copy and the vault row. It leaves whatever
// it made in place on failure; the caller removes it by marker. The vault row is
// written last, after every check, so its presence in PhaseVaulting proves that
// the duplicate is complete.
func (s *Service) cloneDatabase(ctx context.Context, source, database, owner, marker string, enter func(context.Context, operations.Phase) error) (CreatedDatabase, error) {
	password, err := GeneratePassword()
	if err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	token, err := secrets.Encrypt(s.vaultKey, []byte(password))
	if err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	snapshot, err := s.catalog.OwnershipSnapshot(ctx, source)
	if err != nil {
		return CreatedDatabase{}, mapCatalogError(err)
	}

	if err := s.catalog.CreateRole(ctx, owner, password, marker); err != nil {
		return CreatedDatabase{}, mapCatalogError(err)
	}
	admin := s.policy.AdminUser()
	if !skipGrantSetRole(admin, owner) {
		if err := s.catalog.GrantSetRole(ctx, owner, admin); err != nil {
			return CreatedDatabase{}, mapCatalogError(err)
		}
	}
	if err := s.catalog.TerminateSessions(ctx, source); err != nil {
		return CreatedDatabase{}, mapCatalogError(err)
	}
	if err := s.catalog.CreateDatabaseTemplate(ctx, database, source, owner); err != nil {
		var blocked MutationBlocked
		if errors.As(err, &blocked) {
			return CreatedDatabase{}, MutationBlocked{Message: sourceInUseMessage}
		}
		return CreatedDatabase{}, mapCatalogError(err)
	}
	if err := s.catalog.LockConnect(ctx, database, owner); err != nil {
		return CreatedDatabase{}, mapCatalogError(err)
	}
	if err := s.assertSourceUnchanged(ctx, source, snapshot); err != nil {
		return CreatedDatabase{}, err
	}

	if err := enter(ctx, operations.PhaseTransferringOwnership); err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	if err := s.catalog.TransferCloneOwnership(ctx, database, owner, admin, func(current string) bool {
		return skipCloneObjectOwner(s.policy, current)
	}); err != nil {
		return CreatedDatabase{}, mapCatalogError(err)
	}
	if err := s.assertSourceUnchanged(ctx, source, snapshot); err != nil {
		return CreatedDatabase{}, err
	}

	if err := enter(ctx, operations.PhaseVaulting); err != nil {
		return CreatedDatabase{}, ErrUnavailable
	}
	if err := s.catalog.InsertCredential(ctx, owner, token); err != nil {
		return CreatedDatabase{}, mapCatalogError(err)
	}
	return CreatedDatabase{Database: database, Owner: owner, Password: password}, nil
}

func (s *Service) assertSourceUnchanged(ctx context.Context, source string, snapshot OwnershipSnapshot) error {
	current, err := s.catalog.OwnershipSnapshot(ctx, source)
	if err != nil {
		return mapCatalogError(err)
	}
	if current.Owner != snapshot.Owner || current.Datacl != snapshot.Datacl {
		return IsolationChanged{}
	}
	return nil
}

func (c PoolCatalog) OwnershipSnapshot(ctx context.Context, database string) (OwnershipSnapshot, error) {
	if err := ValidateIdentifier(database); err != nil {
		return OwnershipSnapshot{}, err
	}
	if c.pool == nil {
		return OwnershipSnapshot{}, ErrUnavailable
	}
	var snap OwnershipSnapshot
	err := c.pool.QueryRow(ctx, ownershipSnapshotSQL, database).Scan(&snap.Owner, &snap.Datacl)
	if err != nil {
		if errors.Is(err, pgx.ErrNoRows) {
			return OwnershipSnapshot{}, ErrNotFound
		}
		return OwnershipSnapshot{}, unavailable(err)
	}
	return snap, nil
}

func (c PoolCatalog) TerminateSessions(ctx context.Context, database string) error {
	if err := ValidateIdentifier(database); err != nil {
		return err
	}
	if c.pool == nil {
		return ErrUnavailable
	}
	if _, err := c.pool.Exec(ctx, terminateDatabaseSQL, database); err != nil {
		return unavailable(err)
	}
	return nil
}

func (c PoolCatalog) CreateDatabaseTemplate(ctx context.Context, database, source, owner string) error {
	sql, err := formatCreateDatabaseTemplate(database, source, owner)
	if err != nil {
		return err
	}
	return c.createDatabase(ctx, sql, database, owner)
}

func (c PoolCatalog) TransferCloneOwnership(ctx context.Context, database, newOwner, admin string, skipOwner func(string) bool) error {
	if err := ValidateIdentifier(database); err != nil {
		return err
	}
	if err := ValidateIdentifier(newOwner); err != nil {
		return err
	}
	if skipOwner == nil {
		skipOwner = func(string) bool { return false }
	}
	conn, err := c.connectTarget(ctx, database)
	if err != nil {
		return unavailable(err)
	}
	defer closeConn(conn)
	return c.runTx(ctx, conn, func(tx pgx.Tx) error {
		return c.transferClone(ctx, tx, newOwner, admin, skipOwner)
	})
}

func (c PoolCatalog) transferClone(ctx context.Context, tx pgx.Tx, newOwner, admin string, skipOwner func(string) bool) error {
	memberships := newCloneMembershipManager(pgxCloneRoleExecutor{tx: tx}, admin)
	if err := c.transferCloneNamespaces(ctx, tx, newOwner, memberships, skipOwner); err != nil {
		return err
	}
	if err := c.transferCloneRelations(ctx, tx, newOwner, memberships, skipOwner); err != nil {
		return err
	}
	if err := c.transferCloneTypes(ctx, tx, newOwner, memberships, skipOwner); err != nil {
		return err
	}
	if err := c.transferCloneRoutines(ctx, tx, newOwner, memberships, skipOwner); err != nil {
		return err
	}
	if err := c.transferCloneOthers(ctx, tx, newOwner, memberships, skipOwner); err != nil {
		return err
	}
	return memberships.release(ctx)
}

func (c PoolCatalog) alterCloneOwner(ctx context.Context, tx pgx.Tx, currentOwner, statement string, memberships *cloneMembershipManager) error {
	if err := memberships.ensure(ctx, currentOwner); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, statement); err != nil {
		return unavailable(err)
	}
	return nil
}

type cloneNamespace struct {
	schema           string
	owner            string
	ownerIsSuperuser bool
}

func (c PoolCatalog) transferCloneNamespaces(ctx context.Context, tx pgx.Tx, newOwner string, memberships *cloneMembershipManager, skipOwner func(string) bool) error {
	rows, err := tx.Query(ctx, cloneNamespaceSQL, newOwner)
	if err != nil {
		return unavailable(err)
	}
	var objects []cloneNamespace
	for rows.Next() {
		var object cloneNamespace
		if err := rows.Scan(&object.schema, &object.owner, &object.ownerIsSuperuser); err != nil {
			rows.Close()
			return unavailable(err)
		}
		objects = append(objects, object)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return unavailable(err)
	}
	rows.Close()
	for _, object := range objects {
		if skipCloneTransferOwner(skipOwner, object.owner, object.ownerIsSuperuser) {
			continue
		}
		sql, err := formatAlterSchemaOwner(object.schema, newOwner)
		if err != nil {
			return err
		}
		if err := c.alterCloneOwner(ctx, tx, object.owner, sql, memberships); err != nil {
			return err
		}
	}
	return nil
}

type cloneRelation struct {
	schema           string
	name             string
	kind             string
	owner            string
	ownerIsSuperuser bool
}

func (c PoolCatalog) transferCloneRelations(ctx context.Context, tx pgx.Tx, newOwner string, memberships *cloneMembershipManager, skipOwner func(string) bool) error {
	rows, err := tx.Query(ctx, cloneRelationSQL, newOwner)
	if err != nil {
		return unavailable(err)
	}
	var objects []cloneRelation
	for rows.Next() {
		var object cloneRelation
		if err := rows.Scan(&object.schema, &object.name, &object.kind, &object.owner, &object.ownerIsSuperuser); err != nil {
			rows.Close()
			return unavailable(err)
		}
		objects = append(objects, object)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return unavailable(err)
	}
	rows.Close()
	for _, object := range objects {
		if skipCloneTransferOwner(skipOwner, object.owner, object.ownerIsSuperuser) {
			continue
		}
		if len(object.kind) != 1 {
			return ErrUnavailable
		}
		sql, err := formatAlterRelationOwner(object.kind, object.schema, object.name, newOwner)
		if err != nil {
			return err
		}
		if err := c.alterCloneOwner(ctx, tx, object.owner, sql, memberships); err != nil {
			return err
		}
	}
	return nil
}

type cloneType struct {
	schema           string
	name             string
	owner            string
	ownerIsSuperuser bool
}

func (c PoolCatalog) transferCloneTypes(ctx context.Context, tx pgx.Tx, newOwner string, memberships *cloneMembershipManager, skipOwner func(string) bool) error {
	rows, err := tx.Query(ctx, cloneTypeSQL, newOwner)
	if err != nil {
		return unavailable(err)
	}
	var objects []cloneType
	for rows.Next() {
		var object cloneType
		if err := rows.Scan(&object.schema, &object.name, &object.owner, &object.ownerIsSuperuser); err != nil {
			rows.Close()
			return unavailable(err)
		}
		objects = append(objects, object)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return unavailable(err)
	}
	rows.Close()
	for _, object := range objects {
		if skipCloneTransferOwner(skipOwner, object.owner, object.ownerIsSuperuser) {
			continue
		}
		sql, err := formatAlterTypeOwner(object.schema, object.name, newOwner)
		if err != nil {
			return err
		}
		if err := c.alterCloneOwner(ctx, tx, object.owner, sql, memberships); err != nil {
			return err
		}
	}
	return nil
}

type cloneRoutine struct {
	schema           string
	name             string
	identityArgs     string
	kind             string
	owner            string
	ownerIsSuperuser bool
}

func (c PoolCatalog) transferCloneRoutines(ctx context.Context, tx pgx.Tx, newOwner string, memberships *cloneMembershipManager, skipOwner func(string) bool) error {
	rows, err := tx.Query(ctx, cloneProcSQL, newOwner)
	if err != nil {
		return unavailable(err)
	}
	var objects []cloneRoutine
	for rows.Next() {
		var object cloneRoutine
		if err := rows.Scan(
			&object.schema,
			&object.name,
			&object.identityArgs,
			&object.kind,
			&object.owner,
			&object.ownerIsSuperuser,
		); err != nil {
			rows.Close()
			return ErrUnavailable
		}
		objects = append(objects, object)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return unavailable(err)
	}
	rows.Close()
	for _, object := range objects {
		if skipCloneTransferOwner(skipOwner, object.owner, object.ownerIsSuperuser) {
			continue
		}
		if len(object.kind) != 1 {
			return ErrUnavailable
		}
		sql, err := formatAlterRoutineOwner(object.kind, object.schema, object.name, object.identityArgs, newOwner)
		if err != nil {
			return err
		}
		if err := c.alterCloneOwner(ctx, tx, object.owner, sql, memberships); err != nil {
			return err
		}
	}
	return nil
}

type cloneOther struct {
	kind             string
	identity         string
	owner            string
	ownerIsSuperuser bool
}

func (c PoolCatalog) transferCloneOthers(ctx context.Context, tx pgx.Tx, newOwner string, memberships *cloneMembershipManager, skipOwner func(string) bool) error {
	kinds := make([]string, 0, len(cloneOtherKindSQL))
	for kind := range cloneOtherKindSQL {
		kinds = append(kinds, kind)
	}
	rows, err := tx.Query(ctx, cloneOtherSQL, newOwner, kinds)
	if err != nil {
		return unavailable(err)
	}
	var objects []cloneOther
	for rows.Next() {
		var object cloneOther
		if err := rows.Scan(&object.kind, &object.identity, &object.owner, &object.ownerIsSuperuser); err != nil {
			rows.Close()
			return unavailable(err)
		}
		objects = append(objects, object)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return unavailable(err)
	}
	rows.Close()
	for _, object := range objects {
		if skipCloneTransferOwner(skipOwner, object.owner, object.ownerIsSuperuser) {
			continue
		}
		sql, err := formatAlterOtherOwner(object.kind, object.identity, newOwner)
		if err != nil {
			return err
		}
		if err := c.alterCloneOwner(ctx, tx, object.owner, sql, memberships); err != nil {
			return err
		}
	}
	return nil
}
