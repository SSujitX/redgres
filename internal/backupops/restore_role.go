package backupops

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
)

// roleMark begins the comment of a role that a restore made. The console knows roles
// of Redgres by its first word, and what follows proves which restore it was.
const roleMark = "redgres restore "

// madeRole is a role that a restore makes for a deleted database. It is written down
// first, and removed when the database does not come back after all.
type madeRole struct {
	Name    string `json:"name"`
	Mark    string `json:"mark"`
	Comment string `json:"comment,omitempty"` // the one it had, for the end
	// Login says that it can sign in, but not before its database is back: its
	// application is waiting for that, and would leave things in other databases.
	Login bool `json:"login,omitempty"`
}

// ours says whether redgres_admin belongs to a role and the role, with all that it is
// a member of, can do nothing beyond its own things. False when there is none.
func (s *server) ours(ctx context.Context, role string) (yes bool, err error) {
	err = s.admin.QueryRow(ctx, `WITH RECURSIVE up (oid) AS (SELECT oid FROM pg_roles WHERE rolname = $1
		 UNION SELECT m.roleid FROM pg_auth_members m JOIN up ON up.oid = m.member)
		SELECT COALESCE(bool_and(NOT (r.rolsuper OR r.rolcreatedb OR r.rolcreaterole OR r.rolreplication OR r.rolbypassrls) AND r.rolname !~ '^pg_' AND r.rolname <> $2
		 AND (r.rolname <> $1 OR pg_has_role((SELECT oid FROM pg_roles WHERE rolname = $2), r.oid, 'MEMBER'))), false)
		FROM up JOIN pg_roles r USING (oid)`, role, adminRole).Scan(&yes)
	return yes, withoutText(err)
}

// bringRole makes the role of a deleted database as the backup describes it. That is
// done as redgres_admin, which can give nobody more than the console can.
//
// The saved password comes back when this server can read it. Otherwise the role gets
// a new one: the console could never show the old one again.
func (s *server) bringRole(ctx context.Context, in *backupwork.Inventory, made madeRole, vaultKey string) (newPassword bool, left []backupwork.Left, err error) {
	i := slices.IndexFunc(in.Roles, func(r backupwork.Role) bool { return r.Name == made.Name })
	if i < 0 {
		return false, nil, failedf(backupwork.FailedDamaged, "the inventory does not describe %q", made.Name)
	}
	role := in.Roles[i]
	saved := ""
	for _, row := range in.Vault {
		if row.Kind == savedPostgres && row.Name == role.Name {
			saved = row.Password
		}
	}
	known, err := secrets.Decrypt(vaultKey, saved)
	if role.Login && err == nil && role.Verifier == "" { // it was not kept as SCRAM
		if role.Verifier, err = postgresadmin.PasswordVerifier(string(known)); err != nil {
			return false, nil, err
		}
	}
	if role.Login && (saved != "" && err != nil || saved == "" && role.Verifier == "") {
		password, err := postgresadmin.GeneratePassword()
		if err != nil {
			return false, nil, err
		}
		if saved, err = secrets.Encrypt(vaultKey, []byte(password)); err != nil {
			return false, nil, fmt.Errorf("key of the saved passwords: %w", err)
		}
		if role.Verifier, err = postgresadmin.PasswordVerifier(password); err != nil {
			return false, nil, err
		}
		newPassword = true
	}
	name := ident(role.Name)
	at := role
	at.Login = role.Login && !made.Login
	if err := together(ctx, s.admin, adminRole,
		createRole(at),
		"COMMENT ON ROLE "+name+" IS "+literal(made.Mark),
		"GRANT "+name+" TO "+ident(adminRole)+" WITH INHERIT TRUE, SET TRUE"); err != nil {
		return false, nil, fmt.Errorf("make the role: %w", err)
	}
	if role.Login && saved != "" {
		if err := s.asAdminRole(ctx, vaultDatabase, func(conn *pgx.Conn) error {
			_, err := conn.Exec(ctx, `INSERT INTO public.project_credentials (role_name, encrypted_password, updated_at) VALUES ($1, $2, now())
				ON CONFLICT (role_name) DO UPDATE SET encrypted_password = EXCLUDED.encrypted_password, updated_at = now()`, role.Name, saved)
			done()
			return withoutText(err)
		}); err != nil {
			return false, nil, fmt.Errorf("save the password: %w", err)
		}
	}
	left, err = s.set(ctx, role.Name, "ROLE "+name, role.Settings)
	return newPassword, left, err
}

