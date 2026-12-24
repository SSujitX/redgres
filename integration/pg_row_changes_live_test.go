package integration

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/jackc/pgx/v5"
)

// liveTables is one project database behind the HTTP API, with the connection
// of an application beside it.
type liveTables struct {
	h            http.Handler
	cookie, csrf string
	host, port   string
	database     string
	owner, pass  string
	app          *pgx.Conn
}

type liveColumn struct {
	Name       string `json:"name"`
	Type       string `json:"type"`
	Nullable   bool   `json:"nullable"`
	HasDefault bool   `json:"has_default"`
	PrimaryKey bool   `json:"primary_key"`
	Editable   bool   `json:"editable"`
	Sortable   bool   `json:"sortable"`
}

type livePage struct {
	Columns       []string                     `json:"columns"`
	ColumnDetails []liveColumn                 `json:"column_details"`
	Rows          []map[string]json.RawMessage `json:"rows"`
	Refs          []string                     `json:"refs"`
	Cut           [][]string                   `json:"cut"`
	Total         int64                        `json:"total"`
	TotalExact    bool                         `json:"total_exact"`
}

type liveError struct {
	Error struct {
		Code    string            `json:"code"`
		Message string            `json:"message"`
		Fields  map[string]string `json:"fields"`
	} `json:"error"`
}

func openLiveTables(t *testing.T, prefix string) liveTables {
	t.Helper()
	h, cookie, csrf, host, port, _ := buildLivePostgresHTTPServer(t, "", nil)
	// The restricted administrator is what the installer sets up.
	pg := openLiveAdmin(t, true)
	suffix := liveSuffix(t)
	name, owner := prefix+"_"+suffix, "app_"+prefix+"_"+suffix
	pg.dropLater(t, []string{name}, []string{owner})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	created, err := pg.svc.Create(ctx, name, owner)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	return liveTables{
		h: h, cookie: cookie, csrf: csrf, host: host, port: port, database: name, owner: owner, pass: created.Password,
		app: livePGConn(t, host, port, name, owner, created.Password),
	}
}

func (l liveTables) call(t *testing.T, method, table, rest, body string) *httptest.ResponseRecorder {
	t.Helper()
	return liveAuthed(t, l.h, method, "/api/v1/postgres/databases/"+l.database+"/tables/public/"+table+rest, l.cookie, l.csrf, body)
}

func (l liveTables) page(t *testing.T, table, query string) livePage {
	t.Helper()
	rec := l.call(t, http.MethodGet, table, "/rows"+query, "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%s%s = %d %s", table, query, rec.Code, rec.Body.String())
	}
	var page livePage
	decodeBody(t, rec, &page)
	if len(page.Refs) != len(page.Rows) || len(page.Cut) != len(page.Rows) {
		t.Fatalf("%d rows, %d refs, %d cut", len(page.Rows), len(page.Refs), len(page.Cut))
	}
	return page
}

type liveChange struct {
	Ref string             `json:"ref"`
	Set map[string]*string `json:"set"`
}

func jsonOf(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func (l liveTables) patch(t *testing.T, table string, changes ...liveChange) *httptest.ResponseRecorder {
	t.Helper()
	return l.call(t, http.MethodPatch, table, "/rows", jsonOf(t, map[string]any{"owner_password": liveOwnerPassword, "changes": changes}))
}

func (l liveTables) insert(t *testing.T, table string, values map[string]*string) *httptest.ResponseRecorder {
	t.Helper()
	return l.call(t, http.MethodPost, table, "/rows", jsonOf(t, map[string]any{"values": values}))
}

func (l liveTables) remove(t *testing.T, table string, refs ...string) *httptest.ResponseRecorder {
	t.Helper()
	return l.call(t, http.MethodDelete, table, "/rows", jsonOf(t, map[string]any{"owner_password": liveOwnerPassword, "table_confirmation": table, "refs": refs}))
}

func (l liveTables) one(t *testing.T, sql string, args ...any) string {
	t.Helper()
	got := queryStrings(t, l.app, sql, args...)
	if len(got) != 1 {
		t.Fatalf("%s = %v", sql, got)
	}
	return got[0]
}

// second opens another application session.
func (l liveTables) second(t *testing.T) *pgx.Conn {
	t.Helper()
	return livePGConn(t, l.host, l.port, l.database, l.owner, l.pass)
}

func str(value string) *string { return &value }

func want(t *testing.T, what string, rec *httptest.ResponseRecorder, status int) {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("%s = %d %s", what, rec.Code, rec.Body.String())
	}
}

func wantRefused(t *testing.T, what string, rec *httptest.ResponseRecorder, fields map[string]string, secrets ...string) {
	t.Helper()
	var got liveError
	decodeBody(t, rec, &got)
	if rec.Code != http.StatusBadRequest || got.Error.Code != "validation_error" || fmt.Sprint(got.Error.Fields) != fmt.Sprint(fields) {
		t.Errorf("%s = %d %+v, want %v", what, rec.Code, got.Error, fields)
	}
	for field := range fields {
		_, column, _ := strings.Cut(field, ".")
		if !strings.Contains(got.Error.Message, column) {
			t.Errorf("%s does not name %s: %s", what, column, got.Error.Message)
		}
	}
	for _, secret := range append(secrets, "violates", "constraint", "syntax", "SQLSTATE") {
		if strings.Contains(rec.Body.String(), secret) {
			t.Errorf("%s repeats %q: %s", what, secret, rec.Body.String())
		}
	}
}

func wantConflict(t *testing.T, what string, rec *httptest.ResponseRecorder, message string) {
	t.Helper()
	var got liveError
	decodeBody(t, rec, &got)
	if rec.Code != http.StatusConflict || got.Error.Code != "conflict" || !strings.Contains(got.Error.Message, message) {
		t.Errorf("%s = %d %+v, want %q", what, rec.Code, got.Error, message)
	}
}

// cellText is what the page sends back for a cell it did not change.
func cellText(t *testing.T, cell json.RawMessage) *string {
	t.Helper()
	if string(cell) == "null" {
		return nil
	}
	var text string
	if json.Unmarshal(cell, &text) == nil {
		return &text
	}
	// A browser reads a number as a double and prints it again.
	var number float64
	if json.Unmarshal(cell, &number) == nil {
		text = jsonOf(t, number)
		return &text
	}
	text = string(cell)
	return &text
}

