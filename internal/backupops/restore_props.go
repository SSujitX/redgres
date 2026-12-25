package backupops

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/jackc/pgx/v5"
)

// What a database has beside its content. Everything here is done as the project role
// or as the login of the restore, so that nothing from a backup gives more than they
// could give themselves.

const leftSetting = "SETTING"

var (
	settingName = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]*(\.[A-Za-z_][A-Za-z0-9_$]*)*$`)
	plainRight  = regexp.MustCompile(`^[A-Z]{1,20}$`)
	// listSettings hold names with commas between them. As one text they would become
	// one long name.
	listSettings = []string{"search_path", "temp_tablespaces", "local_preload_libraries"}
)

// settings gives the new database the settings of the one that p describes, those for
// single roles as well when all is set. It returns the ones that were refused. Those that
// are there already go: extensions such as postgis_topology set search_path when they
// are made, and code in the dump can do it too.
func (s *server) settings(ctx context.Context, t temporary, p *piece, owner string, all bool) (left []backupwork.Left, err error) {
	if err := do(ctx, s.admin, fmt.Sprintf("DELETE FROM pg_db_role_setting WHERE setdatabase = %d", t.OID)); err != nil {
		return nil, err
	}
	if p.live != 0 {
		// Exactly as they are, and without making SQL from them.
		_, err := s.admin.Exec(ctx, `INSERT INTO pg_db_role_setting (setdatabase, setrole, setconfig)
			SELECT $1, setrole, setconfig FROM pg_db_role_setting WHERE setdatabase = $2 AND (setrole = 0 OR $3)`, t.OID, p.live, all)
		done()
		return nil, withoutText(err)
	}
	for _, settings := range p.Settings {
		as, subject := owner, "DATABASE "+ident(t.Name)
		if settings.Role != "" {
			if !all {
				continue
			}
			as, subject = settings.Role, "ROLE "+ident(settings.Role)+" IN DATABASE "+ident(t.Name)
			if harmless, err := s.ours(ctx, as); err != nil {
				return left, err
			} else if !harmless {
				left = append(left, backupwork.Left{Kind: leftSetting, Name: plain("of " + as)})
				continue
			}
		}
		more, err := s.set(ctx, as, subject, settings.Values)
		if left = append(left, more...); err != nil {
			return left, err
		}
	}
	return left, nil
}

// set puts settings on a database or a role, each in the name of the role as, and
// returns those that this role may not set.
func (s *server) set(ctx context.Context, as, subject string, values []string) (left []backupwork.Left, err error) {
	for _, setting := range values {
		name, value, _ := strings.Cut(setting, "=")
		err := errors.New("not a setting")
		switch lower := strings.ToLower(name); {
		case !settingName.MatchString(name) || lower == "role" || lower == "session_authorization":
		case slices.Contains(listSettings, lower):
			err = together(ctx, s.admin, as, "SELECT set_config("+literal(lower)+", "+literal(value)+", true)", "ALTER "+subject+" SET "+lower+" FROM CURRENT")
		default:
			var parts []string
			for part := range strings.SplitSeq(name, ".") {
				parts = append(parts, ident(part))
			}
			err = together(ctx, s.admin, as, "ALTER "+subject+" SET "+strings.Join(parts, ".")+" = "+literal(value))
		}
		if ctx.Err() != nil {
			return left, ctx.Err()
		}
		if gone(err) {
			return left, err
		}
		if err != nil {
			left = append(left, backupwork.Left{Kind: leftSetting, Name: plain(name)})
		}
	}
	return left, nil
}

// roleExists tells for each grant whether there is somebody to give it to. Everybody
// has no name.
func roleExists(ctx context.Context, conn *pgx.Conn, name string) (there bool, err error) {
	if name == "" {
		return true, nil
	}
	err = conn.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_roles WHERE rolname = $1)`, name).Scan(&there)
	return there, withoutText(err)
}

func grantTo(right, on, to string, grantable bool) string {
	if to = ident(to); to == `""` {
		to = "PUBLIC"
	}
	sql := "GRANT " + right + " ON " + on + " TO " + to
	if grantable {
		sql += " WITH GRANT OPTION"
	}
	return sql
}

