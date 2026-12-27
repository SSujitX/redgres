package backupops

import (
	"bytes"
	"cmp"
	"context"
	"encoding/csv"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/hoststats"
	"github.com/SSujitX/redgres/internal/secrets"
)

const (
	vaultDatabase = "database_console_vault"
	// vaultKeyFile belongs to root. The settings name it too, but the application
	// user can edit those.
	vaultKeyFile = "/etc/redgres/secrets/legacy-vault-secret"

	// The kinds of backupwork.Saved.
	savedPostgres = "postgres"
	savedRedis    = "redis"

	// maxDescribed is what one database may take in the inventory without the names of
	// its tables. All of them share the room that a reader allows.
	maxDescribed = 1 << 20
)

// describer is a source that has something to say in the inventory. It is asked
// after everything was captured.
type describer interface {
	describe(in *backupwork.Inventory) error
}

// rightsOf is SQL for the rights in an access list, without roles that do not exist
// any more.
func rightsOf(acl string) string {
	return `(SELECT COALESCE(json_agg(json_build_object('to', COALESCE(r.rolname, ''), 'right', g.priv, 'grantable', g.again) ORDER BY g.grantee, g.priv), '[]')
  FROM (SELECT grantee, privilege_type AS priv, bool_or(is_grantable) AS again FROM aclexplode(` + acl + `) GROUP BY 1, 2) g
  LEFT JOIN pg_roles r ON r.oid = g.grantee WHERE g.grantee = 0 OR r.oid IS NOT NULL)`
}

// databaseSQL describes the database of the session, in the form of
// backupwork.Database. It runs as the superuser in a database of a project, so it
// touches nothing but the catalog. The owner decides how long settings, comment and
// default rights are: what is longer than a reader takes is only named.
var databaseSQL = `SELECT json_build_object(
 'owner', pg_get_userbyid(d.datdba), 'encoding', pg_encoding_to_char(d.encoding),
 'provider', CASE d.datlocprovider WHEN 'c' THEN 'libc' WHEN 'i' THEN 'icu' WHEN 'b' THEN 'builtin' END,
 'collate', d.datcollate, 'ctype', d.datctype, 'locale', d.datlocale, 'icu_rules', d.daticurules,
 'connection_limit', d.datconnlimit, 'template', d.datistemplate,
 'comment', CASE WHEN octet_length(p.comment) <= 8192 THEN p.comment END,
 'settings', CASE WHEN octet_length(p.settings::text) <= 49152 THEN p.settings ELSE '[]' END,
 'grants', ` + rightsOf(`COALESCE(d.datacl, acldefault('d', d.datdba))`) + `,
 'defaults', CASE WHEN octet_length(p.defaults::text) <= 1048576 THEN p.defaults ELSE '[]' END,
 'extensions', (SELECT COALESCE(json_agg(json_build_object('name', e.extname, 'schema', n.nspname, 'version', e.extversion,
    'trusted', COALESCE(v.trusted, false), 'grants', ` + extensionRights + `) ORDER BY e.oid), '[]')
   FROM pg_extension e JOIN pg_namespace n ON n.oid = e.extnamespace
   LEFT JOIN (SELECT name, bool_or(trusted) AS trusted FROM pg_available_extension_versions GROUP BY 1) v ON v.name = e.extname
   WHERE e.extname <> 'plpgsql'),
 'too_long', array_remove(ARRAY[CASE WHEN octet_length(p.comment) > 8192 THEN 'comment' END,
    CASE WHEN octet_length(p.settings::text) > 49152 THEN 'settings' END,
    CASE WHEN octet_length(p.defaults::text) > 1048576 THEN 'default rights' END], NULL))
FROM pg_database d CROSS JOIN LATERAL (SELECT
 shobj_description(d.oid, 'pg_database') AS comment,
 (SELECT COALESCE(json_agg(json_build_object('role', CASE WHEN s.setrole <> 0 THEN pg_get_userbyid(s.setrole) END, 'values', s.setconfig) ORDER BY s.setrole), '[]')
  FROM pg_db_role_setting s WHERE s.setdatabase = d.oid) AS settings,
 (SELECT COALESCE(json_agg(json_build_object('schema', n.nspname, 'on', CASE a.defaclobjtype WHEN 'r' THEN 'TABLES' WHEN 'S' THEN 'SEQUENCES'
     WHEN 'f' THEN 'FUNCTIONS' WHEN 'T' THEN 'TYPES' WHEN 'n' THEN 'SCHEMAS' WHEN 'L' THEN 'LARGE OBJECTS' END, 'grants', ` + rightsOf(`a.defaclacl`) + `) ORDER BY a.oid), '[]')
  FROM pg_default_acl a LEFT JOIN pg_namespace n ON n.oid = a.defaclnamespace WHERE a.defaclrole = d.datdba) AS defaults) p
WHERE d.datname = current_database();`

