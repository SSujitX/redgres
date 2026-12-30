package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
)

const (
	postgresItemsPath     = "/api/v1/postgres/databases/project_a/tables/public/items"
	postgresValueCanary   = "value-canary-7"
	postgresRowEditSwitch = "postgres_row_edit"
)

type rowsBody struct {
	Columns       []string                     `json:"columns"`
	ColumnDetails []postgresadmin.ColumnDetail `json:"column_details"`
	Rows          []map[string]any             `json:"rows"`
	Refs          []string                     `json:"refs"`
	Cut           [][]string                   `json:"cut"`
	Total         int64                        `json:"total"`
	TotalExact    bool                         `json:"total_exact"`
}

func rowChangeCatalog() *postgresadmin.MemoryCatalog {
	cat := rowDeleteCatalog()
	cat.TableData["project_a.public.items"] = postgresadmin.MemoryTable{
		Columns: []string{"id", "name", "total"},
		Details: []postgresadmin.ColumnDetail{
			{Name: "id", Type: "bigint", PrimaryKey: true, Editable: true, Sortable: true},
			{Name: "name", Type: "text", Nullable: true, Editable: true, Sortable: true},
			{Name: "total", Type: "numeric", Nullable: true, HasDefault: true, Sortable: true},
		},
		Rows:       []map[string]any{{"id": 1, "name": "a", "total": "1.5"}, {"id": 2, "name": nil, "total": nil}},
		PrimaryKey: []string{"id"},
	}
	cat.TableData["project_a.public.ext"] = postgresadmin.MemoryTable{Extension: true, Columns: []string{"name"}, Rows: []map[string]any{{"name": "x"}}}
	return cat
}

// rowChangeServer has every change of rows allowed and is signed in.
func rowChangeServer(t *testing.T, cat *postgresadmin.MemoryCatalog) (*Server, http.Handler, string, string) {
	t.Helper()
	srv := rowDeleteServer(t, cat, true)
	srv.cfg.FeaturePostgresRowEdit = true
	srv.cfg.FeaturePostgresTruncate = true
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	return srv, h, cookie, csrf
}

func call(h http.Handler, method, path, cookie, csrf, body string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(method, path, cookie, csrf, body))
	return rec
}

func readRows(t *testing.T, h http.Handler, cookie, query string) rowsBody {
	t.Helper()
	rec := call(h, http.MethodGet, postgresItemsPath+"/rows"+query, cookie, "", "")
	if rec.Code != http.StatusOK {
		t.Fatalf("rows%s = %d %s", query, rec.Code, rec.Body.String())
	}
	var body rowsBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	return body
}

func errorOf(t *testing.T, rec *httptest.ResponseRecorder) apiError {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%d %s: %v", rec.Code, rec.Body.String(), err)
	}
	return body.Error
}

func lastAuditEvent(t *testing.T, srv *Server) string {
	t.Helper()
	var event string
	if err := srv.db.QueryRow(`SELECT action || '|' || target || '|' || outcome || '|' || metadata FROM audit_events ORDER BY id DESC LIMIT 1`).Scan(&event); err != nil {
		t.Fatal(err)
	}
	return event
}

func patchJSON(password, changes string) string {
	return `{"owner_password":"` + password + `","changes":` + changes + `}`
}