// rightsOnExtension gives the project what it had on the objects of an extension that
// the job made, and the login of the restore as well: the dump may need it. From a
// backup only the right to use a foreign data wrapper is taken, without which a
// foreign table cannot come back.
func rightsOnExtension(ctx context.Context, conn *pgx.Conn, a *attempt, p *piece, x backupwork.Extension) error {
	for _, g := range x.Grants {
		if p.live == 0 && g.Kind != "FOREIGN DATA WRAPPER" || !plainRight.MatchString(g.Right) {
			continue
		}
		// The name has to be one that this extension has here. Then it is no foreign text.
		var there bool
		if err := conn.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_depend m JOIN pg_extension e ON e.oid = m.refobjid
			WHERE m.refclassid = 'pg_extension'::regclass AND m.deptype = 'e' AND e.extname = $1 AND ($2::text, $3::text) IN (
			 SELECT 'FUNCTION', m.objid::regprocedure::text WHERE m.classid = 'pg_proc'::regclass
			 UNION ALL SELECT CASE relkind WHEN 'S' THEN 'SEQUENCE' ELSE 'TABLE' END, oid::regclass::text FROM pg_class WHERE m.classid = 'pg_class'::regclass AND oid = m.objid
			 UNION ALL SELECT 'TYPE', m.objid::regtype::text WHERE m.classid = 'pg_type'::regclass
			 UNION ALL SELECT 'FOREIGN DATA WRAPPER', quote_ident(fdwname) FROM pg_foreign_data_wrapper WHERE m.classid = 'pg_foreign_data_wrapper'::regclass AND oid = m.objid
			 UNION ALL SELECT 'SCHEMA', quote_ident(nspname) FROM pg_namespace WHERE m.classid = 'pg_namespace'::regclass AND oid = m.objid
			 UNION ALL SELECT 'LANGUAGE', quote_ident(lanname) FROM pg_language WHERE m.classid = 'pg_language'::regclass AND oid = m.objid))`,
			x.Name, g.Kind, g.Name).Scan(&there); err != nil {
			return withoutText(err)
		}
		if !there {
			continue
		}
		grants := []string{grantTo(g.Right, g.Kind+" "+g.Name, g.To, g.Grantable)}
		if g.To == p.Owner {
			grants = append(grants, grantTo(g.Right, g.Kind+" "+g.Name, a.Name, false))
		}
		if known, err := roleExists(ctx, conn, g.To); err != nil {
			return err
		} else if known {
			if err := do(ctx, conn, grants...); err != nil {
				return err
			}
		}
	}
	return nil
}

// defaultRights sets which rights the new objects of the project get. The login of the
// restore could not set them for somebody else.
func defaultRights(ctx context.Context, conn *pgx.Conn, p *piece) (left []backupwork.Left, err error) {
	for _, d := range p.Defaults {
		prefix := "ALTER DEFAULT PRIVILEGES "
		var statements []string
		if d.Schema == "" {
			// For all schemas PostgreSQL keeps the whole list, not what differs from the usual.
			statements = append(statements, prefix+"REVOKE ALL ON "+d.On+" FROM PUBLIC, "+ident(p.Owner))
		} else {
			prefix += "IN SCHEMA " + ident(d.Schema) + " "
		}
		for _, g := range d.Grants {
			known, err := roleExists(ctx, conn, g.To)
			if err != nil {
				return left, err
			}
			if !known {
				left = append(left, backupwork.Left{Kind: "DEFAULT ACL", Name: plain(d.On + " for " + g.To)})
				continue
			}
			statements = append(statements, prefix+grantTo(g.Right, d.On, g.To, g.Grantable))
		}
		if err := together(ctx, conn, p.Owner, statements...); err != nil {
			if ctx.Err() != nil {
				return left, ctx.Err()
			}
			if gone(err) {
				return left, err
			}
			left = append(left, backupwork.Left{Kind: "DEFAULT ACL", Name: plain(d.On + " in " + d.Schema)})
		}
	}
	return left, nil
}

// reachable tells the rights on a database that can be given from those of roles that
// do not exist any more.
func (s *server) reachable(ctx context.Context, grants []backupwork.Grant) (known []backupwork.Grant, gone []backupwork.Left, err error) {
	for _, g := range grants {
		there, err := roleExists(ctx, s.admin, g.To)
		if err != nil {
			return nil, nil, err
		}
		if there {
			known = append(known, g)
		} else {
			gone = append(gone, backupwork.Left{Kind: "ACL", Name: plain("DATABASE for " + g.To)})
		}
	}
	return known, gone, nil
}

// dress gives the new database what the other one had: settings, rights, comment and
// how many may connect. The mark of a template only comes with the name.
func (s *server) dress(ctx context.Context, t temporary, p *piece) (left []backupwork.Left, err error) {
	if left, err = s.settings(ctx, t, p, p.Owner, true); err != nil {
		return left, err
	}
	database := "DATABASE " + ident(t.Name)
	statements := []string{"REVOKE ALL ON " + database + " FROM PUBLIC, " + ident(p.Owner)}
	known, gone, err := s.reachable(ctx, p.Grants)
	if left = append(left, gone...); err != nil {
		return left, err
	}
	for _, g := range known {
		statements = append(statements, grantTo(g.Right, database, g.To, g.Grantable))
	}
	comment := "NULL"
	if p.Comment != "" {
		comment = literal(p.Comment)
	}
	statements = append(statements, "COMMENT ON "+database+" IS "+comment)
	if err := together(ctx, s.admin, p.Owner, statements...); err != nil {
		return left, err
	}
	return left, do(ctx, s.admin, fmt.Sprintf("ALTER %s CONNECTION LIMIT %d", database, max(p.ConnectionLimit, -1)))
}

// same says whether the database with this number has this name.
func (s *server) same(ctx context.Context, oid uint32, name string) (there bool, err error) {
	err = s.admin.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_database WHERE oid = $1 AND datname = $2)`, oid, name).Scan(&there)
	return there, withoutText(err)
}

