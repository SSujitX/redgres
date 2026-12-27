package postgresadmin

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5/pgconn"
)

// signedIn is a service that can sign in as the owner of every database.
func signedIn(cat *MemoryCatalog, policy Policy) *Service {
	return NewServiceWithVaultKey(cat, policy, cat.SaveLogins())
}

// projectDataCalls is every way the service touches the data of a project.
func projectDataCalls(ref RowRef) map[string]func(*Service) error {
	ctx := context.Background()
	return map[string]func(*Service) error{
		"rows": func(s *Service) error {
			_, err := s.Rows(ctx, "project_a", "public", "items", RowQuery{})
			return err
		},
		"row": func(s *Service) error {
			_, err := s.Row(ctx, "project_a", "public", "items", ref)
			return err
		},
		"insert": func(s *Service) error {
			_, err := s.InsertRow(ctx, "project_a", "public", "items", map[string]*string{"name": nil})
			return err
		},
		"update": func(s *Service) error {
			_, err := s.UpdateRows(ctx, "project_a", "public", "items", []RowChange{{Ref: ref, Set: map[string]*string{"name": nil}}})
			return err
		},
		"delete": func(s *Service) error {
			_, err := s.DeleteRowVersions(ctx, "project_a", "public", "items", []RowRef{ref})
			return err
		},
		"delete by key": func(s *Service) error {
			_, err := s.DeleteRows(ctx, "project_a", "public", "items", []any{"1"})
			return err
		},
		"truncate table": func(s *Service) error {
			return s.TruncateTable(ctx, "project_a", "public", "items")
		},
		"truncate database": func(s *Service) error {
			_, err := s.Truncate(ctx, "project_a")
			return err
		},
	}
}

func projectDataCatalog() *MemoryCatalog {
	cat := itemsCatalog()
	cat.Tables = map[string][]TableItem{"project_a": {{Schema: "public", Name: "items"}}}
	return cat
}

func TestProjectDataIsOnlyTouchedAsTheOwnerOfTheDatabase(t *testing.T) {
	for name, call := range projectDataCalls(memoryRowRef(0)) {
		cat := projectDataCatalog()
		if err := call(signedIn(cat, NewPolicy(config.Config{PostgresDatabase: "postgres"}))); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		want := ProjectLogin{Database: "project_a", Role: "project_a_role", Password: "password of project_a_role"}
		if cat.LastLogin != want {
			t.Errorf("%s signed in as %v", name, cat.LastLogin)
		}
	}
}

func TestProjectDataNeedsAWorkingSavedPassword(t *testing.T) {
	vaultKey := secrets.DeriveVaultKey("one")
	other, err := secrets.Encrypt(secrets.DeriveVaultKey("two"), []byte("canary"))
	if err != nil {
		t.Fatal(err)
	}
	empty, err := secrets.Encrypt(vaultKey, nil)
	if err != nil {
		t.Fatal(err)
	}
	policy := NewPolicy(config.Config{PostgresDatabase: "postgres"})
	for name, test := range map[string]struct {
		key    string
		tokens map[string]string
		want   error
	}{
		"no vault key":      {"", map[string]string{"project_a_role": other}, passwordMissing("project_a_role")},
		"nothing saved":     {vaultKey, nil, passwordMissing("project_a_role")},
		"another vault key": {vaultKey, map[string]string{"project_a_role": other}, passwordStale("project_a_role")},
		"empty password":    {vaultKey, map[string]string{"project_a_role": empty}, passwordStale("project_a_role")},
	} {
		for action, call := range projectDataCalls(memoryRowRef(0)) {
			cat := projectDataCatalog()
			cat.Ciphertexts = test.tokens
			err := call(NewServiceWithVaultKey(cat, policy, test.key))
			if err != test.want || !errors.Is(err, ErrConflict) {
				t.Errorf("%s, %s: %v", name, action, err)
			}
			if cat.LastLogin != (ProjectLogin{}) {
				t.Errorf("%s, %s signed in", name, action)
			}
		}
	}
	// Rotate does not help here: the page has the command that does.
	for action, call := range projectDataCalls(memoryRowRef(0)) {
		cat := projectDataCatalog()
		for i := range cat.Rows {
			cat.Rows[i].OwnerForeign = true
		}
		if err := call(NewServiceWithVaultKey(cat, policy, vaultKey)); err != (NotManaged{Role: "project_a_role"}) || !errors.Is(err, ErrConflict) {
			t.Errorf("made by hand, %s: %v", action, err)
		}
	}
	cat := projectDataCatalog()
	vault := cat.SaveLogins()
	cat.CiphertextErr = errors.New("postgresql://canary:secret@127.0.0.1/db")
	if _, err := NewServiceWithVaultKey(cat, policy, vault).Rows(context.Background(), "project_a", "public", "items", RowQuery{}); err != ErrUnavailable {
		t.Errorf("vault down: %v", err)
	}
}

