package integration

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
)

type liveRowPage struct {
	Columns []string                     `json:"columns"`
	Rows    []map[string]json.RawMessage `json:"rows"`
}

// TestLiveRowKeysRoundTrip takes every key exactly as the API shows it, sends it
// back through the HTTP delete, and requires that this one row disappears. The
// integers sit next to a neighbour that float64 rounding would hit instead.
func TestLiveRowKeysRoundTrip(t *testing.T) {
	h, cookie, csrf, host, port, _ := buildLivePostgresHTTPServer(t, "", nil)
	pg := openLiveAdmin(t, false)
	suffix := liveSuffix(t)
	name, owner := "rows_"+suffix, "app_rows_"+suffix
	pg.dropLater(t, []string{name}, []string{owner})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	created, err := pg.svc.Create(ctx, name, owner)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	conn := livePGConn(t, host, port, name, owner, created.Password)
	mustExec(t, conn, `CREATE TYPE mood AS ENUM ('ok', 'bad', 'odd')`)

	for i, tc := range []struct {
		pgType string
		values []string
		shown  string
	}{
		{"int8", []string{"9007199254740992", "9007199254740993", "9007199254740994"}, `"9007199254740993"`},
		{"int8", []string{"-9007199254740993", "-9007199254740992", "9223372036854775807"}, `"-9007199254740992"`},
		{"int8", []string{"1", "9007199254740991", "3"}, `9007199254740991`},
		{"int4", []string{"1", "2", "3"}, `2`},
		{"int2", []string{"1", "2", "3"}, `2`},
		{"numeric", []string{"12345678901234567890.123456789", "12345678901234567890.12345679", "0.1"}, `"12345678901234567890.12345679"`},
		{"numeric(6,2)", []string{"1.50", "1.51", "2.00"}, `"1.51"`},
		{"uuid", []string{"'0b5c4a2e-0000-4000-8000-000000000001'", "'0b5c4a2e-0000-4000-8000-000000000002'", "'0b5c4a2e-0000-4000-8000-000000000003'"}, `"0b5c4a2e-0000-4000-8000-000000000002"`},
		{"text", []string{"'a'", "'it''s \"q\" ü'", "'c'"}, `"it's \"q\" ü"`},
		{"varchar(20)", []string{"'1'", "'01'", "'true'"}, `"01"`},
		{"timestamptz", []string{"'2026-08-26T05:00:00.123456+02'", "'2026-08-26T05:00:00.123457+02'", "'2026-01-01Z'"}, `"2026-08-26T03:00:00.123457Z"`},
		{"timestamp", []string{"'2026-08-26T05:00:00.123456'", "'2026-08-26T05:00:00.123457'", "'2026-01-01'"}, `"2026-08-26T05:00:00.123457"`},
		{"date", []string{"'2026-08-26'", "'2026-08-27'", "'2026-08-28'"}, `"2026-08-27"`},
		{"time", []string{"'01:02:03'", "'01:02:04'", "'05:00'"}, `"01:02:04"`},
		{"interval", []string{"'1 day'", "'2 days 03:00'", "'1 month'"}, `"2 days 03:00:00"`},
		{"boolean", []string{"true", "false"}, `false`},
		{"float8", []string{"0.1", "0.30000000000000004", "1e300"}, `0.30000000000000004`},
		{"real", []string{"0.1", "0.2", "0.3"}, `0.2`},
		{"bytea", []string{"'\\x00'", "'\\x00ff'", "'\\x01'"}, `"\\x00ff"`},
		{"inet", []string{"'10.0.0.1'", "'10.0.0.2'", "'10.0.0.0/8'"}, `"10.0.0.2/32"`},
		{"mood", []string{"'ok'", "'bad'", "'odd'"}, `"bad"`},
		{"int4[]", []string{"'{1}'", "'{1,2}'", "'{2}'"}, `"{1,2}"`},
	} {
		t.Run(fmt.Sprintf("%02d_%s", i, tc.pgType), func(t *testing.T) {
			table := fmt.Sprintf("t%d", i)
			mustExec(t, conn, "CREATE TABLE public."+table+" (k "+tc.pgType+" PRIMARY KEY, n int)")
			for n, value := range tc.values {
				mustExec(t, conn, fmt.Sprintf("INSERT INTO public.%s VALUES (%s, %d)", table, value, n))
			}
			path := "/api/v1/postgres/databases/" + name + "/tables/public/" + table + "/rows"
			rec := liveAuthed(t, h, http.MethodGet, path, cookie, csrf, "")
			if rec.Code != http.StatusOK {
				t.Fatalf("rows status %d: %s", rec.Code, rec.Body.String())
			}
			var page liveRowPage
			if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
			var key string
			for _, row := range page.Rows {
				if string(row["n"]) == "1" {
					key = string(row["k"])
				}
			}
			if key == "" || (tc.shown != "" && key != tc.shown) {
				t.Fatalf("shown key = %s want %s", key, tc.shown)
			}
			body := `{"table_confirmation":"` + table + `","owner_password":"` + liveOwnerPassword + `","primary_key_values":[` + key + `]}`
			rec = liveAuthed(t, h, http.MethodDelete, path, cookie, csrf, body)
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"deleted":1`) {
				t.Fatalf("delete status %d: %s", rec.Code, rec.Body.String())
			}
			left := queryStrings(t, conn, "SELECT n::text FROM public."+table+" ORDER BY n")
			for _, n := range left {
				if n == "1" {
					t.Fatalf("wrong row deleted, left %v", left)
				}
			}
			if len(left) != len(tc.values)-1 {
				t.Fatalf("left %v", left)
			}
		})
	}

	t.Run("statuses", func(t *testing.T) {
		mustExec(t, conn, "CREATE TABLE public.parent (id int8 PRIMARY KEY); INSERT INTO public.parent VALUES (1)")
		mustExec(t, conn, "CREATE TABLE public.child (id int REFERENCES public.parent); INSERT INTO public.child VALUES (1)")
		path := "/api/v1/postgres/databases/" + name + "/tables/public/parent/rows"
		for value, want := range map[string]string{
			`"abc"`:                  `"code":"validation_error"`,
			`99999999999999999999`:   `"code":"validation_error"`,
			`1`:                      `"code":"conflict"`,
			`{"a":1}`:                `"code":"validation_error"`,
			`null`:                   `"code":"validation_error"`,
			`"1; DROP TABLE parent"`: `"code":"validation_error"`,
		} {
			rec := liveAuthed(t, h, http.MethodDelete, path, cookie, csrf, `{"table_confirmation":"parent","owner_password":"`+liveOwnerPassword+`","primary_key_values":[`+value+`]}`)
			if !strings.Contains(rec.Body.String(), want) {
				t.Errorf("%s: status %d: %s", value, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("json and unsortable first column", func(t *testing.T) {
		mustExec(t, conn, `CREATE TABLE public.docs (body json, extra jsonb, amounts numeric[], at point)`)
		mustExec(t, conn, `INSERT INTO public.docs VALUES ('{"a": [1, "x"]}', '{"n": 9007199254740993}', '{1.5}', '(1,2)')`)
		rec := liveAuthed(t, h, http.MethodGet, "/api/v1/postgres/databases/"+name+"/tables/public/docs/rows", cookie, csrf, "")
		var page liveRowPage
		if err := json.Unmarshal(rec.Body.Bytes(), &page); err != nil || len(page.Rows) != 1 {
			t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
		}
		row := page.Rows[0]
		if string(row["body"]) != `"{\"a\": [1, \"x\"]}"` || string(row["extra"]) != `"{\"n\": 9007199254740993}"` || string(row["amounts"]) != `"{1.5}"` || string(row["at"]) != `"(1,2)"` {
			t.Fatalf("row = %s", rec.Body.String())
		}
	})
}

// TestLiveTruncateLeavesExtensionTables attaches a disposable table to an
// installed extension, as PostGIS does with spatial_ref_sys, and checks that it is
// listed for browsing but neither truncated nor open to row delete.
func TestLiveTruncateLeavesExtensionTables(t *testing.T) {
	pg := openLiveAdmin(t, true)
	suffix := liveSuffix(t)
	name, owner := "trunc_"+suffix, "app_trunc_"+suffix
	pg.dropLater(t, []string{name}, []string{owner})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	created, err := pg.svc.Create(ctx, name, owner)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	conn := livePGConn(t, pg.host, pg.port, name, owner, created.Password)
	mustExec(t, conn, `
CREATE EXTENSION hstore;
CREATE TABLE ext_config (id int PRIMARY KEY);
INSERT INTO ext_config VALUES (1);
CREATE TABLE a (id serial PRIMARY KEY);
CREATE TABLE b (id int PRIMARY KEY, a_id int REFERENCES a);
CREATE TABLE p (id int GENERATED ALWAYS AS IDENTITY, at date, PRIMARY KEY (id, at)) PARTITION BY RANGE (at);
CREATE TABLE p1 PARTITION OF p FOR VALUES FROM ('2026-01-01') TO ('2027-01-01');
INSERT INTO a DEFAULT VALUES; INSERT INTO b VALUES (1, 1); INSERT INTO p (at) VALUES ('2026-02-02');`)
	super := livePGConn(t, pg.host, pg.port, name, "postgres", livePGPassword(t, livePasswordFile(t)))
	mustExec(t, super, "ALTER EXTENSION hstore ADD TABLE ext_config")

	tables, err := pg.svc.Tables(ctx, name)
	if err != nil || len(tables.Tables) != 5 {
		t.Fatalf("tables = %+v %v", tables, err)
	}
	page, err := pg.svc.Rows(ctx, name, "public", "ext_config", postgresadmin.RowQuery{Limit: 10})
	if err != nil || len(page.Rows) != 1 {
		t.Fatalf("browse = %+v %v", page, err)
	}
	if _, err := pg.svc.DeleteRows(ctx, name, "public", "ext_config", []any{"1"}); !errors.Is(err, postgresadmin.ErrProtected) {
		t.Fatalf("row delete on an extension table = %v", err)
	}
	result, err := pg.svc.Truncate(ctx, name)
	if err != nil || result.Truncated != 4 || result.TotalTables != 4 {
		t.Fatalf("truncate = %+v %v", result, err)
	}
	counts := queryStrings(t, conn, "SELECT concat_ws(',', (SELECT count(*) FROM ext_config), (SELECT count(*) FROM a), (SELECT count(*) FROM b), (SELECT count(*) FROM p))")
	if counts[0] != "1,0,0,0" {
		t.Fatalf("counts = %v", counts)
	}
	if id := queryStrings(t, conn, "INSERT INTO a DEFAULT VALUES RETURNING id::text"); id[0] != "1" {
		t.Fatalf("identity not restarted: %v", id)
	}

	// An extension table that references a project table blocks the statement.
	mustExec(t, super, "CREATE TABLE ext_ref (a_id int REFERENCES a); ALTER EXTENSION hstore ADD TABLE ext_ref")
	var blocked postgresadmin.MutationBlocked
	if _, err := pg.svc.Truncate(ctx, name); !errors.As(err, &blocked) {
		t.Fatalf("truncate with outside reference = %v", err)
	}
	if left := queryStrings(t, conn, "SELECT count(*)::text FROM a"); left[0] != "1" {
		t.Fatalf("blocked truncate removed rows: %v", left)
	}
}
