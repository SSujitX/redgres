package postgresadmin

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestUnavailableKeepsTheReason(t *testing.T) {
	maxConnectionsSeen.Store(100)
	t.Cleanup(func() { maxConnectionsSeen.Store(0) })
	const canary = "canary for redgres_admin"
	cases := []struct {
		name, code, routine, message, reason, want string
	}{
		{"every slot", "53300", "InitProcess", canary, ReasonTooManyConnections, "All 100 connections of PostgreSQL are in use."},
		{"reserved slots", "53300", "InitPostgres", canary, ReasonTooManyConnections, "All 100 connections of PostgreSQL are in use."},
		{"limit of the role", "53300", "InitializeSessionUserId", canary, ReasonTooManyConnections, adminLimitMessage},
		{"limit of the database", "53300", "CheckMyDatabase", canary, ReasonTooManyConnections, databaseLimitMessage},
		{"starting", "57P03", "", canary, ReasonStarting, startingMessage},
		{"password", "28P01", "", canary, ReasonAuthFailed, authFailedMessage},
		{"rights", "42501", "", canary, ReasonPermissionDenied, permissionDeniedMessage},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// pgconn joins the errors of the attempts with and without TLS.
			raw := fmt.Errorf("connect: %w", errors.Join(errors.New("dial"), &pgconn.PgError{Code: tc.code, Routine: tc.routine, Message: tc.message}))
			err := unavailable(raw)
			var known Unavailable
			if !errors.As(err, &known) || known.Reason != tc.reason || !strings.HasPrefix(known.Message, tc.want) {
				t.Fatalf("got %#v", err)
			}
			if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "canary") {
				t.Fatalf("got %q", err)
			}
			if again := unavailable(mapCatalogError(err)); again != err {
				t.Fatalf("the reason is lost on the way: %v", again)
			}
		})
	}
	for _, err := range []error{errors.New("dial tcp"), &pgconn.PgError{Code: "XX000", Message: canary}, context.DeadlineExceeded} {
		if got := unavailable(err); got != ErrUnavailable {
			t.Fatalf("%v became %v", err, got)
		}
	}
}

func TestServerFullWithoutAKnownLimit(t *testing.T) {
	if got := serverFullMessage(0); !strings.HasPrefix(got, "All connections of PostgreSQL are in use.") {
		t.Fatal(got)
	}
}

func TestClosedDatabaseSaysSo(t *testing.T) {
	err := targetError(&pgconn.PgError{Code: "42501"}, databaseClosedMessage)
	if err.Error() != databaseClosedMessage || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
	if full := targetError(&pgconn.PgError{Code: "53300"}, databaseClosedMessage); full.Error() == databaseClosedMessage {
		t.Fatal("a full server is no closed database")
	}
	// Reached through the vault, it is the vault that is closed.
	if got := targetError(err, vaultClosedMessage); got.Error() != vaultClosedMessage {
		t.Fatalf("got %v", got)
	}
}

// A database that was made by hand shows what is true about it, and everything that
// needs its user is refused with the reason before anything is changed.
func TestDatabaseMadeByHand(t *testing.T) {
	row := CatalogRow{Name: "shop", Owner: "shop_user", AllowConn: true, OwnerCanLogin: true, OwnerForeign: true, OwnerConnectionLimit: -1}
	cat := &MemoryCatalog{Rows: []CatalogRow{row}, Facts: map[string]RoleFacts{"shop_user": {Connections: 3, CanTakeOver: true}}}
	svc := rotateService(t, cat, createVaultKey(t))
	ctx := context.Background()

	list, err := svc.List(ctx)
	if err != nil || len(list.Databases) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if item := list.Databases[0]; item.Managed || item.SizeBytes != nil || item.Size != "" {
		t.Fatalf("list = %#v", item)
	}
	details, err := svc.Details(ctx, "shop")
	if err != nil {
		t.Fatal(err)
	}
	if details.Managed || !details.CanTakeOver || details.SizeBytes != nil || details.ConnectionLimit != nil || details.OwnerConnections != 3 {
		t.Fatalf("details = %#v", details)
	}
	security, err := svc.SecurityOverview(ctx)
	if err != nil || security.Databases[0].RotationEligible {
		t.Fatalf("security = %#v %v", security.Databases, err)
	}

	limit := 40
	refused := map[string]error{}
	_, refused["rotate"] = svc.Rotate(ctx, "shop")
	_, refused["limit"] = svc.SetConnectionLimit(ctx, "shop", &limit)
	_, refused["drop"] = svc.Drop(ctx, "shop")
	_, refused["duplicate"] = svc.Duplicate(ctx, "shop", "shop_copy", "copy_user")
	for name, err := range refused {
		if err != (NotManaged{Role: "shop_user"}) || !errors.Is(err, ErrConflict) {
			t.Errorf("%s: %v", name, err)
		}
	}
	if cat.AlterRolePasswordCalls+cat.TerminateCalls+cat.DropCalls+cat.CreateRoleCalls != 0 || len(cat.Limits) != 0 {
		t.Fatal("something was changed")
	}
}