// retire ends an attempt: nobody gets in any more, nothing of its login runs or waits,
// and the database can be entered by the superuser and dropped again. Whatever the
// dump did to them is undone. It can be called at any time and more than once.
func (s *server) retire(ctx context.Context, a *attempt) error {
	there, err := roleExists(ctx, s.admin, a.Name)
	if err != nil {
		return err
	}
	if there {
		if err := do(ctx, s.admin, "ALTER ROLE "+ident(a.Name)+" NOLOGIN"); err != nil {
			return err
		}
	}
	a.shut()
	if err := s.endSessions(ctx, a.temporary); err != nil {
		return err
	}
	var limit int
	err = s.admin.QueryRow(ctx, `SELECT datconnlimit FROM pg_database WHERE oid = $1 AND datname = $2`, a.OID, a.Name).Scan(&limit)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return withoutText(err)
	}
	// An interrupted DROP leaves a database that can only be dropped again.
	if err == nil && limit != -2 {
		database := "ALTER DATABASE " + ident(a.Name)
		if err := do(ctx, s.admin, database+" ALLOW_CONNECTIONS true", database+" IS_TEMPLATE false", database+" CONNECTION LIMIT 0",
			fmt.Sprintf("DELETE FROM pg_db_role_setting WHERE setdatabase = %d", a.OID)); err != nil {
			return err
		}
	}
	rows, _ := s.admin.Query(ctx, `SELECT gid, database FROM pg_prepared_xacts WHERE owner = $1 OR database = $1`, a.Name)
	waiting, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ ID, Database string }])
	if err != nil {
		return withoutText(err)
	}
	for _, w := range waiting {
		if err := s.in(ctx, w.Database, func(conn *pgx.Conn) error { return do(ctx, conn, "ROLLBACK PREPARED "+literal(w.ID)) }); err != nil {
			return err
		}
	}
	return nil
}