func TestPostgresRowsAnswerDescribesColumnsAndVersions(t *testing.T) {
	cat := rowChangeCatalog()
	_, h, cookie, _ := rowChangeServer(t, cat)
	page := readRows(t, h, cookie, "?q=50%25&column=name&sort=name&dir=desc&limit=10")
	if len(page.Columns) != 3 || len(page.ColumnDetails) != 3 || len(page.Rows) != 2 || len(page.Refs) != 2 || len(page.Cut) != 2 || page.Total != 2 || !page.TotalExact {
		t.Fatalf("page = %+v", page)
	}
	if page.ColumnDetails[2].Editable || !page.ColumnDetails[0].PrimaryKey {
		t.Fatalf("details = %+v", page.ColumnDetails)
	}
	want := postgresadmin.RowQuery{Search: "50%", Column: "name", Sort: "name", Descending: true, Limit: 10}
	if cat.LastRowQuery != want {
		t.Fatalf("query = %+v", cat.LastRowQuery)
	}
	empty := call(h, http.MethodGet, postgresItemsPath+"/rows?offset=50", cookie, "", "")
	for _, list := range []string{`"rows":[]`, `"refs":[]`, `"cut":[]`} {
		if !strings.Contains(empty.Body.String(), list) {
			t.Fatalf("empty page lacks %s: %s", list, empty.Body.String())
		}
	}
	for query, field := range map[string]string{
		"?dir=down": "dir", "?sort=missing": "sort", "?column=missing": "column", "?q=%00": "q", "?q=%ff": "q",
	} {
		rec := call(h, http.MethodGet, postgresItemsPath+"/rows"+query, cookie, "", "")
		if rec.Code != http.StatusBadRequest || errorOf(t, rec).Fields[field] != "invalid" {
			t.Errorf("%s = %d %s", query, rec.Code, rec.Body.String())
		}
	}
	cat.RowsErr = postgresadmin.ReadTooSlow{}
	if rec := call(h, http.MethodGet, postgresItemsPath+"/rows", cookie, "", ""); rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), "too big") {
		t.Errorf("slow read = %d %s", rec.Code, rec.Body.String())
	}
	cat.RowsErr = postgresadmin.LoginRefused{Message: "Rotate the password to save a new one."}
	if rec := call(h, http.MethodGet, postgresItemsPath+"/rows", cookie, "", ""); rec.Code != http.StatusConflict || errorOf(t, rec).Code != CodeConflict || !strings.Contains(rec.Body.String(), "Rotate the password to save a new one.") {
		t.Errorf("no sign-in = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPostgresOneRow(t *testing.T) {
	cat := rowChangeCatalog()
	_, h, cookie, _ := rowChangeServer(t, cat)
	ref := readRows(t, h, cookie, "").Refs[1]
	rec := call(h, http.MethodGet, postgresItemsPath+"/row?ref="+ref, cookie, "", "")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"ref":"`+ref+`"`) || !strings.Contains(rec.Body.String(), `"cut":[]`) {
		t.Fatalf("row = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(h, http.MethodGet, postgresItemsPath+"/row?ref=5.16384.16390.0.99.700", cookie, "", ""); rec.Code != http.StatusConflict || errorOf(t, rec).Code != CodeConflict {
		t.Fatalf("gone row = %d %s", rec.Code, rec.Body.String())
	}
	for _, bad := range []string{"", "?ref=1", "?ref=(0,1)"} {
		if rec := call(h, http.MethodGet, postgresItemsPath+"/row"+bad, cookie, "", ""); rec.Code != http.StatusBadRequest || errorOf(t, rec).Fields["ref"] != "invalid" {
			t.Fatalf("%q = %d %s", bad, rec.Code, rec.Body.String())
		}
	}
}

func TestPostgresRowChangesAreOffBeforeTheBodyIsRead(t *testing.T) {
	cat := rowChangeCatalog()
	srv, h, cookie, csrf := rowChangeServer(t, cat)
	srv.cfg.FeaturePostgresRowEdit, srv.cfg.FeaturePostgresRowDelete, srv.cfg.FeaturePostgresTruncate = false, false, false
	before := countAuditEvents(t, srv)
	for _, tc := range []struct{ method, path, message string }{
		{http.MethodPost, "/rows", postgresRowsEditOffMessage},
		{http.MethodPatch, "/rows", postgresRowsEditOffMessage},
		{http.MethodDelete, "/rows", postgresRowsDeleteOffMessage},
		{http.MethodPost, "/truncate", postgresTruncateOffMessage},
	} {
		rec := call(h, tc.method, postgresItemsPath+tc.path, cookie, csrf, `{"not json`)
		if got := errorOf(t, rec); rec.Code != http.StatusForbidden || got.Code != CodeForbidden || got.Message != tc.message {
			t.Errorf("%s %s = %d %+v", tc.method, tc.path, rec.Code, got)
		}
	}
	if after := countAuditEvents(t, srv); after != before+4 {
		t.Errorf("audit events of four refused changes: %d -> %d", before, after)
	}

	// The owner's own switch opens inserts and edits, and nothing else.
	if on := putSwitch(t, h, cookie, csrf, postgresRowEditSwitch, `{"allowed":true,"owner_password":"`+ownerPassword+`"}`); on.Code != http.StatusOK {
		t.Fatalf("switch = %d %s", on.Code, on.Body.String())
	}
	if rec := call(h, http.MethodPost, postgresItemsPath+"/rows", cookie, csrf, `{"values":{}}`); rec.Code != http.StatusCreated {
		t.Errorf("insert = %d %s", rec.Code, rec.Body.String())
	}
	if srv.changeAllowed(changes.RowDelete) || srv.changeAllowed(changes.Truncate) {
		t.Error("another switch opened")
	}
}

func TestPostgresRowChangesNeedCSRFAndSession(t *testing.T) {
	cat := rowChangeCatalog()
	_, h, cookie, _ := rowChangeServer(t, cat)
	for _, route := range [][2]string{{http.MethodPost, "/rows"}, {http.MethodPatch, "/rows"}, {http.MethodPost, "/truncate"}} {
		if rec := call(h, route[0], postgresItemsPath+route[1], cookie, "", `{}`); errorOf(t, rec).Code != CodeCSRFInvalid {
			t.Errorf("%v without CSRF = %d %s", route, rec.Code, rec.Body.String())
		}
		if rec := call(h, route[0], postgresItemsPath+route[1], "", "", `{}`); rec.Code != http.StatusUnauthorized {
			t.Errorf("%v without session = %d %s", route, rec.Code, rec.Body.String())
		}
	}
	if cat.LastChangeKey != "" || cat.LastTruncateTable != "" {
		t.Error("a refused request reached PostgreSQL")
	}
}

func TestPostgresRowInsert(t *testing.T) {
	cat := rowChangeCatalog()
	srv, h, cookie, csrf := rowChangeServer(t, cat)
	rec := call(h, http.MethodPost, postgresItemsPath+"/rows", cookie, csrf, `{"values":{"name":"`+postgresValueCanary+`","id":null}}`)
	if rec.Code != http.StatusCreated || !strings.Contains(rec.Body.String(), `"inserted":1`) {
		t.Fatalf("insert = %d %s", rec.Code, rec.Body.String())
	}
	set := cat.LastChanges[0].Set
	if len(set) != 2 || set["id"] != nil || *set["name"] != postgresValueCanary {
		t.Fatalf("set = %+v", set)
	}
	want := `postgres.rows.insert|project_a|success|{"columns":"id, name","database":"project_a","inserted":1,"schema":"public","table":"items"}`
	if got := lastAuditEvent(t, srv); got != want {
		t.Fatalf("audit = %s", got)
	}
	for _, body := range []string{`{}`, `{"values":null}`, `{"values":{"id":5}}`, `{"values":{},"owner_password":"x"}`, `{"values":{"name":{"a":1}}}`} {
		if rec := call(h, http.MethodPost, postgresItemsPath+"/rows", cookie, csrf, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", body, rec.Code, rec.Body.String())
		}
	}
	rec = call(h, http.MethodPost, strings.Replace(postgresItemsPath, "items", "ext", 1)+"/rows", cookie, csrf, `{"values":{}}`)
	if rec.Code != http.StatusForbidden || errorOf(t, rec).Code != CodeProtectedResource {
		t.Errorf("extension table = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPostgresRowsUpdate(t *testing.T) {
	cat := rowChangeCatalog()
	srv, h, cookie, csrf := rowChangeServer(t, cat)
	refs := readRows(t, h, cookie, "").Refs
	batch := `[{"ref":"` + refs[0] + `","set":{"name":"` + postgresValueCanary + `"}},{"ref":"` + refs[1] + `","set":{"id":"9","name":null}}]`

	wrong := call(h, http.MethodPatch, postgresItemsPath+"/rows", cookie, csrf, patchJSON(postgresRowsDeleteCanary, batch))
	if wrong.Code != http.StatusForbidden || errorOf(t, wrong).Code != CodeReauthRequired || cat.LastChangeKey != "" {
		t.Fatalf("wrong password = %d %s", wrong.Code, wrong.Body.String())
	}
	failure := `postgres.rows.update|project_a|failure|{"database":"project_a","schema":"public","table":"items"}`
	if got := lastAuditEvent(t, srv); got != failure {
		t.Fatalf("audit = %s", got)
	}

	ok := call(h, http.MethodPatch, postgresItemsPath+"/rows", cookie, csrf, patchJSON(ownerPassword, batch))
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), `"updated":2`) || len(cat.LastChanges) != 2 {
		t.Fatalf("update = %d %s", ok.Code, ok.Body.String())
	}
	want := `postgres.rows.update|project_a|success|{"columns":"id, name","database":"project_a","schema":"public","table":"items","updated":2}`
	if got := lastAuditEvent(t, srv); got != want {
		t.Fatalf("audit = %s", got)
	}

	stale := call(h, http.MethodPatch, postgresItemsPath+"/rows", cookie, csrf, patchJSON(ownerPassword, `[{"ref":"5.16384.16390.0.1.1","set":{"name":"x"}}]`))
	if got := errorOf(t, stale); stale.Code != http.StatusConflict || got.Code != CodeConflict || !strings.Contains(got.Message, "Nothing was saved.") {
		t.Fatalf("stale = %d %+v", stale.Code, got)
	}
	if got := lastAuditEvent(t, srv); got != failure {
		t.Fatalf("audit = %s", got)
	}

	for _, column := range []string{"total", "nope"} {
		rec := call(h, http.MethodPatch, postgresItemsPath+"/rows", cookie, csrf, patchJSON(ownerPassword, `[{"ref":"`+refs[0]+`","set":{"name":"x"}},{"ref":"`+refs[1]+`","set":{"`+column+`":"`+postgresValueCanary+`"}}]`))
		got := errorOf(t, rec)
		if rec.Code != http.StatusBadRequest || got.Fields["1."+column] != "not_editable" || !strings.Contains(got.Message, column) || strings.Contains(rec.Body.String(), postgresValueCanary) {
			t.Errorf("%s = %d %+v", column, rec.Code, got)
		}
	}
}

func TestPostgresRowsUpdateLimits(t *testing.T) {
	cat := rowChangeCatalog()
	srv, h, cookie, csrf := rowChangeServer(t, cat)
	before := countAuditEvents(t, srv)
	many := func(n int) string {
		items := make([]string, n)
		for i := range items {
			items[i] = fmt.Sprintf(`{"ref":"5.16384.16390.0.%d.700","set":{"name":"x"}}`, i+1)
		}
		return "[" + strings.Join(items, ",") + "]"
	}
	refused := []string{
		`[]`, `null`, many(101),
		`[{"ref":"5.16384.16390.0.1.700","set":{}}]`,
		`[{"ref":"5.16384.16390.0.1.700"}]`,
		`[{"ref":"nope","set":{"name":"x"}}]`,
		`[{"ref":"5.16384.16390.0.1.700","set":{"name":"x"}},{"ref":"5.16384.16390.0.1.700","set":{"id":"2"}}]`,
	}
	for _, changes := range refused {
		rec := call(h, http.MethodPatch, postgresItemsPath+"/rows", cookie, csrf, patchJSON(ownerPassword, changes))
		if rec.Code != http.StatusBadRequest || errorOf(t, rec).Fields["changes"] != "invalid" {
			t.Errorf("%.60s = %d %s", changes, rec.Code, rec.Body.String())
		}
	}
	if cat.LastChangeKey != "" || countAuditEvents(t, srv) != before+len(refused) {
		t.Error("an invalid request was used, or not written down")
	}
	// The largest batch passes the checks and fits the body limit.
	if rec := call(h, http.MethodPatch, postgresItemsPath+"/rows", cookie, csrf, patchJSON(ownerPassword, many(100))); rec.Code != http.StatusConflict {
		t.Errorf("100 changes = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPostgresRowRefusalsReachTheOwner(t *testing.T) {
	cat := rowChangeCatalog()
	_, h, cookie, csrf := rowChangeServer(t, cat)
	for _, reason := range []string{"invalid", "required", "unique", "foreign_key", "check", "too_long", "not_editable"} {
		cat.ChangeErr = postgresadmin.RowRefusal{Message: "name is refused. Nothing was saved.", Fields: map[string]string{"0.name": reason}}
		rec := call(h, http.MethodPost, postgresItemsPath+"/rows", cookie, csrf, `{"values":{"name":"x"}}`)
		if got := errorOf(t, rec); rec.Code != http.StatusBadRequest || got.Code != CodeValidationError || got.Fields["0.name"] != reason || got.Message == "" {
			t.Errorf("%s = %d %+v", reason, rec.Code, got)
		}
	}
}

// A lost answer must not read as "nothing happened": the owner would repeat it.
func TestPostgresUnknownOutcomeSaysSo(t *testing.T) {
	cat := rowChangeCatalog()
	srv, h, cookie, csrf := rowChangeServer(t, cat)
	lost := postgresadmin.OutcomeUnknown{Message: "It may have been saved."}
	cat.ChangeErr, cat.TruncateErr = lost, lost
	for path, body := range map[string]string{
		"/rows":     `{"values":{"name":"x"}}`,
		"/truncate": `{"table_confirmation":"items","owner_password":"` + ownerPassword + `"}`,
	} {
		rec := call(h, http.MethodPost, postgresItemsPath+path, cookie, csrf, body)
		if got := errorOf(t, rec); rec.Code != http.StatusServiceUnavailable || got.Code != "outcome_unknown" || got.Message != lost.Message {
			t.Errorf("%s = %d %+v", path, rec.Code, got)
		}
		if got := lastAuditEvent(t, srv); !strings.Contains(got, "|"+audit.NoAnswer+"|") {
			t.Errorf("%s audit = %s", path, got)
		}
	}
}

func TestPostgresRowsDeleteByRef(t *testing.T) {
	cat := rowChangeCatalog()
	srv, h, cookie, csrf := rowChangeServer(t, cat)
	refs := readRows(t, h, cookie, "").Refs
	body := func(rest string) string {
		return `{"table_confirmation":"items","owner_password":"` + ownerPassword + `"` + rest + `}`
	}
	ok := call(h, http.MethodDelete, postgresItemsPath+"/rows", cookie, csrf, body(`,"refs":["`+refs[0]+`","`+refs[1]+`"]`))
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), `"deleted":2`) || cat.DeleteRowsCalls != 0 {
		t.Fatalf("delete = %d %s", ok.Code, ok.Body.String())
	}
	want := `postgres.rows.delete|project_a|success|{"database":"project_a","deleted":2,"schema":"public","table":"items"}`
	if got := lastAuditEvent(t, srv); got != want {
		t.Fatalf("audit = %s", got)
	}
	if rec := call(h, http.MethodDelete, postgresItemsPath+"/rows", cookie, csrf, body(`,"refs":["`+refs[0]+`","5.16384.16390.0.9.700"]`)); rec.Code != http.StatusConflict {
		t.Fatalf("one stale row = %d %s", rec.Code, rec.Body.String())
	}
	cat.LastDeleteRefs = nil
	tooMany := make([]string, 501)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf(`"5.16384.16390.0.%d.700"`, i+1)
	}
	for rest, field := range map[string]string{
		``:                              "primary_key_values",
		`,"refs":[]`:                    "refs",
		`,"refs":["x"]`:                 "refs",
		`,"refs":["1.1.1.1","1.1.1.1"]`: "refs",
		`,"refs":["1.1.1.1"],"primary_key_values":["1"]`: "refs",
		`,"refs":[` + strings.Join(tooMany, ",") + `]`:   "refs",
	} {
		rec := call(h, http.MethodDelete, postgresItemsPath+"/rows", cookie, csrf, body(rest))
		if rec.Code != http.StatusBadRequest || errorOf(t, rec).Fields[field] != "invalid" {
			t.Errorf("%.60s = %d %s", rest, rec.Code, rec.Body.String())
		}
	}
	if cat.LastDeleteRefs != nil || cat.DeleteRowsCalls != 0 {
		t.Error("an invalid request reached PostgreSQL")
	}
}