// extensionRights is SQL for the rights on objects of the extension e that differ
// from what it gives itself.
const extensionRights = `(SELECT COALESCE(json_agg(json_build_object('kind', o.kind, 'name', o.name, 'to', COALESCE(r.rolname, ''), 'right', g.priv, 'grantable', g.again) ORDER BY o.kind, o.name, r.rolname, g.priv), '[]')
  FROM pg_depend m CROSS JOIN LATERAL (
   SELECT 'FUNCTION' AS kind, m.objid::regprocedure::text AS name, proacl AS acl, acldefault('f', proowner) AS usual, proowner AS owner
    FROM pg_proc WHERE m.classid = 'pg_proc'::regclass AND oid = m.objid AND prokind <> 'p'
   UNION ALL SELECT CASE relkind WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END, m.objid::regclass::text, relacl, acldefault(CASE relkind WHEN 'S' THEN 's' ELSE 'r' END::"char", relowner), relowner
    FROM pg_class WHERE m.classid = 'pg_class'::regclass AND oid = m.objid AND relkind IN ('r', 'v', 'm', 'p', 'f', 'S')
   UNION ALL SELECT 'FOREIGN DATA WRAPPER', quote_ident(fdwname), fdwacl, acldefault('F', fdwowner), fdwowner
    FROM pg_foreign_data_wrapper WHERE m.classid = 'pg_foreign_data_wrapper'::regclass AND oid = m.objid
   UNION ALL SELECT 'TYPE', m.objid::regtype::text, typacl, acldefault('T', typowner), typowner
    FROM pg_type WHERE m.classid = 'pg_type'::regclass AND oid = m.objid
   UNION ALL SELECT 'SCHEMA', quote_ident(nspname), nspacl, acldefault('n', nspowner), nspowner
    FROM pg_namespace WHERE m.classid = 'pg_namespace'::regclass AND oid = m.objid
   UNION ALL SELECT 'LANGUAGE', quote_ident(lanname), lanacl, acldefault('l', lanowner), lanowner
    FROM pg_language WHERE m.classid = 'pg_language'::regclass AND oid = m.objid) o
  CROSS JOIN LATERAL (SELECT grantee, privilege_type AS priv, bool_or(is_grantable) AS again FROM aclexplode(o.acl) GROUP BY 1, 2) g
  LEFT JOIN pg_init_privs i ON i.classoid = m.classid AND i.objoid = m.objid AND i.objsubid = 0
  LEFT JOIN pg_roles r ON r.oid = g.grantee
  WHERE m.refclassid = 'pg_extension'::regclass AND m.refobjid = e.oid AND m.deptype = 'e'
   AND g.grantee <> o.owner AND (g.grantee = 0 OR r.oid IS NOT NULL)
   AND NOT EXISTS (SELECT FROM aclexplode(COALESCE(i.initprivs, o.usual)) b WHERE (b.grantee, b.privilege_type, b.is_grantable) = (g.grantee, g.priv, g.again)))`