// TestLiveRowValuesRoundTrip sends every cell back exactly as it was shown and
// requires that PostgreSQL ends up with the identical value.
func TestLiveRowValuesRoundTrip(t *testing.T) {
	l := openLiveTables(t, "types")
	mustExec(t, l.app, `
CREATE TYPE mood AS ENUM ('ok', 'very bad', 'it''s');
CREATE DOMAIN amount AS numeric(12,3) CHECK (VALUE > 0);
CREATE TYPE pair AS (a int, b text)`)
	// These settings of a project database must not change what Redgres shows.
	mustExec(t, l.app, `
ALTER DATABASE `+l.database+` SET timezone = 'Asia/Kolkata';
ALTER DATABASE `+l.database+` SET datestyle = 'German, DMY';
ALTER DATABASE `+l.database+` SET intervalstyle = 'iso_8601';
ALTER DATABASE `+l.database+` SET extra_float_digits = -5;
ALTER DATABASE `+l.database+` SET bytea_output = 'escape'`)
	for i, tc := range []struct {
		pgType string
		values []string
		shown  string
	}{
		{"int2", []string{"-32768", "7"}, `7`},
		{"int4", []string{"2147483647", "0"}, `0`},
		{"int8", []string{"9007199254740991", "9223372036854775807", "-9007199254740993"}, `"-9007199254740993"`},
		{"numeric", []string{"12345678901234567890.1234567890", "'NaN'", "1.50"}, `"1.50"`},
		{"numeric(6,2)", []string{"9999.99", "0.10"}, `"0.10"`},
		{"money", []string{"'1234.56'", "'-0.01'"}, ``},
		{"real", []string{"3.4028235e38", "1e-45", "'NaN'", "0.1"}, `0.1`},
		{"float8", []string{"0.30000000000000004", "1e300", "'-Infinity'", "'Infinity'", "'-0'", "5e-324", "'NaN'"}, `"NaN"`},
		{"bool", []string{"true", "false"}, `false`},
		{"text", []string{"''", "'it''s \"q\" \\ back'", "E'two\\nlines\\ttab\\r\\n'", "' padded '", "'NULL'", "'ünïcødé 🙂 日本'"}, `"ünïcødé 🙂 日本"`},
		{"varchar(5)", []string{"'abcde'", "'日本語日本'"}, `"日本語日本"`},
		{"char(4)", []string{"'ab'", "'abcd'"}, `"abcd"`},
		{`"char"`, []string{"'x'"}, `"x"`},
		{"name", []string{"'some_name'"}, `"some_name"`},
		{"json", []string{`'{"a": 1, "a": 2,  "n": 12345678901234567890.10}'`, `'null'`, `'"text"'`}, `"\"text\""`},
		{"jsonb", []string{`'{"b": 1, "a": 12345678901234567890.10}'`, `'[]'`}, `"[]"`},
		{"xml", []string{`'<a b="1">x</a>'`}, ``},
		{"uuid", []string{"'0b5c4a2e-0000-4000-8000-000000000001'"}, `"0b5c4a2e-0000-4000-8000-000000000001"`},
		{"date", []string{"'2026-02-03'::date", "'infinity'", "'0044-03-15 BC'::date", "'12026-01-01'::date"}, ``},
		{"time", []string{"'01:02:03.000004'", "'24:00'"}, ``},
		{"timetz", []string{"'01:02:03+05:30'"}, `"01:02:03+05:30"`},
		{"timestamp", []string{"'infinity'", "'-infinity'", "'0044-03-15 01:02:03 BC'::timestamp", "'12026-01-01'::timestamp", "'2026-02-03 04:05:06.7'::timestamp"}, `"2026-02-03T04:05:06.7"`},
		{"timestamptz", []string{"'infinity'", "'0044-03-15 01:02:03+00 BC'::timestamptz", "'12026-01-01 00:00+00'::timestamptz", "'2026-02-03 04:05:06.789012+02'::timestamptz"}, `"2026-02-03T02:05:06.789012Z"`},
		{"interval", []string{"'1 year 2 mons -3 days 04:05:06.7'", "'-1 day +02:00'", "'0'"}, `"00:00:00"`},
		{"inet", []string{"'10.0.0.1'", "'10.0.0.0/8'", "'::1'"}, `"::1/128"`},
		{"cidr", []string{"'10.0.0.0/8'"}, `"10.0.0.0/8"`},
		{"macaddr", []string{"'08:00:2b:01:02:03'"}, `"08:00:2b:01:02:03"`},
		{"text[]", []string{`ARRAY['a,b', 'q"q', '', NULL, 'NULL', '{}', E'n\nl', '\']`, `'{}'`}, `"{}"`},
		{"int[]", []string{"'{1,NULL,3}'", "'{{1,2},{3,4}}'", "'[0:1]={5,6}'"}, `"[0:1]={5,6}"`},
		{"timestamptz[]", []string{"ARRAY['2026-02-03 04:05:06+02'::timestamptz]"}, ``},
		{"date[]", []string{"ARRAY['2026-02-03'::date]"}, `"{2026-02-03}"`},
		{"float8[]", []string{"'{0.1,NaN}'"}, `"{0.1,NaN}"`},
		{"bytea[]", []string{`ARRAY['\x00ff5c22'::bytea]`}, ``},
		{"bytea", []string{`'\x'`, `'\x00ff5c27'`}, `"\\x00ff5c27"`},
		{"mood", []string{"'ok'", "'it''s'"}, `"it's"`},
		{"mood[]", []string{"'{ok,\"very bad\"}'"}, ``},
		{"amount", []string{"12.5"}, `"12.500"`},
		{"pair", []string{`ROW(1, 'a "b", c')`, `ROW(NULL, '')`}, ``},
		{"int4range", []string{"'[1,5)'", "'empty'", "'(,)'"}, ``},
		{"tstzrange", []string{"'[2026-02-03 00:00+00,infinity)'"}, ``},
		{"bit(3)", []string{"B'101'"}, `"101"`},
		{"varbit", []string{"B'10'"}, `"10"`},
		{"point", []string{"'(1.5,2)'"}, `"(1.5,2)"`},
		{"tsvector", []string{"'a:1 b:2A'"}, ``},
		{"oid", []string{"4294967295"}, ``},
	} {
		t.Run(fmt.Sprintf("%02d_%s", i, strings.Trim(tc.pgType, `"`)), func(t *testing.T) {
			table := fmt.Sprintf("t%d", i)
			mustExec(t, l.app, "SET datestyle = 'ISO, YMD'; SET extra_float_digits = 1; CREATE TABLE "+table+" (n int, v "+tc.pgType+", copy "+tc.pgType+")")
			for n, value := range tc.values {
				mustExec(t, l.app, fmt.Sprintf("INSERT INTO %s VALUES (%d, %s, %s)", table, n, value, value))
			}
			mustExec(t, l.app, fmt.Sprintf("INSERT INTO %s VALUES (%d)", table, len(tc.values)))
			page := l.page(t, table, "?sort=n")
			if last := string(page.Rows[len(tc.values)-1]["v"]); tc.shown != "" && last != tc.shown {
				t.Errorf("shown %s, want %s", last, tc.shown)
			}
			if string(page.Rows[len(tc.values)]["v"]) != "null" {
				t.Errorf("NULL shown as %s", page.Rows[len(tc.values)]["v"])
			}
			var changes []liveChange
			for n, row := range page.Rows {
				changes = append(changes, liveChange{Ref: page.Refs[n], Set: map[string]*string{"v": cellText(t, row["v"])}})
			}
			want(t, "save", l.patch(t, table, changes...), http.StatusOK)
			// The binary form sees what the text form might hide.
			send := "record_send(ROW(v)) IS NOT DISTINCT FROM record_send(ROW(copy))"
			if tc.pgType == "tsvector" {
				send = "v IS NOT DISTINCT FROM copy"
			}
			if wrong := queryStrings(t, l.app, "SELECT n::text || ': ' || v::text || ' <> ' || copy::text FROM "+table+" WHERE NOT ("+send+") OR (v IS NULL) <> (copy IS NULL)"); len(wrong) != 0 {
				t.Errorf("changed on the way: %v", wrong)
			}
			// The same text finds the row again and also makes a new one.
			set := map[string]*string{"n": str("100"), "v": cellText(t, page.Rows[0]["v"])}
			want(t, "insert", l.insert(t, table, set), http.StatusCreated)
			if got := l.one(t, "SELECT count(*)::text FROM "+table+" a JOIN "+table+" b ON a.n = 0 AND b.n = 100 AND record_send(ROW(a.v)) = record_send(ROW(b.v))"); got != "1" {
				t.Errorf("inserted value differs")
			}
		})
	}
}

