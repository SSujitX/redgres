package postgresadmin

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5/pgconn"
)

func eligibleDuplicateRow(name, owner string) CatalogRow {
	return CatalogRow{Name: name, Owner: owner, AllowConn: true, OwnerCanLogin: true}
}

func duplicateService(t *testing.T, cat *MemoryCatalog, vaultKey string) *Service {
	t.Helper()
	return createService(t, cat, config.Config{}, vaultKey)
}

func TestCreateDatabaseTemplateSQLShape(t *testing.T) {
	got, err := formatCreateDatabaseTemplate("project_a_copy", "project_a", "app_project_a_copy")
	if err != nil {
		t.Fatal(err)
	}
	want := `CREATE DATABASE "project_a_copy" TEMPLATE "project_a" OWNER "app_project_a_copy" CONNECTION LIMIT 0`
	if got != want {
		t.Fatalf("sql = %s", got)
	}
	if strings.Contains(strings.ToLower(got), "reassign") {
		t.Fatal("TEMPLATE SQL must not REASSIGN")
	}
}

func TestTerminateSessionsSQLIsParameterizedOnDatname(t *testing.T) {
	if !strings.Contains(terminateDatabaseSQL, "a.datname = $1") || strings.Contains(terminateDatabaseSQL, "datname = '") {
		t.Fatal("datname must be parameterized")
	}
}

func TestDuplicatePackageNeverExpandsPrivilegesOrUsesRoleSwitching(t *testing.T) {
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".go") || strings.HasSuffix(entry.Name(), "_test.go") {
			continue
		}
		body, err := os.ReadFile(filepath.Join(".", entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		src := string(body)
		upper := strings.ToUpper(src)
		if strings.Contains(upper, "REASSIGN OWNED") {
			t.Fatalf("%s contains REASSIGN OWNED", entry.Name())
		}
		if strings.Contains(upper, "GRANT ALL") {
			t.Fatalf("%s contains blanket GRANT ALL", entry.Name())
		}
		if strings.Contains(upper, "ALTER DEFAULT PRIVILEGES") {
			t.Fatalf("%s expands default privileges", entry.Name())
		}
		if strings.Contains(src, "SET ROLE") {
			t.Fatalf("%s contains SET ROLE", entry.Name())
		}
		if strings.Contains(src, "RESET ROLE") {
			t.Fatalf("%s contains RESET ROLE", entry.Name())
		}
	}
	blob := cloneNamespaceSQL + cloneRelationSQL
	if strings.Contains(blob, "LIKE 'pg") {
		t.Fatal("transfer SQL must not use LIKE 'pg")
	}
	if !strings.Contains(cloneNamespaceSQL, "nspname !~") || !strings.Contains(cloneRelationSQL, "nspname !~") {
		t.Fatal("transfer SQL must use nspname !~")
	}
	for name, tc := range map[string]struct {
		query     string
		className string
		objectRef string
	}{
		"namespace": {query: cloneNamespaceSQL, className: "pg_catalog.pg_namespace", objectRef: "n.oid"},
		"relation":  {query: cloneRelationSQL, className: "pg_catalog.pg_class", objectRef: "c.oid"},
		"type":      {query: cloneTypeSQL, className: "pg_catalog.pg_type", objectRef: "t.oid"},
		"routine":   {query: cloneProcSQL, className: "pg_catalog.pg_proc", objectRef: "p.oid"},
	} {
		for _, predicate := range []string{
			"d.classid = '" + tc.className + "'::pg_catalog.regclass",
			"d.objid = " + tc.objectRef,
			"d.deptype = 'e'",
		} {
			if !strings.Contains(tc.query, predicate) {
				t.Fatalf("%s transfer missing direct extension-membership predicate %q", name, predicate)
			}
		}
		if strings.Contains(strings.ToUpper(tc.query), "WITH RECURSIVE") {
			t.Fatalf("%s transfer unexpectedly claims extension dependency closure", name)
		}
	}
	if !strings.Contains(cloneProcSQL, "NOT p.prosecdef") {
		t.Fatal("routine transfer must skip SECURITY DEFINER routines")
	}
}