// rolesSQL lists the roles that redgres_admin belongs to and that can do nothing
// beyond signing in, in the form of backupwork.Role, and the names of all others that
// somebody made. A password that is not kept as SCRAM is left out.
const rolesSQL = `WITH role AS (
 SELECT a.*, NOT (a.rolsuper OR a.rolcreatedb OR a.rolcreaterole OR a.rolreplication OR a.rolbypassrls)
   AND COALESCE((SELECT pg_has_role(r.oid, a.oid, 'MEMBER') FROM pg_roles r WHERE r.rolname = 'redgres_admin'), false) AS ours
 FROM pg_authid a WHERE a.oid <> 10 AND a.rolname <> 'redgres_admin' AND a.rolname !~ '^(pg_|redgres_restore_[0-9a-f]{8}$)')
SELECT json_build_object(
 'roles', (SELECT COALESCE(json_agg(json_build_object('name', o.rolname, 'login', o.rolcanlogin, 'inherit', o.rolinherit, 'connection_limit', o.rolconnlimit,
   'verifier', CASE WHEN o.rolpassword LIKE 'SCRAM-SHA-256$%' AND octet_length(o.rolpassword) <= 1024 THEN o.rolpassword END,
   'valid_until', CASE WHEN o.rolvaliduntil <> 'infinity' THEN
     to_char(LEAST(GREATEST(o.rolvaliduntil, to_timestamp(0)), '9999-01-01 00:00+00') AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') END,
   'comment', (SELECT c FROM shobj_description(o.oid, 'pg_authid') c WHERE octet_length(c) <= 8192),
   'settings', (SELECT s.setconfig FROM pg_db_role_setting s WHERE s.setdatabase = 0 AND s.setrole = o.oid AND octet_length(s.setconfig::text) <= 49152),
   'member_of', (SELECT json_agg(json_build_object('role', g.rolname, 'inherit', m.keeps, 'set', m.becomes) ORDER BY g.oid)
     FROM (SELECT roleid, bool_or(inherit_option) AS keeps, bool_or(set_option) AS becomes FROM pg_auth_members WHERE member = o.oid GROUP BY 1) m
     JOIN role g ON g.oid = m.roleid AND g.ours)) ORDER BY o.oid), '[]') FROM role o WHERE o.ours),
 'outside', (SELECT COALESCE(json_agg(rolname ORDER BY oid), '[]') FROM role WHERE NOT ours));`

// madeByHand are the databases that somebody made without Redgres. The vault is
// Redgres itself, and the postgres database of a new cluster has nothing in it.
func (p *postgresSource) madeByHand() (list []backupwork.Outside) {
	for _, database := range slices.Concat(p.cluster.Skipped, p.cluster.Databases) {
		if !database.Shared && database.Name != vaultDatabase && (database.Name != "postgres" || p.dumped[database.Name].rowCounts != "") {
			list = append(list, backupwork.Outside{Kind: "database", Name: database.Name})
		}
	}
	return list
}

// describeDatabase asks the open session of a dump about its database. The answer is
// from the same snapshot as the dump.
func (p *postgresSource) describeDatabase(session *psqlSession, target clusterDatabase, file, counts string) error {
	answer, err := session.query(databaseSQL)
	if err != nil {
		return err
	}
	var found struct {
		backupwork.Database
		TooLong []string `json:"too_long"`
	}
	if err := json.Unmarshal([]byte(answer), &found); err != nil {
		return errors.New("unexpected answer")
	}
	if found.Tables, err = tableCounts(counts); err != nil {
		return err
	}
	found.Name, found.File, found.Bytes = target.Name, file, target.Bytes
	for _, what := range found.TooLong {
		p.logf("the %s of %q are too long and not in the inventory", what, target.Name)
	}
	p.databases = append(p.databases, found.Database)
	return nil
}

