package postgresadmin

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
)

func TestRowRefRoundTrip(t *testing.T) {
	ref, err := ParseRowRef("5.16412.16420.7.3.812")
	if err != nil || ref != (RowRef{database: 5, table: 16412, file: 16420, block: 7, offset: 3, xmin: 812}) {
		t.Fatalf("ref = %+v %v", ref, err)
	}
	for _, raw := range []string{
		"", "1.2.3.4", "1.2.3.4.5", "1.2.3.4.5.6.7", "01.2.3.4.5.6", "+1.2.3.4.5.6", "1.2.3.4.5.-6", " 1.2.3.4.5.6",
		"1.2.3.4.65536.6", "4294967296.2.3.4.5.6", "1.2.3.4.5.6 OR true", "(1,2)", "a.b.c.d.e.f", "1.2..4.5.6", "1.2.3.4.5.6\n",
	} {
		if _, err := ParseRowRef(raw); err == nil {
			t.Errorf("%q was accepted", raw)
		}
	}
}

func TestRowRefCondition(t *testing.T) {
	first, _ := ParseRowRef("5.10.20.0.1.7")
	second, _ := ParseRowRef("5.11.21.2.3.8")
	where, args := rowRefCondition([]RowRef{first, second}, []any{"x"})
	// An operator without a schema could be one of the project.
	eq := " OPERATOR(pg_catalog.=) "
	version := func(table, ctid, xmin, file string) string {
		return "(tableoid" + eq + table + "::pg_catalog.oid AND ctid" + eq + ctid + "::pg_catalog.tid AND xmin" + eq + xmin +
			"::pg_catalog.xid AND pg_catalog.pg_relation_filenode(tableoid)" + eq + file + "::pg_catalog.oid)"
	}
	want := "(SELECT d.oid FROM pg_catalog.pg_database d WHERE d.datname" + eq + "pg_catalog.current_database())" + eq +
		"$10::pg_catalog.oid AND (" + version("$2", "$3", "$4", "$5") + " OR " + version("$6", "$7", "$8", "$9") + ")"
	if where != want || !reflect.DeepEqual(args, []any{"x", "10", "(0,1)", "7", "20", "11", "(2,3)", "8", "21", "5"}) {
		t.Fatalf("%s %#v", where, args)
	}
	elsewhere, _ := ParseRowRef("6.11.21.2.3.8")
	if where, args := rowRefCondition([]RowRef{first, elsewhere}, []any{"x"}); where != "false" || len(args) != 1 {
		t.Fatalf("two databases: %s %#v", where, args)
	}
}

func text(value string) *string { return &value }

func TestChangedColumns(t *testing.T) {
	columns := []ColumnDetail{{Name: "id"}, {Name: "a", Editable: true}, {Name: "b", Editable: true}}
	got, err := changedColumns(columns, []RowChange{{Set: map[string]*string{"b": nil}}, {Set: map[string]*string{"a": text("1"), "b": text("2")}}})
	if err != nil || !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("got %v %v", got, err)
	}
	for _, name := range []string{"id", "missing"} {
		_, err := changedColumns(columns, []RowChange{{Set: map[string]*string{"a": nil}}, {Set: map[string]*string{name: text("canary")}}})
		var refused RowRefusal
		if !errors.As(err, &refused) || refused.Fields["1."+name] != reasonNotEditable || strings.Contains(refused.Message, "canary") {
			t.Fatalf("%s = %#v", name, err)
		}
	}
}