func TestServiceDuplicateUniqueOwnerBeforeDDL(t *testing.T) {
	cat := &MemoryCatalog{Rows: []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")}}
	svc := duplicateService(t, cat, createVaultKey(t))
	_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a")
	var field FieldError
	if !errors.As(err, &field) || field.Field != conflictFieldOwner || field.Message != duplicateSameOwnerMessage {
		t.Fatalf("err = %v", err)
	}
	if cat.CreateRoleCalls != 0 || cat.CreateDatabaseTemplateCalls != 0 || cat.TerminateCalls != 0 {
		t.Fatal("unique owner must reject before DDL")
	}
}

func TestServiceDuplicateConflictDatabaseAndRole(t *testing.T) {
	key := createVaultKey(t)
	t.Run("database", func(t *testing.T) {
		cat := &MemoryCatalog{Rows: []CatalogRow{
			eligibleDuplicateRow("project_a", "app_project_a"),
			eligibleDuplicateRow("project_a_copy", "app_other"),
		}}
		svc := duplicateService(t, cat, key)
		_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy")
		var conflict Conflict
		if !errors.As(err, &conflict) || conflict.Field != conflictFieldDatabase {
			t.Fatalf("err = %v", err)
		}
		if cat.CreateRoleCalls != 0 || cat.CreateDatabaseTemplateCalls != 0 {
			t.Fatal("conflict must not DDL")
		}
	})
	t.Run("role", func(t *testing.T) {
		cat := &MemoryCatalog{
			Rows:          []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")},
			ExistingRoles: []string{"app_project_a_copy"},
		}
		svc := duplicateService(t, cat, key)
		_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy")
		var conflict Conflict
		if !errors.As(err, &conflict) || conflict.Field != conflictFieldOwner {
			t.Fatalf("err = %v", err)
		}
		if cat.CreateRoleCalls != 0 || cat.CreateDatabaseTemplateCalls != 0 {
			t.Fatal("conflict must not DDL")
		}
	})
}

func TestServiceDuplicateProtectedSourceAndNewName(t *testing.T) {
	key := createVaultKey(t)
	t.Run("protected-source", func(t *testing.T) {
		cat := &MemoryCatalog{Rows: []CatalogRow{eligibleDuplicateRow("postgres", "app_project_a")}}
		svc := duplicateService(t, cat, key)
		_, err := svc.Duplicate(context.Background(), "postgres", "project_a_copy", "app_project_a_copy")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
		if cat.CreateRoleCalls != 0 || cat.CreateDatabaseTemplateCalls != 0 {
			t.Fatal("protected source must not DDL")
		}
	})
	t.Run("template-source", func(t *testing.T) {
		cat := &MemoryCatalog{Rows: []CatalogRow{{Name: "project_a", Owner: "app_project_a", AllowConn: true, IsTemplate: true, OwnerCanLogin: true, OwnerIsSuperuser: true}}}
		svc := duplicateService(t, cat, key)
		_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
		if cat.CreateDatabaseTemplateCalls != 0 {
			t.Fatal("template source must not DDL")
		}
	})
	t.Run("missing-source", func(t *testing.T) {
		cat := &MemoryCatalog{}
		svc := duplicateService(t, cat, key)
		_, err := svc.Duplicate(context.Background(), "missing_db", "project_a_copy", "app_project_a_copy")
		if !errors.Is(err, ErrNotFound) {
			t.Fatalf("err = %v", err)
		}
		if cat.CreateDatabaseTemplateCalls != 0 {
			t.Fatal("missing source must not DDL")
		}
	})
	t.Run("superuser-source", func(t *testing.T) {
		cat := &MemoryCatalog{Rows: []CatalogRow{{Name: "project_a", Owner: "app_project_a", AllowConn: true, OwnerCanLogin: true, OwnerIsSuperuser: true}}}
		svc := duplicateService(t, cat, key)
		_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy")
		if !errors.Is(err, ErrProtected) {
			t.Fatalf("err = %v", err)
		}
		if cat.CreateDatabaseTemplateCalls != 0 {
			t.Fatal("superuser source must not DDL")
		}
	})
	t.Run("protected-new-database", func(t *testing.T) {
		cat := &MemoryCatalog{Rows: []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")}}
		svc := duplicateService(t, cat, key)
		_, err := svc.Duplicate(context.Background(), "project_a", "postgres", "app_project_a_copy")
		if !errors.Is(err, ErrProtected) {
			t.Fatalf("err = %v", err)
		}
		if cat.CreateRoleCalls != 0 || cat.CreateDatabaseTemplateCalls != 0 {
			t.Fatal("protected new name must not DDL")
		}
	})
	t.Run("protected-new-owner", func(t *testing.T) {
		cat := &MemoryCatalog{Rows: []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")}}
		svc := duplicateService(t, cat, key)
		_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "postgres")
		if !errors.Is(err, ErrProtected) {
			t.Fatalf("err = %v", err)
		}
		if cat.CreateDatabaseTemplateCalls != 0 {
			t.Fatal("protected new owner must not DDL")
		}
	})
}

func TestServiceDuplicateMissingVaultKeyNoDDL(t *testing.T) {
	cat := &MemoryCatalog{Rows: []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")}}
	svc := NewService(cat, NewPolicy(config.Config{PostgresDatabase: "postgres", PostgresUser: "redgres_console"}))
	_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if cat.CreateRoleCalls != 0 || cat.CreateDatabaseTemplateCalls != 0 || cat.TerminateCalls != 0 {
		t.Fatal("missing vault key must not DDL")
	}
}

func TestServiceDuplicateFingerprintMismatchCompensatesCloneOnly(t *testing.T) {
	cat := &MemoryCatalog{
		Rows: []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")},
		SnapshotSeq: []OwnershipSnapshot{
			{Owner: "app_project_a", Datacl: ""},
			{Owner: "other_role", Datacl: "{changed}"},
		},
	}
	svc := duplicateService(t, cat, createVaultKey(t))
	_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	var isolation IsolationChanged
	if !errors.As(err, &isolation) {
		t.Fatalf("want IsolationChanged, got %v", err)
	}
	if isolation.Error() != isolationChangedMessage {
		t.Fatalf("message = %s", isolation.Error())
	}
	if cat.CreateDatabaseTemplateCalls != 1 {
		t.Fatalf("template calls = %d", cat.CreateDatabaseTemplateCalls)
	}
	if len(cat.DeletedVault) != 1 || cat.DeletedVault[0] != "app_project_a_copy" {
		t.Fatalf("forgotten passwords = %v", cat.DeletedVault)
	}
	if len(cat.DroppedDatabases) != 1 || cat.DroppedDatabases[0] != "project_a_copy" {
		t.Fatalf("dropped dbs = %#v", cat.DroppedDatabases)
	}
	for _, name := range cat.DroppedDatabases {
		if name == "project_a" {
			t.Fatal("compensation must not drop source")
		}
	}
	if cat.LastTerminateName == "project_a" && containsString(cat.DroppedDatabases, "project_a") {
		t.Fatal("must not drop source")
	}
	still, err := cat.Lookup(context.Background(), "project_a")
	if err != nil || still.Name != "project_a" {
		t.Fatalf("source missing after compensate: %v %#v", err, still)
	}
	if cat.DropRoleCalls != 1 || cat.DroppedRoles[0] != "app_project_a_copy" {
		t.Fatalf("dropped roles = %#v", cat.DroppedRoles)
	}
}

func TestServiceDuplicateLateFailureDropsCloneAndRoleOnly(t *testing.T) {
	canary := "postgresql://canary-token:secret@10.0.0.1/db"
	cat := &MemoryCatalog{
		Rows:        []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")},
		TransferErr: errors.New(canary),
	}
	svc := duplicateService(t, cat, createVaultKey(t))
	_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy")
	if !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if err != nil && (strings.Contains(err.Error(), "canary-token") || strings.Contains(err.Error(), canary)) {
		t.Fatalf("leaked canary: %v", err)
	}
	if cat.CreateDatabaseCalls != 0 {
		t.Fatal("duplicate must not use create-without-template")
	}
	if cat.CreateDatabaseTemplateCalls != 1 || cat.LockConnectCalls != 1 {
		t.Fatalf("template/lock = %d/%d", cat.CreateDatabaseTemplateCalls, cat.LockConnectCalls)
	}
	if len(cat.DroppedDatabases) != 1 || cat.DroppedDatabases[0] != "project_a_copy" {
		t.Fatalf("dropped dbs = %#v", cat.DroppedDatabases)
	}
	if containsString(cat.DroppedDatabases, "project_a") {
		t.Fatal("must not drop source")
	}
	if cat.DropRoleCalls != 1 || cat.DroppedRoles[0] != "app_project_a_copy" {
		t.Fatalf("dropped roles = %#v", cat.DroppedRoles)
	}
	if containsString(cat.DroppedRoles, "app_project_a") {
		t.Fatal("must not drop source owner")
	}
}

func TestServiceDuplicateConcurrentLock(t *testing.T) {
	cat := &MemoryCatalog{
		Rows:            []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")},
		TemplateStarted: make(chan struct{}, 1),
		TemplateHold:    make(chan struct{}),
	}
	svc := duplicateService(t, cat, createVaultKey(t))
	done := make(chan error, 1)
	go func() {
		_, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy")
		done <- err
	}()
	select {
	case <-cat.TemplateStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("first duplicate did not reach TEMPLATE")
	}
	got, err := svc.Duplicate(context.Background(), "project_a", "project_b_copy", "app_project_b_copy")
	if !errors.Is(err, ErrOperationInProgress) {
		t.Fatalf("second err = %v", err)
	}
	var inProgress DuplicateInProgress
	if !errors.As(err, &inProgress) {
		t.Fatalf("want DuplicateInProgress, got %v", err)
	}
	if inProgress.Error() != duplicateInProgressMessage {
		t.Fatalf("message = %s", inProgress.Error())
	}
	if got.Password != "" {
		t.Fatal("409 must not return password")
	}
	close(cat.TemplateHold)
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("first duplicate: %v", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("first duplicate blocked")
	}
	if cat.CreateDatabaseTemplateCalls != 1 {
		t.Fatalf("CreateDatabaseTemplateCalls = %d", cat.CreateDatabaseTemplateCalls)
	}
}

func TestServiceDuplicateSuccessUsesTemplateAndVaultInsert(t *testing.T) {
	cat := &MemoryCatalog{Rows: []CatalogRow{eligibleDuplicateRow("project_a", "app_project_a")}}
	key := createVaultKey(t)
	svc := duplicateService(t, cat, key)
	got, err := svc.Duplicate(context.Background(), "project_a", "project_a_copy", "app_project_a_copy")
	if err != nil {
		t.Fatal(err)
	}
	if got.Database != "project_a_copy" || got.Owner != "app_project_a_copy" || len(got.Password) != 32 {
		t.Fatalf("got = %#v", got)
	}
	if cat.CreateDatabaseCalls != 0 {
		t.Fatal("must not CREATE DATABASE without TEMPLATE")
	}
	if cat.CreateDatabaseTemplateCalls != 1 {
		t.Fatalf("template calls = %d", cat.CreateDatabaseTemplateCalls)
	}
	if cat.LastCreateDatabaseTemplateSQL != `CREATE DATABASE "project_a_copy" TEMPLATE "project_a" OWNER "app_project_a_copy" CONNECTION LIMIT 0` {
		t.Fatalf("sql = %s", cat.LastCreateDatabaseTemplateSQL)
	}
	if cat.LastTerminateName != "project_a" {
		t.Fatalf("terminate = %s", cat.LastTerminateName)
	}
	if len(cat.InsertedVault) != 1 || cat.AlterRolePasswordCalls != 0 {
		t.Fatalf("saved=%v changed=%d", cat.InsertedVault, cat.AlterRolePasswordCalls)
	}
	if cat.TransferCalls != 1 || cat.LastTransferDB != "project_a_copy" {
		t.Fatalf("transfer = %d %s", cat.TransferCalls, cat.LastTransferDB)
	}
	plain, err := secrets.Decrypt(key, cat.Ciphertexts["app_project_a_copy"])
	if err != nil {
		t.Fatal(err)
	}
	if string(plain) != got.Password {
		t.Fatal("vault token must decrypt to generated password")
	}
}

func TestServiceDuplicateSkipProtectedOwners(t *testing.T) {
	if !skipCloneObjectOwner(NewPolicy(config.Config{PostgresUser: "redgres_console"}), "postgres") {
		t.Fatal("postgres owner must skip")
	}
	if !skipCloneObjectOwner(NewPolicy(config.Config{}), "pg_signal_backend") {
		t.Fatal("pg_* owner must skip")
	}
	if skipCloneObjectOwner(NewPolicy(config.Config{}), "app_project_a") {
		t.Fatal("project owner must not skip")
	}
}

func TestSkipCloneTransferOwnerSuperuser(t *testing.T) {
	skip := func(owner string) bool {
		return skipCloneObjectOwner(NewPolicy(config.Config{PostgresUser: "redgres_console"}), owner)
	}
	if !skipCloneTransferOwner(skip, "app_project_a", true) {
		t.Fatal("superuser object owner must skip")
	}
	if skipCloneTransferOwner(skip, "app_project_a", false) {
		t.Fatal("project owner must not skip")
	}
	if !skipCloneTransferOwner(skip, "postgres", false) {
		t.Fatal("denied owner must skip")
	}
}

func TestFormatAlterRelationOwnerQuotesCatalogNames(t *testing.T) {
	got, err := formatAlterRelationOwner("r", "public", "Order", "app_project_a_copy")
	if err != nil {
		t.Fatal(err)
	}
	if got != `ALTER TABLE "public"."Order" OWNER TO "app_project_a_copy"` {
		t.Fatalf("sql = %s", got)
	}
	hyphen, err := formatAlterRelationOwner("r", "public", "user-data", "app_project_a_copy")
	if err != nil {
		t.Fatal(err)
	}
	if hyphen != `ALTER TABLE "public"."user-data" OWNER TO "app_project_a_copy"` {
		t.Fatalf("sql = %s", hyphen)
	}
	if _, err := formatAlterRelationOwner("r", "public", "", "app_project_a_copy"); err == nil {
		t.Fatal("empty catalog name must fail closed")
	}
	if _, err := formatAlterRelationOwner("r", "public", "a\x00b", "app_project_a_copy"); err == nil {
		t.Fatal("NUL catalog name must fail closed")
	}
}

func TestFormatTemporaryCatalogMembershipQuotesRolesAndLimitsOptions(t *testing.T) {
	got, err := formatGrantTemporaryCatalogRole("Order", "redgres_console")
	if err != nil {
		t.Fatal(err)
	}
	if got != `GRANT "Order" TO "redgres_console" WITH INHERIT TRUE, SET FALSE` {
		t.Fatalf("sql = %s", got)
	}
	revoke, err := formatRevokeCatalogRole("Order", "redgres_console")
	if err != nil {
		t.Fatal(err)
	}
	if revoke != `REVOKE "Order" FROM "redgres_console"` {
		t.Fatalf("sql = %s", revoke)
	}
	if _, err := formatGrantTemporaryCatalogRole("", "redgres_console"); err == nil {
		t.Fatal("empty catalog owner must fail closed")
	}
	if _, err := formatRevokeCatalogRole("Order", "a\x00b"); err == nil {
		t.Fatal("NUL admin must fail closed")
	}
}

func TestCloneRoleAccessSQLUsesPostgres17And18RoleChecks(t *testing.T) {
	for _, want := range []string{
		"session_user = $1",
		"pg_catalog.pg_has_role(session_user, $2, 'MEMBER')",
		"pg_catalog.pg_has_role(session_user, $2, 'USAGE')",
	} {
		if !strings.Contains(cloneRoleAccessSQL, want) {
			t.Fatalf("role access SQL missing %q", want)
		}
	}
}

type cloneRoleExecutorStub struct {
	sessionMatches bool
	superuser      bool
	member         bool
	usage          bool
	rowErr         error
	execErr        error
	statements     []string
	queryCalls     int
}

func (s *cloneRoleExecutorStub) QueryRoleAccess(_ context.Context, _, _ string) (bool, bool, bool, bool, error) {
	s.queryCalls++
	return s.sessionMatches, s.superuser, s.member, s.usage, s.rowErr
}

func (s *cloneRoleExecutorStub) Exec(_ context.Context, sql string) error {
	s.statements = append(s.statements, sql)
	return s.execErr
}

func TestCloneMembershipManagerGrantsAndRevokesOnlyTemporaryMembership(t *testing.T) {
	exec := &cloneRoleExecutorStub{sessionMatches: true}
	memberships := newCloneMembershipManager(exec, "redgres_console")
	if err := memberships.ensure(context.Background(), "app_object_owner"); err != nil {
		t.Fatal(err)
	}
	if err := memberships.ensure(context.Background(), "app_object_owner"); err != nil {
		t.Fatal(err)
	}
	if err := memberships.release(context.Background()); err != nil {
		t.Fatal(err)
	}
	want := []string{
		`GRANT "app_object_owner" TO "redgres_console" WITH INHERIT TRUE, SET FALSE`,
		`REVOKE "app_object_owner" FROM "redgres_console"`,
	}
	if strings.Join(exec.statements, "\n") != strings.Join(want, "\n") {
		t.Fatalf("statements = %#v", exec.statements)
	}
	if exec.queryCalls != 1 {
		t.Fatalf("role access queries = %d", exec.queryCalls)
	}
}

func TestCloneMembershipManagerPreservesExistingAndSuperuserAccess(t *testing.T) {
	for _, tc := range []struct {
		name      string
		superuser bool
		member    bool
		usage     bool
	}{
		{name: "existing inherited membership", member: true, usage: true},
		{name: "superuser", superuser: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec := &cloneRoleExecutorStub{
				sessionMatches: true,
				superuser:      tc.superuser,
				member:         tc.member,
				usage:          tc.usage,
			}
			memberships := newCloneMembershipManager(exec, "redgres_console")
			if err := memberships.ensure(context.Background(), "app_object_owner"); err != nil {
				t.Fatal(err)
			}
			if err := memberships.release(context.Background()); err != nil {
				t.Fatal(err)
			}
			if len(exec.statements) != 0 {
				t.Fatalf("existing access changed: %#v", exec.statements)
			}
		})
	}
}

// The user of a table was made by hand, so PostgreSQL does not let the console act for it.
func TestCloneMembershipManagerNamesTheUserItMayNotActFor(t *testing.T) {
	exec := &cloneRoleExecutorStub{sessionMatches: true, execErr: &pgconn.PgError{Code: "42501", Message: "canary"}}
	err := newCloneMembershipManager(exec, "redgres_console").ensure(context.Background(), "mary")
	if err != (MutationBlocked{Message: foreignPartMessage("mary")}) || !strings.Contains(err.Error(), "belongs to the user mary,") {
		t.Fatalf("err = %v", err)
	}
	if op := duplicateOperationError(mapCatalogError(err)); op.Code != "conflict" || op.Message != err.Error() {
		t.Fatalf("operation = %#v", op)
	}
}

func TestCloneMembershipManagerFailsClosedWithoutUsableExistingMembership(t *testing.T) {
	for _, tc := range []struct {
		name           string
		sessionMatches bool
		member         bool
		usage          bool
	}{
		{name: "configured admin mismatch", member: false, usage: false},
		{name: "non-inheriting membership", sessionMatches: true, member: true, usage: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			exec := &cloneRoleExecutorStub{
				sessionMatches: tc.sessionMatches,
				member:         tc.member,
				usage:          tc.usage,
			}
			memberships := newCloneMembershipManager(exec, "redgres_console")
			if err := memberships.ensure(context.Background(), "app_object_owner"); !errors.Is(err, ErrUnavailable) {
				t.Fatalf("err = %v", err)
			}
			if len(exec.statements) != 0 {
				t.Fatalf("unsafe membership mutation: %#v", exec.statements)
			}
		})
	}
}

func TestCloneMembershipManagerFailsClosedOnGrantOrRevokeError(t *testing.T) {
	grantFailure := &cloneRoleExecutorStub{
		sessionMatches: true,
		execErr:        errors.New("grant failed"),
	}
	memberships := newCloneMembershipManager(grantFailure, "redgres_console")
	if err := memberships.ensure(context.Background(), "app_object_owner"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("grant err = %v", err)
	}

	revokeFailure := &cloneRoleExecutorStub{sessionMatches: true}
	memberships = newCloneMembershipManager(revokeFailure, "redgres_console")
	if err := memberships.ensure(context.Background(), "app_object_owner"); err != nil {
		t.Fatal(err)
	}
	revokeFailure.execErr = errors.New("revoke failed")
	if err := memberships.release(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("revoke err = %v", err)
	}
}

func TestPoolCatalogDuplicateNilPoolIsUnavailable(t *testing.T) {
	var c PoolCatalog
	if _, err := c.OwnershipSnapshot(context.Background(), "project_a"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("snapshot: %v", err)
	}
	if err := c.TerminateSessions(context.Background(), "project_a"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("terminate: %v", err)
	}
	if err := c.CreateDatabaseTemplate(context.Background(), "project_a_copy", "project_a", "app_project_a_copy"); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("template: %v", err)
	}
}

func containsString(values []string, want string) bool {
	for _, value := range values {
		if value == want {
			return true
		}
	}
	return false
}