// describeRoles asks for all roles, after the last dump.
func (p *postgresSource) describeRoles(ctx context.Context) error {
	answer, err := p.query(ctx, postgresSocketDir, p.adminDB, rolesSQL)
	if err != nil {
		return err
	}
	var found struct {
		Roles   []backupwork.Role `json:"roles"`
		Outside []string          `json:"outside"`
	}
	if err := json.Unmarshal([]byte(answer), &found); err != nil {
		return errors.New("unexpected answer")
	}
	p.roles = found.Roles
	for _, name := range found.Outside {
		p.outside = append(p.outside, backupwork.Outside{Kind: "role", Name: name})
	}
	return nil
}

// readVault reads the saved passwords, encrypted as they are. redgres_admin owns
// these tables and could make something else of them. COPY takes a table only, and
// calls nothing that a role other than the superuser can make.
func (p *postgresSource) readVault(session *psqlSession) error {
	for _, table := range []struct{ kind, name, column string }{
		{savedPostgres, "project_credentials", "role_name"},
		{savedRedis, "redis_credentials", "username"},
	} {
		// The second one is missing in a vault from before 1.4.
		there, err := session.query(`SELECT count(*) FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public' AND c.relname = '` + table.name + `' AND c.relkind = 'r';`)
		if err != nil {
			return err
		}
		if strings.TrimSpace(there) != "1" {
			continue
		}
		answer, err := session.query(`COPY public.` + table.name + ` (` + table.column + `, encrypted_password) TO STDOUT (FORMAT csv);`)
		if err != nil {
			return err
		}
		rows, err := csv.NewReader(strings.NewReader(answer)).ReadAll()
		if err != nil {
			return errors.New("unexpected answer")
		}
		for _, row := range rows {
			if len(row) == 2 {
				p.vault = append(p.vault, backupwork.Saved{Kind: table.kind, Name: row[0], Password: row[1]})
			}
		}
	}
	return nil
}

func (p *postgresSource) describe(in *backupwork.Inventory) error {
	if p.rolesErr != nil {
		return fmt.Errorf("read the roles: %w", p.rolesErr)
	}
	in.PostgreSQL = p.cluster.Version
	in.Databases, in.Roles = p.databases, p.roles
	in.Outside = slices.Concat(in.Outside, p.madeByHand(), p.outside)
	in.Vault = append(in.Vault, p.vault...)
	key, err := vaultFingerprint(p.vaultKey)
	if err != nil {
		p.logf("the key of the saved passwords cannot be read: %v", err)
	}
	in.VaultKey = key
	return nil
}

// vaultFingerprint is empty on an installation without the key.
func vaultFingerprint(path string) (string, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|openNoFollow, 0)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || ownerOf(info) != os.Geteuid() || filepath.Separator == '/' && info.Mode().Perm()&0o077 != 0 {
		return "", errors.New("it must be a regular file that only root can read")
	}
	raw, err := io.ReadAll(io.LimitReader(file, 4097))
	secret := strings.TrimRight(string(raw), "\r\n") // as the console reads it
	if err != nil || secret == "" || len(raw) > 4096 {
		return "", errors.Join(err, errors.New("it is empty or too long"))
	}
	return secrets.VaultKeyFingerprint(secrets.DeriveVaultKey(secret)), nil
}

func (r *redisSource) describe(in *backupwork.Inventory) error {
	in.Redis = r.version
	in.RedisData = backupwork.RedisData{Keys: r.snapshot.MaxKeys, Users: len(r.users()), UsedBytes: r.memory}
	return nil
}

// users are the names of all ACL users except default.
func (r *redisSource) users() []string {
	var names []string
	for _, rule := range r.snapshot.ACL {
		if fields := strings.Fields(rule); len(fields) > 1 && fields[1] != "default" {
			names = append(names, fields[1])
		}
	}
	return names
}