func TestSuperuserCannotBeTakenOver(t *testing.T) {
	row := CatalogRow{Name: "shop", Owner: "boss", AllowConn: true, OwnerCanLogin: true, OwnerIsSuperuser: true, OwnerForeign: true}
	svc := rotateService(t, &MemoryCatalog{Rows: []CatalogRow{row}}, createVaultKey(t))
	details, err := svc.Details(context.Background(), "shop")
	if err != nil || details.Managed || details.CanTakeOver {
		t.Fatalf("%#v %v", details, err)
	}
}

func TestSetConnectionLimit(t *testing.T) {
	number := func(n int) *int { return &n }
	ctx := context.Background()
	newService := func() (*MemoryCatalog, *Service) {
		cat := &MemoryCatalog{Rows: []CatalogRow{eligibleRotateRow("shop", "shop_user")}}
		return cat, NewService(cat, NewPolicy(config.Config{PostgresUser: "redgres_console"}))
	}
	for _, tc := range []struct {
		limit *int
		want  int
	}{{number(2), 2}, {number(500), 500}, {nil, -1}} {
		cat, svc := newService()
		owner, err := svc.SetConnectionLimit(ctx, "shop", tc.limit)
		if err != nil || owner != "shop_user" || cat.Limits["shop_user"] != tc.want {
			t.Fatalf("limit %v: %q %v %v", tc.limit, owner, cat.Limits, err)
		}
	}
	for _, limit := range []int{-1, 0, 1, 501} {
		cat, svc := newService()
		_, err := svc.SetConnectionLimit(ctx, "shop", number(limit))
		var field FieldError
		if !errors.As(err, &field) || field.Field != "connection_limit" || len(cat.Limits) != 0 {
			t.Fatalf("limit %d: %v %v", limit, err, cat.Limits)
		}
	}
	cat, svc := newService()
	if _, err := svc.SetConnectionLimit(ctx, "missing", number(5)); !errors.Is(err, ErrNotFound) {
		t.Fatal(err)
	}
	cat.LimitErr = Unavailable{Reason: ReasonTooManyConnections, Message: "full"}
	if _, err := svc.SetConnectionLimit(ctx, "shop", number(5)); err != cat.LimitErr {
		t.Fatal(err)
	}
	unlock, err := svc.lock(ctx, mutationRotate, roleResource("shop_user"))
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := svc.SetConnectionLimit(ctx, "shop", number(5)); !errors.Is(err, ErrOperationInProgress) {
		t.Fatal(err)
	}
}

func TestConnectionLimitSQL(t *testing.T) {
	got, err := formatConnectionLimit(`shop"user`, 40)
	if err != nil {
		if !errors.Is(err, ErrInvalidIdentifier) {
			t.Fatal(err)
		}
	} else if got != `ALTER ROLE "shop""user" CONNECTION LIMIT 40` {
		t.Fatal(got)
	}
	if got, err = formatConnectionLimit("shop_user", -1); err != nil || got != `ALTER ROLE "shop_user" CONNECTION LIMIT -1` {
		t.Fatal(got, err)
	}
}

// PostgreSQL reports 55006 when an application came back after its connections ended, and
// also for a session that the console may not end, such as a running backup or psql.
func TestDuplicateSaysThatTheOriginalIsInUse(t *testing.T) {
	cat := &MemoryCatalog{
		Rows:                      []CatalogRow{eligibleRotateRow("shop", "shop_user")},
		CreateDatabaseTemplateErr: mapCreateSQLError(&pgconn.PgError{Code: "55006", Message: "canary"}),
	}
	_, err := rotateService(t, cat, createVaultKey(t)).Duplicate(context.Background(), "shop", "shop_copy", "copy_user")
	if err == nil || err.Error() != sourceInUseMessage || !errors.Is(err, ErrConflict) {
		t.Fatalf("got %v", err)
	}
	for _, err := range []error{err, NotManaged{Role: "shop_user"}} {
		if op := duplicateOperationError(err); op.Code != "conflict" || op.Message != err.Error() {
			t.Fatalf("operation = %#v", op)
		}
	}
	full := Unavailable{Reason: ReasonTooManyConnections, Message: "All connections"}
	if op := duplicateOperationError(full); op.Code != "dependency_unavailable" || op.Message != "All connections" {
		t.Fatalf("operation = %#v", op)
	}
}

func TestCatalogAsksOnlyWhatItMay(t *testing.T) {
	if strings.Contains(catalogSQL, "pg_database_size") || strings.Count(roomSQL, "pg_database_size") != 1 || !strings.Contains(roomSQL, "has_database_privilege(d.oid, 'CONNECT')") {
		t.Fatal("the size of a closed database fails the whole list")
	}
	if strings.Contains(listTablesSQL, "information_schema.") {
		t.Fatal("information_schema leaves tables of other users out")
	}
	if !strings.Contains(listTablesSQL, "t.readable IS NOT NULL") {
		t.Fatal("a table that disappears while PostgreSQL looks fails the whole list")
	}
	for name, sql := range map[string]string{"list": catalogSQL, "groups": listConnectionGroupsSQL, "status": serverStatusSQL, "role": roleFactsSQL} {
		if !strings.Contains(sql, "backend_type IS NULL") {
			t.Errorf("%s leaves out the sessions of users that were made by hand", name)
		}
	}
}