func TestServiceRowChangesRespectTheGuards(t *testing.T) {
	ref := memoryRowRef(0)
	change := []RowChange{{Ref: ref, Set: map[string]*string{"name": text("b")}}}
	calls := map[string]func(*Service, string, string, string) error{
		"insert": func(s *Service, d, sc, tb string) error {
			_, err := s.InsertRow(context.Background(), d, sc, tb, map[string]*string{"name": nil})
			return err
		},
		"update": func(s *Service, d, sc, tb string) error {
			_, err := s.UpdateRows(context.Background(), d, sc, tb, change)
			return err
		},
		"delete": func(s *Service, d, sc, tb string) error {
			_, err := s.DeleteRowVersions(context.Background(), d, sc, tb, []RowRef{ref})
			return err
		},
		"truncate": func(s *Service, d, sc, tb string) error {
			return s.TruncateTable(context.Background(), d, sc, tb)
		},
	}
	for name, call := range calls {
		cat := itemsCatalog()
		cat.TableData["project_a.public.ext"] = MemoryTable{Extension: true, Columns: []string{"name"}}
		svc := signedIn(cat, NewPolicy(config.Config{PostgresDatabase: "postgres"}))
		if err := call(svc, "project_a", "public", "items"); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err := call(svc, "project_a", "public", "ext"); !errors.Is(err, ErrProtected) {
			t.Errorf("%s extension table: %v", name, err)
		}
		cat.LastChangeKey, cat.LastDeleteRefs, cat.LastTruncateTable = "", nil, ""
		for _, path := range [][3]string{
			{"postgres", "public", "items"},
			{"project_a", "pg_catalog", "pg_class"},
			{"project_a", "information_schema", "tables"},
			{"missing", "public", "items"},
			{"project_a", "public", "missing"},
		} {
			if err := call(svc, path[0], path[1], path[2]); !errors.Is(err, ErrNotFound) {
				t.Errorf("%s %v: %v", name, path, err)
			}
		}
		if err := call(svc, "project_a", "public", "bad-name"); !errors.Is(err, ErrInvalidIdentifier) {
			t.Errorf("%s invalid name: %v", name, err)
		}
		if cat.LastChangeKey != "" || cat.LastDeleteRefs != nil || cat.LastTruncateTable != "" {
			t.Errorf("%s reached PostgreSQL for a refused path", name)
		}

		unlock, err := svc.lock(context.Background(), mutationDrop, databaseResource("project_a"))
		if err != nil {
			t.Fatal(err)
		}
		if err := call(svc, "project_a", "public", "items"); !errors.Is(err, ErrOperationInProgress) {
			t.Errorf("%s during a drop: %v", name, err)
		}
		unlock()
		if len(svc.held) != 0 {
			t.Errorf("%s left a lock: %v", name, svc.held)
		}
	}
}

func TestServiceRowChangesMapUnknownErrors(t *testing.T) {
	cat := itemsCatalog()
	cat.ChangeErr = errors.New("postgresql://canary:secret@127.0.0.1/db")
	svc := signedIn(cat, NewPolicy(config.Config{}))
	if _, err := svc.InsertRow(context.Background(), "project_a", "public", "items", nil); err != ErrUnavailable {
		t.Fatalf("err = %v", err)
	}
}

func TestReadOnlyAndTimeoutsAreNamed(t *testing.T) {
	fail := func(code string) error { return fmt.Errorf("exec: %w", &pgconn.PgError{Code: code, Message: "canary"}) }
	for name, tc := range map[string]struct{ got, want error }{
		"save":           {refusal{current: -1}.explain(context.Background(), fail("25006")), MutationBlocked{Message: changeReadOnlyMessage}},
		"delete":         {mapDeleteRowsError(fail("25006")), MutationBlocked{Message: deleteReadOnlyMessage}},
		"truncate":       {mapTruncateError(fail("25006")), MutationBlocked{Message: truncateReadOnlyMessage}},
		"truncate, slow": {mapTruncateError(fail("57014")), MutationBlocked{Message: truncateTooSlowMessage}},
	} {
		if tc.got != tc.want {
			t.Errorf("%s = %v", name, tc.got)
		}
	}
}

func TestAnUnknownOutcomeIsNotNothingSaved(t *testing.T) {
	for name, err := range map[string]error{
		"save":           refusal{}.explain(context.Background(), errOutcomeUnknown),
		"delete":         mapDeleteRowsError(errOutcomeUnknown),
		"truncate table": mapTruncateTableError(errOutcomeUnknown),
		"truncate":       mapTruncateError(errOutcomeUnknown),
	} {
		var unknown OutcomeUnknown
		if err = mapCatalogError(err); !errors.As(err, &unknown) || !strings.Contains(unknown.Message, "may have been") || !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s = %v", name, err)
		}
	}
	for name, err := range map[string]error{
		"save":           refusal{}.explain(context.Background(), ErrUnavailable),
		"delete":         mapDeleteRowsError(ErrUnavailable),
		"truncate table": mapTruncateTableError(ErrUnavailable),
		"truncate":       mapTruncateError(ErrUnavailable),
	} {
		if err != ErrUnavailable {
			t.Errorf("%s without an answer = %v", name, err)
		}
	}
}

func TestPlannedRowsStayANumber(t *testing.T) {
	for raw, want := range map[string]int64{
		"0": 0, "12": 12, "9007199254740991": maxEstimate, "9223372036854775808": maxEstimate, "1" + strings.Repeat("0", 100): maxEstimate,
	} {
		got, err := plannedRows([]byte(`[{"Plan":{"Plan Rows":` + raw + `}}]`))
		if err != nil || got != want {
			t.Errorf("%s = %d, %v", raw, got, err)
		}
	}
	for _, raw := range []string{`[{"Plan":{"Plan Rows":-1}}]`, `[]`, `[{"Plan":{"Plan Rows":NaN}}]`} {
		if _, err := plannedRows([]byte(raw)); err == nil {
			t.Errorf("%s was accepted", raw)
		}
	}
}