func createRole(role backupwork.Role) string {
	yes := func(set bool, word string) string {
		if set {
			return " " + word
		}
		return " NO" + word
	}
	sql := "CREATE ROLE " + ident(role.Name) + yes(role.Login, "LOGIN") + yes(role.Inherit, "INHERIT") +
		fmt.Sprintf(" NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS CONNECTION LIMIT %d", max(role.ConnectionLimit, -1))
	if role.Verifier != "" {
		sql += " PASSWORD " + literal(role.Verifier)
	}
	if !role.ValidUntil.IsZero() {
		sql += " VALID UNTIL " + literal(role.ValidUntil.UTC().Format(time.RFC3339))
	}
	return sql
}

// joinGroups makes a role that came back a member again, but only of roles that belong
// to Redgres.
func (s *server) joinGroups(ctx context.Context, role backupwork.Role, allowed bool) (left []backupwork.Left, err error) {
	for _, m := range role.MemberOf {
		yes := allowed
		if yes {
			if yes, err = s.ours(ctx, m.Role); err != nil {
				return left, err
			}
		}
		if yes {
			err := together(ctx, s.admin, adminRole, fmt.Sprintf("GRANT %s TO %s WITH INHERIT %t, SET %t", ident(m.Role), ident(role.Name), m.Inherit, m.Set))
			if ctx.Err() != nil {
				return left, ctx.Err()
			}
			if gone(err) {
				return left, err
			}
			yes = err == nil
		}
		if !yes {
			left = append(left, backupwork.Left{Kind: "MEMBERSHIP", Name: plain(m.Role)})
		}
	}
	return left, nil
}

// freeRole lets a role that came back work as before. The mark goes last, so that this
// happens once, and not again after the owner changed the role.
func (s *server) freeRole(ctx context.Context, made madeRole) error {
	marked, _, err := s.madeHere(ctx, made)
	if err != nil || !marked {
		return err
	}
	name := ident(made.Name)
	if made.Login {
		if err := do(ctx, s.admin, "ALTER ROLE "+name+" LOGIN"); err != nil {
			return err
		}
	}
	if made.Comment == "" {
		return nil
	}
	return together(ctx, s.admin, adminRole, "COMMENT ON ROLE "+name+" IS "+literal(made.Comment))
}

// madeHere says whether there is a role with the mark of this restore, and whether it
// owns a database.
func (s *server) madeHere(ctx context.Context, made madeRole) (marked, owns bool, err error) {
	if !strings.HasPrefix(made.Mark, roleMark) {
		return false, false, errors.New("this is not the mark of a restore")
	}
	err = s.admin.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_database WHERE datdba = r.oid) FROM pg_roles r WHERE rolname = $1 AND shobj_description(oid, 'pg_authid') = $2`,
		made.Name, made.Mark).Scan(&owns)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, false, nil
	}
	return err == nil, owns, withoutText(err)
}

// removeRole takes back a role that a restore made, with what it may have left in the
// databases that everybody can enter. The mark proves that it is that one. The saved
// password goes first: without the role nothing would show where it came from.
func (s *server) removeRole(ctx context.Context, made madeRole) error {
	marked, owns, err := s.madeHere(ctx, made)
	if err != nil || !marked {
		return err
	}
	if owns { // somebody gave it one meanwhile, so it is in use
		return s.freeRole(ctx, made)
	}
	if err := do(ctx, s.admin, "ALTER ROLE "+ident(made.Name)+" NOLOGIN"); err != nil {
		return err
	}
	if err := s.end(ctx, `usename = $1`, made.Name); err != nil {
		return err
	}
	if err := s.dropOwned(ctx, made.Name); err != nil {
		return err
	}
	if err := s.asAdminRole(ctx, vaultDatabase, func(conn *pgx.Conn) error {
		_, err := conn.Exec(ctx, `DELETE FROM public.project_credentials WHERE role_name = $1`, made.Name)
		done()
		return withoutText(err)
	}); err != nil {
		return fmt.Errorf("remove the saved password: %w", err)
	}
	return do(ctx, s.admin, "DROP ROLE "+ident(made.Name))
}