// tableCounts reads the answer of rowCountSQL: in each line the quoted name of a
// table with its schema, and its rows. A name can hold any letter, also a new line.
// What is not UTF-8 in a name becomes what JSON makes of it.
func tableCounts(answer string) (map[string]int64, error) {
	counts, unexpected := map[string]int64{}, errors.New("unexpected answer about the rows of the tables")
	for rest := answer; rest != ""; {
		schema := quotedLength(rest)
		if schema == 0 || !strings.HasPrefix(rest[schema:], ".") {
			return nil, unexpected
		}
		table := quotedLength(rest[schema+1:])
		name := schema + 1 + table
		if table == 0 || !strings.HasPrefix(rest[name:], "|") {
			return nil, unexpected
		}
		number, after, ok := strings.Cut(rest[name+1:], "\n")
		rows, err := strconv.ParseInt(number, 10, 64)
		if !ok || err != nil {
			return nil, unexpected
		}
		counts[strings.ToValidUTF8(rest[:name], "\uFFFD")] = rows
		rest = after
	}
	return counts, nil
}

// quotedLength is how long the name is with which text begins, as quote_ident
// writes it.
func quotedLength(text string) int {
	if !strings.HasPrefix(text, `"`) {
		return len(text) - len(strings.TrimLeft(text, "abcdefghijklmnopqrstuvwxyz0123456789_"))
	}
	for i := 1; i < len(text); i++ {
		if text[i] != '"' {
			continue
		}
		if i++; i == len(text) || text[i] != '"' {
			return i
		}
	}
	return 0
}

// inventory is the content of backupwork.InventoryName for a set that is complete.
func (r *runner) inventory(set *backupSet) (*backupwork.Inventory, error) {
	in := backupwork.Inventory{
		Kind: backupwork.InventoryKind, Version: 1, MadeAt: set.manifest.CompletedAt, By: r.by, Redgres: r.version,
		Databases: []backupwork.Database{}, Roles: []backupwork.Role{}, Vault: []backupwork.Saved{},
		Outside: []backupwork.Outside{}, Missing: []backupwork.Forgotten{},
	}
	in.System, in.Server = hoststats.Names()
	in.Without = set.without
	var redisUsers []string
	for _, src := range r.sources {
		if set.isWithout(src.part()) {
			continue
		}
		if d, ok := src.(describer); ok {
			if err := d.describe(&in); err != nil {
				return nil, err
			}
		}
		if redis, ok := src.(*redisSource); ok {
			redisUsers = redis.users()
		}
	}
	for _, database := range set.failed {
		in.Missing = append(in.Missing, backupwork.Forgotten{Name: database.name, Reason: database.reason})
	}
	soundInventory(&in, redisUsers, r.logf)
	raw, err := json.Marshal(in)
	if err == nil {
		_, err = backupwork.ReadInventory(bytes.NewReader(raw))
	}
	return &in, err
}

