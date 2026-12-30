package integration

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/database"
	"github.com/SSujitX/redgres/internal/operations"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/migrations"
	"github.com/jackc/pgx/v5"
)

// livePG is one disposable administrative service plus a superuser connection
// for assertions the service itself must not be trusted to make.
type livePG struct {
	svc   *postgresadmin.Service
	super *pgx.Conn
	host  string
	port  string
	admin string
	pass  string
	cfg   config.Config
}

func liveSuffix(t *testing.T) string {
	t.Helper()
	raw := make([]byte, 5)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(raw)
}

// openLiveAdmin opens the service as the superuser, or as a role with exactly
// the attributes the installer gives redgres_admin.
func openLiveAdmin(t *testing.T, restricted bool) livePG {
	t.Helper()
	return openLiveAdminVia(t, restricted, nil)
}

// openLiveAdminVia lets the service reach PostgreSQL through a fault-injecting
// proxy, while assertions keep their direct connection.
func openLiveAdminVia(t *testing.T, restricted bool, via func(host, port string) (string, string)) livePG {
	t.Helper()
	clearInheritedRedgresEnv(t)
	host, port, passwordFile, ok := livePostgresEnv(t)
	if !ok {
		t.Skip(skipLiveEnv)
	}
	provisionVault(t, host, port, passwordFile)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	superPassword := livePGPassword(t, passwordFile)
	out := livePG{host: host, port: port, admin: "postgres", pass: superPassword}
	out.super = livePGConn(t, host, port, "postgres", "postgres", superPassword)
	if restricted {
		out.admin = "redgres_admin_" + liveSuffix(t)
		out.pass = "disposable-" + liveSuffix(t)
		if _, err := out.super.Exec(ctx, "CREATE ROLE "+out.admin+" LOGIN CREATEDB CREATEROLE NOSUPERUSER NOREPLICATION PASSWORD '"+out.pass+"'"); err != nil {
			t.Fatalf("create restricted admin: %v", err)
		}
		vault := livePGConn(t, host, port, "database_console_vault", "postgres", superPassword)
		if _, err := vault.Exec(ctx, "GRANT SELECT, INSERT, UPDATE, DELETE ON public.project_credentials TO "+out.admin); err != nil {
			t.Fatalf("grant vault: %v", err)
		}
		t.Cleanup(func() {
			cctx, ccancel := context.WithTimeout(context.Background(), 30*time.Second)
			defer ccancel()
			vconn, err := pgx.Connect(cctx, livePGDSN(host, port, "database_console_vault", "postgres", superPassword))
			if err != nil {
				t.Errorf("cleanup vault connect: %v", err)
				return
			}
			defer vconn.Close(cctx)
			if _, err := vconn.Exec(cctx, "DROP OWNED BY "+out.admin); err != nil {
				t.Errorf("cleanup admin grants: %v", err)
			}
			if _, err := vconn.Exec(cctx, "DROP ROLE "+out.admin); err != nil {
				t.Errorf("cleanup admin role: %v", err)
			}
		})
		passwordFile = filepath.Join(t.TempDir(), "admin-password")
		if err := os.WriteFile(passwordFile, []byte(out.pass), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	secretFile := filepath.Join(t.TempDir(), "vault-secret")
	if err := os.WriteFile(secretFile, []byte(testVaultSecret), 0o600); err != nil {
		t.Fatal(err)
	}
	serviceHost, servicePort := host, port
	if via != nil {
		serviceHost, servicePort = via(host, port)
	}
	out.cfg = config.Config{
		Environment:           config.EnvironmentDevelopment,
		PostgresHost:          serviceHost,
		PostgresPort:          servicePort,
		PostgresDatabase:      "postgres",
		PostgresUser:          out.admin,
		PostgresPasswordFile:  passwordFile,
		PostgresSSLMode:       "prefer",
		PostgresExpectedMajor: livePostgresExpectedMajor(t),
		LegacyVaultSecretFile: secretFile,
	}
	out.svc = out.openAgain(t)
	return out
}

// openAgain is another console for the same PostgreSQL.
func (l livePG) openAgain(t *testing.T) *postgresadmin.Service {
	t.Helper()
	svc, closer, err := postgresadmin.Open(context.Background(), l.cfg)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	t.Cleanup(closer)
	return svc
}

// dropLater removes databases and then roles with the superuser, including the
// vault rows, whatever state the test left them in.
func (l livePG) dropLater(t *testing.T, databases, roles []string) {
	t.Helper()
	superPassword := livePGPassword(t, os.Getenv("REDGRES_TEST_POSTGRES_PASSWORD_FILE"))
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		defer cancel()
		conn, err := pgx.Connect(ctx, livePGDSN(l.host, l.port, "database_console_vault", "postgres", superPassword))
		if err != nil {
			t.Errorf("cleanup connect: %v", err)
			return
		}
		defer conn.Close(ctx)
		for _, name := range databases {
			if _, err := conn.Exec(ctx, "DROP DATABASE IF EXISTS "+name+" WITH (FORCE)"); err != nil {
				t.Errorf("cleanup database %s: %v", name, err)
			}
		}
		for _, name := range roles {
			if _, err := conn.Exec(ctx, "DELETE FROM public.project_credentials WHERE role_name = $1", name); err != nil {
				t.Errorf("cleanup vault %s: %v", name, err)
			}
			if _, err := conn.Exec(ctx, "DROP ROLE IF EXISTS "+name); err != nil {
				t.Errorf("cleanup role %s: %v", name, err)
			}
		}
	})
}

func liveOperationStore(t *testing.T) operations.Store {
	t.Helper()
	db, err := database.Open(filepath.Join(t.TempDir(), "redgres.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	if err := database.Migrate(db, migrations.FS); err != nil {
		t.Fatal(err)
	}
	return operations.NewStore(db)
}

func enqueueLiveDuplicate(t *testing.T, store operations.Store, source, database, owner string) operations.Operation {
	t.Helper()
	id, err := operations.NewID()
	if err != nil {
		t.Fatal(err)
	}
	request, err := operations.NewID()
	if err != nil {
		t.Fatal(err)
	}
	op := operations.Operation{
		ID:                id,
		Action:            operations.ActionDuplicate,
		Actor:             "admin",
		Target:            database,
		AcceptedRequestID: request,
		Result:            &operations.DuplicateResult{Database: database, Owner: owner, Source: source},
	}
	if err := store.InsertQueued(context.Background(), op, []operations.ResourceLock{
		{Kind: operations.ResourceDatabase, Name: source},
		{Kind: operations.ResourceDatabase, Name: database},
		{Kind: operations.ResourceRole, Name: owner},
	}); err != nil {
		t.Fatal(err)
	}
	return op
}

type discardAuditor struct{}

func (discardAuditor) Record(_, _, _, _, _, _ string, _ map[string]any) error { return nil }

func queryStrings(t *testing.T, conn *pgx.Conn, sql string, args ...any) []string {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	rows, err := conn.Query(ctx, sql, args...)
	if err != nil {
		t.Fatalf("query: %v", err)
	}
	out, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		t.Fatalf("collect: %v", err)
	}
	return out
}

func mustExec(t *testing.T, conn *pgx.Conn, sql string, args ...any) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := conn.Exec(ctx, sql, args...); err != nil {
		t.Fatalf("exec %.120q: %v", sql, err)
	}
}

func livePasswordFile(t *testing.T) string {
	t.Helper()
	_, _, passwordFile, ok := livePostgresEnv(t)
	if !ok {
		t.Skip(skipLiveEnv)
	}
	return passwordFile
}
