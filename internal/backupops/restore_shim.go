package backupops

const (
	vaultKeyFile  = "/etc/redgres/secrets/legacy-vault-secret"
	savedPostgres = "postgres"
)

func rightsOf(acl string) string {
	return `(SELECT COALESCE(json_agg(json_build_object('to', COALESCE(r.rolname, ''), 'right', g.priv, 'grantable', g.again) ORDER BY g.grantee, g.priv), '[]')
  FROM (SELECT grantee, privilege_type AS priv, bool_or(is_grantable) AS again FROM aclexplode(` + acl + `) GROUP BY 1, 2) g
  LEFT JOIN pg_roles r ON r.oid = g.grantee WHERE g.grantee = 0 OR r.oid IS NOT NULL)`
}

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

const extensionRights = `(SELECT COALESCE(json_agg(json_build_object('kind', o.kind, 'name', o.name, 'to', COALESCE(r.rolname, ''), 'right', g.priv, 'grantable', g.again)), '[]')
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
