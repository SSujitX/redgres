package postgresadmin

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestEncodeCell(t *testing.T) {
	for _, tc := range []struct {
		kind uint32
		text string
		want string
	}{
		{pgtype.BoolOID, "true", `true`},
		{pgtype.BoolOID, "false", `false`},
		{pgtype.Int4OID, "7", `7`},
		{pgtype.Int8OID, "9007199254740991", `9007199254740991`},
		{pgtype.Int8OID, "9007199254740993", `"9007199254740993"`},
		{pgtype.Int8OID, "-9007199254740993", `"-9007199254740993"`},
		{pgtype.Float4OID, "0.1", `0.1`},
		{pgtype.Float8OID, "1e+300", `1e+300`},
		{pgtype.Float8OID, "1e-05", `1e-05`},
		{pgtype.Float8OID, "-0", `"-0"`},
		{pgtype.Float8OID, "NaN", `"NaN"`},
		{pgtype.Float8OID, "-Infinity", `"-Infinity"`},
		{pgtype.NumericOID, "1.50", `"1.50"`},
		{pgtype.ByteaOID, "dead", `"\\xdead"`},
		{pgtype.JSONOID, `{"a": 1, "a": 2}`, `"{\"a\": 1, \"a\": 2}"`},
		{pgtype.TimestampOID, "2026-08-23 12:00:00.5", `"2026-08-23T12:00:00.5"`},
		{pgtype.TimestampOID, "infinity", `"infinity"`},
		{pgtype.TimestampOID, "0044-03-15 00:00:00 BC", `"0044-03-15 00:00:00 BC"`},
		{pgtype.TimestamptzOID, "2026-08-23 12:00:00", `"2026-08-23T12:00:00Z"`},
		{pgtype.TimestamptzOID, "-infinity", `"-infinity"`},
		{pgtype.TimestamptzOID, "0044-03-15 00:00:00 BC", `"0044-03-15 00:00:00+00 BC"`},
		{pgtype.TimestamptzOID, "12026-01-01 00:00:00", `"12026-01-01 00:00:00+00"`},
		{pgtype.TextOID, "2026-08-23 12:00:00", `"2026-08-23 12:00:00"`},
	} {
		got, err := json.Marshal(encodeCell(tc.kind, tc.text))
		if err != nil || string(got) != tc.want {
			t.Errorf("%d %q = %s %v, want %s", tc.kind, tc.text, got, err, tc.want)
		}
	}
}

func TestCutText(t *testing.T) {
	if got, cut := cutCharacters("äöü", 3); cut || got != "äöü" {
		t.Fatalf("three characters in six bytes were cut: %q", got)
	}
	if got, cut := cutCharacters("äöü!", 3); !cut || got != "äöü" {
		t.Fatalf("got %q %v", got, cut)
	}
	if got, cut := cutBytes("äöü", 3); !cut || got != "ä" {
		t.Fatalf("got %q %v", got, cut)
	}
	if got, cut := cutBytes("abc", 3); cut || got != "abc" {
		t.Fatalf("got %q %v", got, cut)
	}
}

func TestCellLimitSharesTheBudget(t *testing.T) {
	if got := cellLimit(maxCellCharacters, maxPageCharacters, 50*100); got != maxCellCharacters {
		t.Fatalf("ordinary page = %d", got)
	}
	if got := cellLimit(maxCellCharacters, maxPageCharacters, 500*30); got >= maxCellCharacters || got%2 != 0 {
		t.Fatalf("wide page = %d", got)
	}
	if got := cellLimit(maxCellCharacters, maxPageCharacters, 500*1600); got != minCellCharacters {
		t.Fatalf("widest page = %d", got)
	}
}

func TestRowSearchClause(t *testing.T) {
	columns := []ColumnDetail{{Name: `na"me`, kind: pgtype.TextOID}, {Name: "id", kind: pgtype.Int4OID}, {Name: "raw", kind: pgtype.ByteaOID}, {Name: "at", kind: pgtype.TimestamptzOID}}
	where, args, err := rowSearchClause(columns, RowQuery{Search: `50%_\`})
	if err != nil || len(args) != 1 || args[0] != `%50\%\_\\%` {
		t.Fatalf("args = %#v %v", args, err)
	}
	if strings.Count(where, "OPERATOR(pg_catalog.~~*) $1") != 3 || !strings.Contains(where, `"na""me"::pg_catalog.text`) || strings.Contains(where, `"raw"`) || !strings.Contains(where, `"at" AT TIME ZONE 'UTC'`) {
		t.Fatalf("where = %s", where)
	}
	where, _, err = rowSearchClause(columns, RowQuery{Search: "a", Column: "id"})
	if err != nil || strings.Count(where, "~~*") != 1 || !strings.Contains(where, `"id"`) {
		t.Fatalf("one column = %s %v", where, err)
	}
	for _, column := range []string{"raw", "missing"} {
		if _, _, err := rowSearchClause(columns, RowQuery{Search: "a", Column: column}); err == nil {
			t.Fatalf("column %s was accepted", column)
		}
	}
	if where, _, _ := rowSearchClause(columns[2:3], RowQuery{Search: "a"}); where != " WHERE false" {
		t.Fatalf("only bytea = %q", where)
	}
}

func TestRowOrderClause(t *testing.T) {
	columns := []ColumnDetail{{Name: "doc", Nullable: true}, {Name: "id", Sortable: true}, {Name: "at", Sortable: true, Nullable: true}}
	for _, tc := range []struct {
		query RowQuery
		want  string
	}{
		{RowQuery{}, ` ORDER BY t."id", tableoid, ctid`},
		{RowQuery{Sort: "at"}, ` ORDER BY t."at", tableoid, ctid`},
		{RowQuery{Sort: "at", Descending: true}, ` ORDER BY t."at" DESC NULLS LAST, tableoid, ctid`},
		{RowQuery{Sort: "id", Descending: true}, ` ORDER BY t."id" DESC, tableoid, ctid`},
	} {
		if got, err := rowOrderClause("t", columns, tc.query); err != nil || got != tc.want {
			t.Errorf("%+v = %q %v", tc.query, got, err)
		}
	}
	for _, name := range []string{"doc", "missing", `id"; DROP TABLE t; --`} {
		if _, err := rowOrderClause("t", columns, RowQuery{Sort: name}); err == nil {
			t.Errorf("sort by %q was accepted", name)
		}
	}
	if got, _ := rowOrderClause("t", columns[:1], RowQuery{}); got != " ORDER BY tableoid, ctid" {
		t.Errorf("nothing sortable = %q", got)
	}
}