func TestLiveRowReading(t *testing.T) {
	l := openLiveTables(t, "read")
	mustExec(t, l.app, `
CREATE TABLE notes (doc json, id int, body text, raw bytea, at timestamptz);
INSERT INTO notes SELECT NULL, g % 3, 'row ' || g, '\xab', '2026-01-01Z' FROM generate_series(1, 30) g;
INSERT INTO notes (id, body) VALUES (NULL, '50% off_now \ ok'), (NULL, 'Ünï');
CREATE TABLE only_raw (raw bytea); INSERT INTO only_raw VALUES ('\xab');
CREATE TABLE "Account" (id int PRIMARY KEY, "Full Name" text, "a""b" int, "order" text, tag text COLLATE "C");
INSERT INTO "Account" VALUES (1, 'x', 5, 'z', 'T');
CREATE COLLATION folded (provider = icu, locale = 'und-u-ks-level2', deterministic = false);
CREATE TABLE soft (word text COLLATE folded); INSERT INTO soft VALUES ('Word')`)

	t.Run("pages neither repeat nor skip rows", func(t *testing.T) {
		for _, query := range []string{"?", "?sort=id&", "?sort=id&dir=desc&", "?sort=at&dir=desc&"} {
			seen := map[string]bool{}
			for offset := 0; offset < 32; offset += 7 {
				for _, ref := range l.page(t, "notes", fmt.Sprintf("%slimit=7&offset=%d", query, offset)).Refs {
					if seen[ref] {
						t.Fatalf("%s repeats %s", query, ref)
					}
					seen[ref] = true
				}
			}
			if len(seen) != 32 {
				t.Fatalf("%s returned %d rows", query, len(seen))
			}
		}
		for _, dir := range []string{"asc", "desc"} {
			rows := l.page(t, "notes", "?sort=id&dir="+dir).Rows
			if string(rows[31]["id"]) != "null" || string(rows[30]["id"]) != "null" || string(rows[0]["id"]) == "null" {
				t.Fatalf("%s does not end with NULL", dir)
			}
		}
	})
	t.Run("search", func(t *testing.T) {
		for query, total := range map[string]int64{
			"q=row+1": 11, "q=ROW+1": 11, "q=%25": 1, "q=f_n": 1, "q=" + url.QueryEscape(`\`): 1, "q=ünï": 1,
			"q=2026-01": 30, "q=2026&column=body": 0, "q=2&column=id": 10, "q=ab": 0,
		} {
			if page := l.page(t, "notes", "?"+query); page.Total != total || !page.TotalExact {
				t.Errorf("%s = %d, want %d", query, page.Total, total)
			}
		}
		if page := l.page(t, "only_raw", "?q=ab"); page.Total != 0 {
			t.Errorf("bytea was searched: %d", page.Total)
		}
		if page := l.page(t, "soft", "?q=wor&sort=word"); page.Total != 1 {
			t.Errorf("nondeterministic collation = %d", page.Total)
		}
		for _, bad := range []string{"?sort=doc", "?sort=nope", "?q=a&column=raw"} {
			want(t, bad, l.call(t, http.MethodGet, "notes", "/rows"+bad, ""), http.StatusBadRequest)
		}
	})
	t.Run("names", func(t *testing.T) {
		page := l.page(t, "Account", "?q=5&column="+url.QueryEscape(`a"b`)+"&sort="+url.QueryEscape("Full Name"))
		if page.Total != 1 || strings.Join(page.Columns, "|") != `id|Full Name|a"b|order|tag` {
			t.Fatalf("page = %+v", page)
		}
		want(t, "update", l.patch(t, "Account", liveChange{page.Refs[0], map[string]*string{"Full Name": str("y"), `a"b`: str("6"), "order": nil}}), http.StatusOK)
		want(t, "insert", l.insert(t, "Account", map[string]*string{"id": str("2"), "Full Name": str("new")}), http.StatusCreated)
		if got := l.one(t, `SELECT string_agg(concat_ws(',', id, "Full Name", "a""b", "order", tag), ';' ORDER BY id) FROM "Account"`); got != "1,y,6,T;2,new" {
			t.Fatalf("rows = %s", got)
		}
	})
	t.Run("long values are cut", func(t *testing.T) {
		mustExec(t, l.app, `
CREATE TABLE long (id int, a text, b bytea, c json, d text);
INSERT INTO long VALUES (1, repeat('ü', 2000), decode(repeat('ab', 999), 'hex'), '"x"', 'short'),
	(2, repeat('ü', 2001), decode(repeat('ab', 1000), 'hex'), to_json(repeat('j', 300000)), repeat('d', 262144)),
	(3, repeat('ü', 131073), decode(repeat('ab', 300000), 'hex'), NULL, NULL)`)
		page := l.page(t, "long", "?sort=id")
		if fmt.Sprint(page.Cut) != "[[] [a b c d] [a b]]" {
			t.Fatalf("cut = %v", page.Cut)
		}
		if a := cellText(t, page.Rows[1]["a"]); len([]rune(*a)) != 2000 {
			t.Errorf("a has %d characters", len([]rune(*a)))
		}
		if b := cellText(t, page.Rows[1]["b"]); len(*b) != 2000 || (len(*b)-2)%2 != 0 {
			t.Errorf("b has %d characters", len(*b))
		}
		for i, cut := range []string{"[]", "[c]", "[a b]"} {
			var row struct {
				ColumnDetails []liveColumn               `json:"column_details"`
				Row           map[string]json.RawMessage `json:"row"`
				Ref           string                     `json:"ref"`
				Cut           []string                   `json:"cut"`
			}
			rec := l.call(t, http.MethodGet, "long", "/row?ref="+page.Refs[i], "")
			want(t, "row", rec, http.StatusOK)
			decodeBody(t, rec, &row)
			if fmt.Sprint(row.Cut) != cut || row.Ref != page.Refs[i] || len(row.ColumnDetails) != 5 {
				t.Errorf("row %d: cut = %v ref %s", i+1, row.Cut, row.Ref)
			}
			if a := cellText(t, row.Row["a"]); len(*a) > 256*1024 {
				t.Errorf("row %d: a has %d bytes", i+1, len(*a))
			}
		}
	})
	t.Run("a big table is not counted", func(t *testing.T) {
		mustExec(t, l.app, `CREATE TABLE big (n int); INSERT INTO big SELECT generate_series(1, 1100000)`)
		page := l.page(t, "big", "?limit=1")
		if page.TotalExact || page.Total < 1_000_000 || page.Total > 1_300_000 {
			t.Errorf("estimate = %d exact %v", page.Total, page.TotalExact)
		}
		if page := l.page(t, "big", "?limit=1&q=1099999"); !page.TotalExact || page.Total != 1 {
			t.Errorf("search = %d exact %v", page.Total, page.TotalExact)
		}
	})
	t.Run("a locked table answers", func(t *testing.T) {
		tx, err := l.app.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = tx.Rollback(context.Background()) }()
		if _, err := tx.Exec(context.Background(), "LOCK TABLE only_raw"); err != nil {
			t.Fatal(err)
		}
		wantConflict(t, "read", l.call(t, http.MethodGet, "only_raw", "/rows", ""), "locked")
		rec := liveAuthed(t, l.h, http.MethodGet, "/api/v1/postgres/databases/"+l.database+"/tables", l.cookie, "", "")
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"only_raw"`) {
			t.Errorf("table list = %d %s", rec.Code, rec.Body.String())
		}
	})
}

// TestLiveRowVersions covers what makes a row addressable: tables without a
// primary key, partitions, and rows that other sessions change.
func TestLiveRowVersions(t *testing.T) {
	l := openLiveTables(t, "vers")
	mustExec(t, l.app, `
CREATE TABLE plain (a int, b text);
INSERT INTO plain VALUES (1, 'same'), (1, 'same'), (2, 'other');
CREATE TABLE twin (a int, b text);
INSERT INTO twin SELECT * FROM plain;
CREATE TABLE pair (org int, id int, v text, PRIMARY KEY (org, id));
INSERT INTO pair VALUES (1, 1, 'a'), (1, 2, 'b');
CREATE TABLE parts (id int, at date, v text, PRIMARY KEY (id, at)) PARTITION BY RANGE (at);
CREATE TABLE parts_a PARTITION OF parts FOR VALUES FROM ('2026-01-01') TO ('2026-07-01');
CREATE TABLE parts_b PARTITION OF parts FOR VALUES FROM ('2026-07-01') TO ('2027-01-01');
INSERT INTO parts VALUES (1, '2026-02-02', 'a'), (2, '2026-08-08', 'b'), (3, '2026-09-09', 'c');
CREATE TABLE tree (id int PRIMARY KEY, parent int REFERENCES tree);
INSERT INTO tree VALUES (1, NULL), (2, 1), (3, 2);
ANALYZE`)

	t.Run("no primary key", func(t *testing.T) {
		page := l.page(t, "plain", "")
		want(t, "update", l.patch(t, "plain", liveChange{page.Refs[1], map[string]*string{"b": str("")}}), http.StatusOK)
		want(t, "delete", l.remove(t, "plain", page.Refs[0]), http.StatusOK)
		if got := l.one(t, "SELECT string_agg(a || ':' || b, ',' ORDER BY a) FROM plain"); got != "1:,2:other" {
			t.Fatalf("plain = %s", got)
		}
	})
	t.Run("a version of another table finds nothing", func(t *testing.T) {
		ref := l.page(t, "twin", "").Refs[2]
		wantConflict(t, "read", l.call(t, http.MethodGet, "plain", "/row?ref="+ref, ""), "changed or was deleted")
		wantConflict(t, "update", l.patch(t, "plain", liveChange{ref, map[string]*string{"b": str("x")}}), "Nothing was saved.")
		wantConflict(t, "delete", l.remove(t, "plain", ref), "No rows were deleted.")
		// Not even through a partition of the same parent.
		inB := l.page(t, "parts_b", "").Refs[0]
		wantConflict(t, "sibling partition", l.patch(t, "parts_a", liveChange{inB, map[string]*string{"v": str("x")}}), "Nothing was saved.")
	})
	t.Run("composite key", func(t *testing.T) {
		page := l.page(t, "pair", "?sort=id")
		want(t, "update", l.patch(t, "pair", liveChange{page.Refs[1], map[string]*string{"v": str("c"), "id": str("9")}}), http.StatusOK)
		want(t, "delete", l.remove(t, "pair", page.Refs[0]), http.StatusOK)
		if got := l.one(t, "SELECT org || ':' || id || ':' || v FROM pair"); got != "1:9:c" {
			t.Fatalf("pair = %s", got)
		}
	})
	t.Run("partitions", func(t *testing.T) {
		page := l.page(t, "parts", "?sort=id")
		// The first row moves into the other partition.
		want(t, "update", l.patch(t, "parts",
			liveChange{page.Refs[0], map[string]*string{"at": str("2026-12-01")}},
			liveChange{page.Refs[1], map[string]*string{"v": str("B")}}), http.StatusOK)
		want(t, "insert", l.insert(t, "parts", map[string]*string{"id": str("4"), "at": str("2026-01-05")}), http.StatusCreated)
		want(t, "delete", l.remove(t, "parts", page.Refs[2], l.page(t, "parts", "?sort=id").Refs[0]), http.StatusOK)
		if got := l.one(t, "SELECT string_agg(tableoid::regclass || ':' || id, ',' ORDER BY id) FROM parts"); got != "parts_b:2,parts_a:4" {
			t.Fatalf("parts = %s", got)
		}
		wantRefused(t, "no partition", l.insert(t, "parts", map[string]*string{"id": str("5"), "at": str("2030-01-01")}), map[string]string{"0.at": "check"}, "2030")
		wantRefused(t, "key of a partition", l.insert(t, "parts", map[string]*string{"id": str("4"), "at": str("2026-01-05")}), map[string]string{"0.id": "unique", "0.at": "unique"}, "2026")
		wantRefused(t, "null in a partition", l.insert(t, "parts", map[string]*string{"id": nil, "at": str("2026-01-05")}), map[string]string{"0.id": "required"})
	})
	t.Run("rows that reference each other leave together", func(t *testing.T) {
		page := l.page(t, "tree", "?sort=id")
		wantConflict(t, "parent alone", l.remove(t, "tree", page.Refs[0]), "reference")
		want(t, "all", l.remove(t, "tree", page.Refs...), http.StatusOK)
	})
	t.Run("changed and deleted by another session", func(t *testing.T) {
		mustExec(t, l.app, "TRUNCATE plain; INSERT INTO plain VALUES (1, 'a'), (2, 'b'), (3, 'c')")
		page := l.page(t, "plain", "?sort=a")
		mustExec(t, l.app, "UPDATE plain SET b = 'theirs' WHERE a = 2; DELETE FROM plain WHERE a = 3")
		mine := func(i int) liveChange { return liveChange{page.Refs[i], map[string]*string{"b": str("mine")}} }
		wantConflict(t, "changed", l.patch(t, "plain", mine(0), mine(1)), "A row changed or was deleted since you loaded it. Nothing was saved. Discard your changes to see the rows as they are now.")
		wantConflict(t, "deleted", l.patch(t, "plain", mine(0), mine(2)), "A row changed or was deleted since you loaded it. Nothing was saved. Discard your changes to see the rows as they are now.")
		wantConflict(t, "delete", l.remove(t, "plain", page.Refs[0], page.Refs[1]), "No rows were deleted.")
		wantConflict(t, "read", l.call(t, http.MethodGet, "plain", "/row?ref="+page.Refs[1], ""), "changed or was deleted")
		// Even an update that keeps every value is another version.
		mustExec(t, l.app, "UPDATE plain SET b = b WHERE a = 1")
		wantConflict(t, "same values", l.patch(t, "plain", mine(0)), "Nothing was saved.")
		// VACUUM makes the old places free for new rows.
		mustExec(t, l.app, "VACUUM plain")
		mustExec(t, l.app, "INSERT INTO plain VALUES (4, 'd'), (5, 'e'), (6, 'f')")
		for i := range page.Refs {
			wantConflict(t, "reused place", l.patch(t, "plain", mine(i)), "Nothing was saved.")
		}
		if got := l.one(t, "SELECT string_agg(b, ',' ORDER BY a) FROM plain"); got != "a,theirs,d,e,f" {
			t.Fatalf("plain = %s", got)
		}
	})
	t.Run("changed while Redgres waits", func(t *testing.T) {
		mustExec(t, l.app, "TRUNCATE plain; INSERT INTO plain VALUES (1, 'a')")
		ref := l.page(t, "plain", "").Refs[0]
		for what, send := range map[string]func() *httptest.ResponseRecorder{
			"update": func() *httptest.ResponseRecorder {
				return l.patch(t, "plain", liveChange{ref, map[string]*string{"b": str("mine")}})
			},
			"delete": func() *httptest.ResponseRecorder { return l.remove(t, "plain", ref) },
		} {
			ref = l.page(t, "plain", "").Refs[0]
			tx, err := l.app.Begin(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if _, err := tx.Exec(context.Background(), "UPDATE plain SET b = 'theirs'"); err != nil {
				t.Fatal(err)
			}
			done := make(chan *httptest.ResponseRecorder, 1)
			go func() { done <- send() }()
			waitForLock(t, l)
			if err := tx.Commit(context.Background()); err != nil {
				t.Fatal(err)
			}
			wantConflict(t, what, <-done, "A row changed or was deleted")
			if got := l.one(t, "SELECT b FROM plain"); got != "theirs" {
				t.Fatalf("%s overwrote the other session: %s", what, got)
			}
		}
	})
	t.Run("locked by another session", func(t *testing.T) {
		page := l.page(t, "plain", "")
		tx, err := l.app.Begin(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if _, err := tx.Exec(context.Background(), "SELECT 1 FROM plain FOR UPDATE"); err != nil {
			t.Fatal(err)
		}
		started := time.Now()
		wantConflict(t, "update", l.patch(t, "plain", liveChange{page.Refs[0], map[string]*string{"b": str("mine")}}), "Another session is using these rows. Nothing was saved.")
		wantConflict(t, "delete", l.remove(t, "plain", page.Refs[0]), "Another session is using these rows. No rows were deleted.")
		wantConflict(t, "truncate", l.call(t, http.MethodPost, "plain", "/truncate", `{"table_confirmation":"plain","owner_password":"`+liveOwnerPassword+`"}`), "in use")
		if took := time.Since(started); took > 20*time.Second {
			t.Errorf("three refusals took %s", took)
		}
		if err := tx.Rollback(context.Background()); err != nil {
			t.Fatal(err)
		}
		// A lock alone does not make another version.
		want(t, "after the lock", l.patch(t, "plain", liveChange{page.Refs[0], map[string]*string{"b": str("mine")}}), http.StatusOK)
	})
}

// waitForLock returns once a Redgres session waits for a lock.
func waitForLock(t *testing.T, l liveTables) {
	t.Helper()
	watch := l.second(t)
	for range 100 {
		if queryStrings(t, watch, "SELECT count(*)::text FROM pg_locks WHERE NOT granted")[0] != "0" {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("nothing waits for a lock")
}

func TestLiveRowRefusals(t *testing.T) {
	l := openLiveTables(t, "refuse")
	mustExec(t, l.app, `
CREATE DOMAIN positive AS int CHECK (VALUE > 0);
CREATE DOMAIN filled AS text NOT NULL;
CREATE TABLE team (code text PRIMARY KEY);
INSERT INTO team VALUES ('red'), ('blue');
CREATE TABLE person (
	id int GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
	email text NOT NULL UNIQUE,
	nick text,
	team text REFERENCES team,
	short varchar(3),
	price numeric(4,1) CHECK (price >= 0),
	born date,
	low int, high int,
	rank positive,
	tags int[],
	label filled DEFAULT 'x',
	added timestamptz NOT NULL DEFAULT now(),
	doubled numeric GENERATED ALWAYS AS (price * 2) STORED,
	CONSTRAINT secret_rule CHECK (low < high),
	CONSTRAINT later UNIQUE (nick, team) DEFERRABLE INITIALLY DEFERRED
);
CREATE UNIQUE INDEX person_lower ON person (lower(nick)) WHERE nick <> '';
INSERT INTO person (email, nick, team) VALUES ('a@x', 'ann', 'red'), ('b@x', 'bob', 'blue'), ('c@x', '', NULL)`)

	page := l.page(t, "person", "?sort=id")
	details := map[string]liveColumn{}
	for _, col := range page.ColumnDetails {
		details[col.Name] = col
	}
	for name, wantCol := range map[string]liveColumn{
		"id":      {Name: "id", Type: "integer", HasDefault: true, PrimaryKey: true, Sortable: true},
		"email":   {Name: "email", Type: "text", Editable: true, Sortable: true},
		"short":   {Name: "short", Type: "character varying(3)", Nullable: true, Editable: true, Sortable: true},
		"rank":    {Name: "rank", Type: "positive", Nullable: true, Editable: true, Sortable: true},
		"tags":    {Name: "tags", Type: "integer[]", Nullable: true, Editable: true, Sortable: true},
		"label":   {Name: "label", Type: "filled", HasDefault: true, Editable: true, Sortable: true},
		"doubled": {Name: "doubled", Type: "numeric", Nullable: true, HasDefault: true, Sortable: true},
	} {
		if details[name] != wantCol {
			t.Errorf("%s = %+v", name, details[name])
		}
	}

	const canary = "canary-value"
	for what, tc := range map[string]struct {
		set    map[string]*string
		fields map[string]string
	}{
		"date":            {map[string]*string{"nick": str("fine"), "born": str(canary)}, map[string]string{"0.born": "invalid"}},
		"array":           {map[string]*string{"tags": str("{1," + canary)}, map[string]string{"0.tags": "invalid"}},
		"empty number":    {map[string]*string{"low": str("")}, map[string]string{"0.low": "invalid"}},
		"int overflow":    {map[string]*string{"low": str("99999999999")}, map[string]string{"0.low": "invalid"}},
		"precision":       {map[string]*string{"price": str("12345")}, map[string]string{"0.price": "invalid"}},
		"zero byte":       {map[string]*string{"nick": str("a\x00b")}, map[string]string{"0.nick": "invalid"}},
		"too long":        {map[string]*string{"short": str("abcd")}, map[string]string{"0.short": "too_long"}},
		"null":            {map[string]*string{"email": nil}, map[string]string{"0.email": "required"}},
		"null in domain":  {map[string]*string{"label": nil}, map[string]string{"0.label": "required"}},
		"unique":          {map[string]*string{"email": str("b@x")}, map[string]string{"0.email": "unique"}},
		"unique index":    {map[string]*string{"nick": str("BOB")}, map[string]string{"0.nick": "unique"}},
		"foreign key":     {map[string]*string{"team": str(canary)}, map[string]string{"0.team": "foreign_key"}},
		"check":           {map[string]*string{"price": str("-1")}, map[string]string{"0.price": "check"}},
		"check on two":    {map[string]*string{"low": str("2"), "high": str("1")}, map[string]string{"0.low": "check", "0.high": "check"}},
		"domain check":    {map[string]*string{"rank": str("-5")}, map[string]string{"0.rank": "check"}},
		"generated":       {map[string]*string{"doubled": str("1")}, map[string]string{"0.doubled": "not_editable"}},
		"identity always": {map[string]*string{"id": str("1")}, map[string]string{"0.id": "not_editable"}},
		"unknown":         {map[string]*string{"nope": str("1")}, map[string]string{"0.nope": "not_editable"}},
	} {
		wantRefused(t, "update "+what, l.patch(t, "person", liveChange{page.Refs[0], tc.set}), tc.fields, canary, "secret_rule", "b@x")
		// The index is the one of the failing change, and the good one before it
		// is not saved either.
		moved := map[string]string{}
		for field, reason := range tc.fields {
			moved["1"+field[1:]] = reason
		}
		wantRefused(t, "second "+what, l.patch(t, "person", liveChange{page.Refs[2], map[string]*string{"born": str("2000-01-01")}}, liveChange{page.Refs[0], tc.set}), moved, canary)
		if _, ok := tc.set["email"]; !ok {
			tc.set["email"] = str("new@x")
		}
		wantRefused(t, "insert "+what, l.insert(t, "person", tc.set), tc.fields, canary, "secret_rule", "b@x")
	}
	wantRefused(t, "insert without a needed column", l.insert(t, "person", map[string]*string{"nick": str("x")}), map[string]string{"0.email": "required"})

	// A deferred constraint only fails at COMMIT.
	mustExec(t, l.app, "DROP INDEX person_lower")
	wantRefused(t, "deferred", l.patch(t, "person",
		liveChange{page.Refs[2], map[string]*string{"born": str("2000-01-01")}},
		liveChange{page.Refs[1], map[string]*string{"nick": str("ann"), "team": str("red")}}), map[string]string{"1.nick": "unique", "1.team": "unique"})

	// The other end of a foreign key.
	red := l.page(t, "team", "?q=red").Refs[0]
	wantRefused(t, "referenced key", l.patch(t, "team", liveChange{red, map[string]*string{"code": str(canary)}}), map[string]string{"0.code": "foreign_key"}, canary)
	wantConflict(t, "delete a referenced row", l.remove(t, "team", red), "reference")
	wantConflict(t, "truncate a referenced table", l.call(t, http.MethodPost, "team", "/truncate", `{"table_confirmation":"team","owner_password":"`+liveOwnerPassword+`"}`), "Another table references this table.")

	if got := l.one(t, "SELECT string_agg(concat_ws(',', id, email, nick, team, born), ';' ORDER BY id) FROM person"); got != "1,a@x,ann,red;2,b@x,bob,blue;3,c@x," {
		t.Fatalf("a refused change left something: %s", got)
	}

	// Values that fit are saved, and what is left out gets its default in the
	// time zone of the database.
	want(t, "insert", l.insert(t, "person", map[string]*string{"email": str("d@x"), "price": str("1.5"), "nick": nil, "short": str("")}), http.StatusCreated)
	if got := l.one(t, "SELECT concat_ws(',', nick IS NULL, short = '', doubled, label, added > now() - interval '1 minute') FROM person WHERE email = 'd@x'"); got != "t,t,3.0,x,t" {
		t.Fatalf("inserted = %s", got)
	}

	mustExec(t, l.app, `
CREATE TABLE guarded (id int, v text); INSERT INTO guarded VALUES (1, 'a');
CREATE FUNCTION hold() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RETURN NULL; END $$;
CREATE TRIGGER hold BEFORE INSERT OR UPDATE OR DELETE ON guarded FOR EACH ROW EXECUTE FUNCTION hold();
CREATE TABLE shouting (id int, v text); INSERT INTO shouting VALUES (1, 'a');
CREATE FUNCTION shout() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'canary-value %', OLD; END $$;
CREATE TRIGGER shout BEFORE UPDATE OR DELETE ON shouting FOR EACH ROW EXECUTE FUNCTION shout();
CREATE TABLE defaults (id int GENERATED BY DEFAULT AS IDENTITY, v text DEFAULT 'd'); INSERT INTO defaults DEFAULT VALUES`)
	guarded := l.page(t, "guarded", "").Refs[0]
	wantConflict(t, "held update", l.patch(t, "guarded", liveChange{guarded, map[string]*string{"v": str("b")}}), "trigger")
	wantConflict(t, "held delete", l.remove(t, "guarded", guarded), "trigger")
	wantConflict(t, "held insert", l.insert(t, "guarded", map[string]*string{}), "trigger")
	shouting := l.page(t, "shouting", "").Refs[0]
	wantRefused(t, "raised", l.patch(t, "shouting", liveChange{shouting, map[string]*string{"v": str("b")}}), nil, canary)
	wantConflict(t, "raised delete", l.remove(t, "shouting", shouting), "trigger")

	want(t, "defaults", l.insert(t, "defaults", map[string]*string{}), http.StatusCreated)
	want(t, "truncate", l.call(t, http.MethodPost, "defaults", "/truncate", `{"table_confirmation":"defaults","owner_password":"`+liveOwnerPassword+`"}`), http.StatusOK)
	want(t, "identity by default", l.insert(t, "defaults", map[string]*string{"v": str("x")}), http.StatusCreated)
	if got := l.one(t, "SELECT string_agg(id || v, ',') FROM defaults"); got != "1x" {
		t.Fatalf("defaults = %s", got)
	}

	rec := liveAuthed(t, l.h, http.MethodGet, "/api/v1/postgres/databases/"+l.database+"/tables", l.cookie, "", "")
	var tables struct {
		Tables []struct {
			Name          string `json:"name"`
			EstimatedRows *int64 `json:"estimated_rows"`
			SizeBytes     *int64 `json:"size_bytes"`
		} `json:"tables"`
	}
	decodeBody(t, rec, &tables)
	for _, item := range tables.Tables {
		if item.SizeBytes == nil || *item.SizeBytes < 8192 {
			t.Errorf("%s has no size", item.Name)
		}
	}
}

// PostgreSQL has no estimate for a table that was never analyzed, and small ones
// never are.
func TestLiveTableEstimates(t *testing.T) {
	pg := openLiveAdmin(t, true)
	suffix := liveSuffix(t)
	name, owner := "counts_"+suffix, "app_counts_"+suffix
	pg.dropLater(t, []string{name}, []string{owner})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	var version int
	created, err := pg.svc.Create(ctx, name, owner)
	if err != nil {
		t.Fatal(err)
	}
	conn := livePGConn(t, pg.host, pg.port, name, owner, created.Password)
	mustExec(t, conn, `
CREATE TABLE a_empty (id int);
CREATE TABLE b_counted (id int); INSERT INTO b_counted SELECT generate_series(1, 7); DELETE FROM b_counted WHERE id = 7;
CREATE TABLE c_estimated (id int); INSERT INTO c_estimated VALUES (1), (2), (3); ANALYZE c_estimated; INSERT INTO c_estimated VALUES (4);
CREATE TABLE d_parts (id int) PARTITION BY RANGE (id);
CREATE TABLE e_part PARTITION OF d_parts FOR VALUES FROM (0) TO (10); CREATE TABLE f_part PARTITION OF d_parts FOR VALUES FROM (10) TO (20);
INSERT INTO d_parts SELECT generate_series(1, 5);
CREATE TABLE g_forgotten (id int); INSERT INTO g_forgotten VALUES (1)`)
	mustExec(t, conn, "SELECT pg_stat_force_next_flush()")
	mustExec(t, conn, "SELECT 1")
	super := livePGConn(t, pg.host, pg.port, name, "postgres", pg.super.Config().Password)
	mustExec(t, super, "SELECT pg_stat_reset_single_table_counters('public.g_forgotten'::regclass)")
	tables, err := pg.svc.Tables(ctx, name)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, item := range tables.Tables {
		rows := "none"
		if item.EstimatedRows != nil {
			rows = fmt.Sprint(*item.EstimatedRows)
		}
		got = append(got, item.Name+"="+rows)
	}
	if want := "a_empty=0 b_counted=6 c_estimated=3 d_parts=5 e_part=5 f_part=0 g_forgotten=none"; strings.Join(got, " ") != want {
		t.Fatalf("estimates = %v, want %s", got, want)
	}

	// Statistics can hold any number: since PostgreSQL 18 the owner may write them.
	for reltuples, want := range map[string]int64{"1e30": 9007199254740991, "Infinity": 6, "NaN": 6, "-5": 6} {
		mustExec(t, super, "UPDATE pg_class SET reltuples = '"+reltuples+"' WHERE relname IN ('b_counted', 'e_part')")
		tables, err := pg.svc.Tables(ctx, name)
		if err != nil {
			t.Fatalf("%s: %v", reltuples, err)
		}
		for _, item := range tables.Tables {
			if item.Name == "b_counted" && (item.EstimatedRows == nil || *item.EstimatedRows != want) {
				t.Errorf("%s: estimate = %v, want %d", reltuples, item.EstimatedRows, want)
			}
		}
		page, err := pg.svc.Rows(ctx, name, "public", "b_counted", postgresadmin.RowQuery{Limit: 10})
		if err != nil || page.Total < 6 || len(page.Rows) != 6 {
			t.Errorf("%s: rows = %d of %d, %v", reltuples, len(page.Rows), page.Total, err)
		}
	}
	if pg.super.QueryRow(ctx, "SELECT current_setting('server_version_num')::int").Scan(&version) == nil && version >= 180000 {
		mustExec(t, conn, "SELECT pg_restore_relation_stats('schemaname', 'public', 'relname', 'b_counted', 'reltuples', 1e30::real)")
		if _, err := pg.svc.Tables(ctx, name); err != nil {
			t.Errorf("statistics written by the owner: %v", err)
		}
	}
}

// The key of such a table cannot be sent as a value, but a row can still be
// deleted by its version.
func TestLiveCompositeTypeKey(t *testing.T) {
	l := openLiveTables(t, "compkey")
	mustExec(t, l.app, `
CREATE TYPE place AS (x int, y int);
CREATE TABLE placed (at place PRIMARY KEY, v text); INSERT INTO placed VALUES (ROW(1, 2), 'a'), (ROW(3, 4), 'b')`)
	rec := l.call(t, http.MethodDelete, "placed", "/rows", `{"table_confirmation":"placed","owner_password":"`+liveOwnerPassword+`","primary_key_values":["(1,2)"]}`)
	if rec.Code != http.StatusBadRequest || !strings.Contains(rec.Body.String(), "composite type") {
		t.Fatalf("delete by key = %d %s", rec.Code, rec.Body.String())
	}
	ref := l.page(t, "placed", "").Refs[0]
	want(t, "update by version", l.patch(t, "placed", liveChange{ref, map[string]*string{"v": str("c")}}), http.StatusOK)
	want(t, "delete by version", l.remove(t, "placed", l.page(t, "placed", "").Refs[0]), http.StatusOK)
	if got := l.one(t, "SELECT count(*)::text FROM placed"); got != "1" {
		t.Fatalf("rows left = %s", got)
	}
}

// The administrator of a real installation is no superuser.
func TestLiveRowChangesAsRestrictedAdmin(t *testing.T) {
	pg := openLiveAdmin(t, true)
	suffix := liveSuffix(t)
	name, owner := "limited_"+suffix, "app_limited_"+suffix
	pg.dropLater(t, []string{name}, []string{owner})
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	created, err := pg.svc.Create(ctx, name, owner)
	if err != nil {
		t.Fatal(err)
	}
	conn := livePGConn(t, pg.host, pg.port, name, owner, created.Password)
	mustExec(t, conn, `
CREATE TABLE p (id int UNIQUE, at date) PARTITION BY RANGE (id);
CREATE TABLE p1 PARTITION OF p FOR VALUES FROM (0) TO (100);
CREATE TABLE e (LIKE p); INSERT INTO p1 SELECT g, now() FROM generate_series(1, 50) g; ANALYZE`)
	testRestrictedRowChanges(t, ctx, pg, name, conn)
}

func testRestrictedRowChanges(t *testing.T, ctx context.Context, pg livePG, name string, conn *pgx.Conn) {
	t.Helper()
	tables, err := pg.svc.Tables(ctx, name)
	if err != nil || len(tables.Tables) != 3 {
		t.Fatalf("tables = %+v %v", tables, err)
	}
	for _, item := range tables.Tables[1:] {
		if item.EstimatedRows == nil || *item.EstimatedRows != 50 || item.SizeBytes == nil || *item.SizeBytes < 8192 {
			t.Errorf("%s = %v rows, %v bytes", item.Name, item.EstimatedRows, item.SizeBytes)
		}
	}
	page, err := pg.svc.Rows(ctx, name, "public", "p", postgresadmin.RowQuery{Limit: 2})
	if err != nil || len(page.Refs) != 2 {
		t.Fatalf("rows = %+v %v", page, err)
	}
	refs := make([]postgresadmin.RowRef, 2)
	for i := range refs {
		if refs[i], err = postgresadmin.ParseRowRef(page.Refs[i]); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := pg.svc.UpdateRows(ctx, name, "public", "p", []postgresadmin.RowChange{{Ref: refs[0], Set: map[string]*string{"id": str("77")}}}); err != nil {
		t.Errorf("update: %v", err)
	}
	if _, err := pg.svc.InsertRow(ctx, name, "public", "p", map[string]*string{"id": str("78")}); err != nil {
		t.Errorf("insert: %v", err)
	}
	if _, err := pg.svc.DeleteRowVersions(ctx, name, "public", "p", refs[1:]); err != nil {
		t.Errorf("delete: %v", err)
	}
	if got := queryStrings(t, conn, "SELECT concat_ws(',', count(*), max(id)) FROM p"); got[0] != "50,78" {
		t.Errorf("p = %v", got)
	}
	if err := pg.svc.TruncateTable(ctx, name, "public", "p"); err != nil {
		t.Errorf("truncate: %v", err)
	}
}