func TestProjectLoginNeverPrintsThePassword(t *testing.T) {
	login := ProjectLogin{Database: "project_a", Role: "project_a_role", Password: "canary"}
	for _, format := range []string{"%v", "%+v", "%#v", "%s"} {
		if got := fmt.Sprintf(format, login); got != "project_a_role@project_a" {
			t.Errorf("%s = %q", format, got)
		}
	}
	if got := fmt.Sprintf("%+v", &login); strings.Contains(got, "canary") {
		t.Errorf("pointer = %q", got)
	}
}

func TestEveryPartOfANoticeCounts(t *testing.T) {
	empty := noticeBytes(&pgconn.Notice{})
	if empty <= 0 {
		t.Error("an empty notice is free")
	}
	fields := reflect.TypeFor[pgconn.Notice]()
	for i := range fields.NumField() {
		field := fields.Field(i)
		if field.Type.Kind() != reflect.String {
			continue
		}
		notice := &pgconn.Notice{}
		reflect.ValueOf(notice).Elem().Field(i).SetString(strings.Repeat("x", 1000))
		if got := noticeBytes(notice); got != empty+1000 {
			t.Errorf("%s counts %d bytes", field.Name, got-empty)
		}
	}
}

func TestErrorsCountLikeNotices(t *testing.T) {
	config := &pgconn.Config{}
	limitNotices(config)
	if !config.OnPgError(nil, &pgconn.PgError{Severity: "ERROR", Message: "small"}) {
		t.Error("a small error ends the session")
	}
	config.OnNotice(nil, &pgconn.Notice{ColumnName: strings.Repeat("x", maxNoticeBytes/2)})
	if !config.OnPgError(nil, &pgconn.PgError{Severity: "ERROR"}) {
		t.Error("the session ends too early")
	}
	if config.OnPgError(nil, &pgconn.PgError{Severity: "ERROR", ConstraintName: strings.Repeat("x", maxNoticeBytes/2)}) {
		t.Error("a session that sent more than the limit stays open")
	}

	config = &pgconn.Config{OnPgError: func(_ *pgconn.PgConn, pgErr *pgconn.PgError) bool { return pgErr.Severity != "FATAL" }}
	limitNotices(config)
	if config.OnPgError(nil, &pgconn.PgError{Severity: "FATAL"}) {
		t.Error("the handler of pgx is gone")
	}
}

func TestMapLoginError(t *testing.T) {
	maxConnectionsSeen.Store(100)
	t.Cleanup(func() { maxConnectionsSeen.Store(0) })
	for _, test := range []struct {
		code, routine string
		want          error
	}{
		{"28P01", "", passwordStale("app")},
		{"28000", "", loginNotAllowed("app")},
		{"42501", "", loginNotAllowed("app")},
		{"53300", "InitializeSessionUserId", connectionsUsed("app")},
		{"53300", "InitProcess", Unavailable{Reason: ReasonTooManyConnections, Message: serverFullMessage(100), Limit: 100}},
		{"53300", "InitPostgres", Unavailable{Reason: ReasonTooManyConnections, Message: serverFullMessage(100), Limit: 100}},
		{"57P03", "ProcessStartupPacket", Unavailable{Reason: ReasonStarting, Message: startingMessage}},
	} {
		wrapped := fmt.Errorf("connect: %w", &pgconn.PgError{Code: test.code, Routine: test.routine, Message: "canary"})
		if got := mapLoginError(wrapped, "app"); got != test.want {
			t.Errorf("%s from %s = %v", test.code, test.routine, got)
		}
	}
	if got := mapLoginError(errors.New("dial tcp canary"), "app"); got != ErrUnavailable {
		t.Errorf("network = %v", got)
	}
}