// soundInventory leaves out what a reader would refuse. One project, or one row of
// the vault, must not take the inventory away from all others.
func soundInventory(in *backupwork.Inventory, redisUsers []string, logf func(string, ...any)) {
	const notDescribed = "the %s %q cannot be described and is named as made without Redgres"
	outside := func(kind, name string) {
		logf(notDescribed, kind, name)
		in.Outside = append(in.Outside, backupwork.Outside{Kind: kind, Name: name})
	}
	alone := func(role backupwork.Role) backupwork.Role {
		role.MemberOf = nil
		return role
	}
	roles := map[string]backupwork.Role{}
	in.Roles = slices.DeleteFunc(in.Roles, func(role backupwork.Role) bool {
		if !readable(backupwork.Inventory{Roles: []backupwork.Role{alone(role)}}) {
			outside("role", role.Name)
			return true
		}
		roles[role.Name] = alone(role)
		return false
	})
	for i := range in.Roles {
		in.Roles[i].MemberOf = slices.DeleteFunc(in.Roles[i].MemberOf, func(m backupwork.Member) bool { return roles[m.Role].Name == "" })
	}
	const withoutTables = "the inventory would be too large, so the tables of %q are not in it"
	var databases []backupwork.Database
	for _, database := range in.Databases {
		owner, owned := roles[database.Owner]
		if !owned || !describable(&database, owner, logf) {
			outside("database", database.Name)
			continue
		}
		if !readable(backupwork.Inventory{Roles: []backupwork.Role{owner}, Databases: []backupwork.Database{database}}) {
			logf(withoutTables, database.Name)
			database.Tables = nil
		}
		databases = append(databases, database)
	}
	in.Databases = append(in.Databases[:0], databases...)
	in.Vault = slices.DeleteFunc(in.Vault, func(saved backupwork.Saved) bool {
		wanted := saved.Kind == savedPostgres && roles[saved.Name].Name != "" || saved.Kind == savedRedis && slices.Contains(redisUsers, saved.Name)
		if wanted && !readable(backupwork.Inventory{Vault: []backupwork.Saved{saved}}) {
			logf("the saved password of %q is not one and left out", saved.Name)
			return true
		}
		return !wanted
	})
	if readable(*in) {
		return
	}
	// Only the sum is too large now. The names of the tables are most of it.
	for _, name := range shrink(in, func(database *backupwork.Database) bool { database.Tables = nil; return true }) {
		logf(withoutTables, name)
	}
	if readable(*in) {
		return
	}
	for _, name := range shrink(in, func(*backupwork.Database) bool { return false }) {
		logf(notDescribed, "database", name)
	}
}

// describable reports whether a reader takes the database, apart from its tables. A
// project can make any number of rights, so they go when they take too much.
func describable(database *backupwork.Database, owner backupwork.Role, logf func(string, ...any)) bool {
	small := func() bool {
		slim := *database
		slim.Tables = nil
		return jsonSize(slim) <= maxDescribed && readable(backupwork.Inventory{Roles: []backupwork.Role{owner}, Databases: []backupwork.Database{slim}})
	}
	if small() {
		return true
	}
	for i := range database.Extensions {
		database.Extensions[i].Grants = nil
	}
	if small() {
		logf("the rights on extensions in %q are too many and not in the inventory", database.Name)
		return true
	}
	database.Defaults = nil
	if small() {
		logf("the rights on extensions and the default rights in %q are too many and not in the inventory", database.Name)
		return true
	}
	return false
}

// shrink applies change to as few databases as it takes until the inventory can be
// read, the largest first, and returns their names. One for which change returns false
// is only named as outside.
func shrink(in *backupwork.Inventory, change func(*backupwork.Database) bool) []string {
	all, outside := in.Databases, slices.Clip(in.Outside)
	sizes, names := map[string]int{}, []string{}
	for _, database := range all {
		sizes[database.Name] = jsonSize(database)
		names = append(names, database.Name)
	}
	slices.SortStableFunc(names, func(a, b string) int { return cmp.Compare(sizes[b], sizes[a]) })
	enough := func(n int) bool {
		in.Databases, in.Outside = []backupwork.Database{}, outside
		for _, database := range all {
			if !slices.Contains(names[:n], database.Name) || change(&database) {
				in.Databases = append(in.Databases, database)
			} else {
				in.Outside = append(in.Outside, backupwork.Outside{Kind: "database", Name: database.Name})
			}
		}
		return readable(*in)
	}
	n := sort.Search(len(names), enough)
	enough(n)
	return names[:n]
}

func jsonSize(value any) int {
	raw, _ := json.Marshal(value)
	return len(raw)
}

func readable(in backupwork.Inventory) bool {
	in.Kind, in.Version = backupwork.InventoryKind, 1
	raw, err := json.Marshal(in)
	if err != nil {
		return false
	}
	_, err = backupwork.ReadInventory(bytes.NewReader(raw))
	return err == nil
}