// endSessions ends what the login still does. To end pg_restore is not enough: its
// session goes on until its query is over.
func (s *server) endSessions(ctx context.Context, t temporary) error {
	return s.end(ctx, `usename = $1 OR datid = (SELECT oid FROM pg_database WHERE oid = $2 AND datname = $1)`, t.Name, t.OID)
}

// endOwn ends what a job that was killed still does. PostgreSQL goes on with a statement
// when nobody waits for its answer any more, and a database could appear, or get its new
// name, after the next start has looked.
func (s *server) endOwn(ctx context.Context) error {
	return s.end(ctx, `application_name = $1 AND usename IN ($2, $3)`, sessionName, postgresOSUser, adminRole)
}

// end ends the sessions for which a condition holds, and waits until they are gone.
func (s *server) end(ctx context.Context, condition string, args ...any) error {
	for deadline := time.Now().Add(30 * time.Second); ; {
		var left int
		err := s.admin.QueryRow(ctx, `SELECT count(pg_terminate_backend(pid, 5000)) FROM pg_stat_activity WHERE pid <> pg_backend_pid() AND (`+condition+`)`, args...).Scan(&left)
		if err != nil {
			return withoutText(err)
		}
		if left == 0 {
			done()
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("the sessions of the restore did not end")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// away removes an attempt and everything it left, wherever that is.
func (s *server) away(ctx context.Context, a *attempt) error {
	if !strings.HasPrefix(a.Name, backupwork.RestoreDatabasePrefix) {
		return fmt.Errorf("%q is not something that a restore made", a.Name)
	}
	if err := s.retire(ctx, a); err != nil {
		return fmt.Errorf("end the login of the restore: %w", err)
	}
	if err := s.drop(ctx, a.OID, a.Name); err != nil {
		return fmt.Errorf("remove the database of the restore: %w", err)
	}
	if err := s.dropLogin(ctx, a.Name); err != nil {
		return fmt.Errorf("remove the login of the restore: %w", err)
	}
	return nil
}

const cleanTime = 10 * time.Minute

// drop is the only place that deletes a database. The caller has written down both the
// number and the name, and it goes only when both are the same as then.
func (s *server) drop(ctx context.Context, oid uint32, name string) error {
	there, err := s.same(ctx, oid, name)
	if err != nil || !there {
		return err
	}
	var marked bool
	if err := s.admin.QueryRow(ctx, `SELECT datistemplate AND datconnlimit <> -2 FROM pg_database WHERE oid = $1`, oid).Scan(&marked); err != nil {
		return withoutText(err)
	}
	if marked {
		if err := do(ctx, s.admin, "ALTER DATABASE "+ident(name)+" IS_TEMPLATE false"); err != nil {
			return err
		}
	}
	return do(ctx, s.admin, "DROP DATABASE "+ident(name)+" WITH (FORCE)")
}

// dropLogin removes a login of the job, with what it may have left in databases that
// everybody can enter.
func (s *server) dropLogin(ctx context.Context, name string) error {
	there, err := roleExists(ctx, s.admin, name)
	if err != nil || !there {
		return err
	}
	if err := s.dropOwned(ctx, name); err != nil {
		return err
	}
	return do(ctx, s.admin, "DROP ROLE "+ident(name))
}

// dropOwned removes what belongs to a role, wherever that is, and its rights. Whole
// databases stay.
func (s *server) dropOwned(ctx context.Context, name string) error {
	rows, _ := s.admin.Query(ctx, `SELECT DISTINCT d.datname FROM pg_shdepend s JOIN pg_database d ON d.oid = s.dbid
		WHERE s.refclassid = 'pg_authid'::regclass AND s.refobjid = (SELECT oid FROM pg_roles WHERE rolname = $1)`, name)
	databases, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return withoutText(err)
	}
	for _, database := range databases {
		if err := s.in(ctx, database, func(conn *pgx.Conn) error { return do(ctx, conn, "DROP OWNED BY "+ident(name)) }); err != nil {
			return err
		}
	}
	return do(ctx, s.admin, "DROP OWNED BY "+ident(name))
}