func TestPostgresTableTruncate(t *testing.T) {
	cat := rowChangeCatalog()
	srv, h, cookie, csrf := rowChangeServer(t, cat)
	path := postgresItemsPath + "/truncate"
	body := func(table, password string) string {
		return `{"table_confirmation":"` + table + `","owner_password":"` + password + `"}`
	}
	if rec := call(h, http.MethodPost, path, cookie, csrf, body("Items", ownerPassword)); rec.Code != http.StatusBadRequest || errorOf(t, rec).Fields["table_confirmation"] != "invalid" {
		t.Fatalf("wrong name = %d %s", rec.Code, rec.Body.String())
	}
	if rec := call(h, http.MethodPost, path, cookie, csrf, body("items", postgresTruncateCanary)); errorOf(t, rec).Code != CodeReauthRequired || cat.LastTruncateTable != "" {
		t.Fatalf("wrong password = %d %s", rec.Code, rec.Body.String())
	}
	ok := call(h, http.MethodPost, path, cookie, csrf, body("items", ownerPassword))
	if ok.Code != http.StatusOK || !strings.Contains(ok.Body.String(), `"ok":true`) || cat.LastTruncateTable != "project_a.public.items" {
		t.Fatalf("truncate = %d %s", ok.Code, ok.Body.String())
	}
	if got := lastAuditEvent(t, srv); got != `postgres.table.truncate|project_a|success|{"database":"project_a","schema":"public","table":"items"}` {
		t.Fatalf("audit = %s", got)
	}
	cat.TruncateErr = postgresadmin.MutationBlocked{Message: "busy"}
	if rec := call(h, http.MethodPost, path, cookie, csrf, body("items", ownerPassword)); rec.Code != http.StatusConflict || !strings.Contains(lastAuditEvent(t, srv), "|failure|") {
		t.Fatalf("blocked = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPostgresListItemsCarrySizes(t *testing.T) {
	size, rows := int64(16384), int64(3)
	cat := &postgresadmin.MemoryCatalog{
		Rows:   []postgresadmin.CatalogRow{{Name: "project_a", Owner: "project_a_role", AllowConn: true, ConnectionCount: 2}},
		RoomOf: map[string]postgresadmin.DatabaseRoom{"project_a": {Bytes: 7340032, Pretty: "7 MB"}},
		Tables: map[string][]postgresadmin.TableItem{"project_a": {
			{Schema: "public", Name: "items", Owner: "project_a_role", Readable: true, SizeBytes: &size, EstimatedRows: &rows},
			{Schema: "public", Name: "fresh", Owner: "postgres"},
		}},
	}
	srv := testServerWithPostgres(t, postgresadmin.NewService(cat, postgresadmin.NewPolicy(config.Config{})))
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, _ := login(t, h)
	databases := call(h, http.MethodGet, "/api/v1/postgres/databases", cookie, "", "").Body.String()
	if !strings.Contains(databases, `"size":"7 MB","size_bytes":7340032,"connection_count":2,"managed":true`) {
		t.Fatalf("databases = %s", databases)
	}
	tables := call(h, http.MethodGet, "/api/v1/postgres/databases/project_a/tables", cookie, "", "").Body.String()
	if !strings.Contains(tables, `"name":"items","owner":"project_a_role","readable":true,"estimated_rows":3,"size_bytes":16384`) || !strings.Contains(tables, `"name":"fresh","owner":"postgres","readable":false,"estimated_rows":null,"size_bytes":null`) {
		t.Fatalf("tables = %s", tables)
	}
}

func TestAuditColumnsStayBounded(t *testing.T) {
	names := make([]string, 200)
	for i := range names {
		names[i] = fmt.Sprintf("column_number_%03d", i)
	}
	got := auditColumns(names)
	if len(got) > 600 || !strings.HasSuffix(got, " more") {
		t.Fatalf("%d %s", len(got), got)
	}
	if got := auditColumns([]string{"redis://x", "b"}); got != "redis x, b" {
		t.Fatalf("got %q", got)
	}
}
