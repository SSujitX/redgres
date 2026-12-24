package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/secrets"
)

// A queued duplicate holds durable locks. Every other mutation on the same
// database or role must answer 409 and run no SQL.
func TestPostgresMutationsReturn409WhileDuplicateIsQueued(t *testing.T) {
	fx := loadPython49(t)
	cat := duplicateMemory(t)
	cat.TableData = map[string]postgresadmin.MemoryTable{"project_a.public.items": {Columns: []string{"id"}, PrimaryKey: []string{"id"}}}
	srv := duplicateServer(t, cat, secrets.DeriveVaultKey(fx.SessionSecret))
	srv.cfg.FeaturePostgresDrop = true
	srv.cfg.FeaturePostgresTruncate = true
	srv.cfg.FeaturePostgresRowDelete = true
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	queued := httptest.NewRecorder()
	h.ServeHTTP(queued, authed(http.MethodPost, postgresDuplicatePath, cookie, csrf, postgresDuplicateBody))
	if queued.Code != http.StatusAccepted {
		t.Fatalf("duplicate = %d %s", queued.Code, queued.Body.String())
	}
	confirm := `{"database_confirmation":"project_a","owner_password":"` + ownerPassword + `"}`
	for name, tc := range map[string]struct{ method, path, body string }{
		"drop":        {http.MethodDelete, "/api/v1/postgres/databases/project_a", confirm},
		"truncate":    {http.MethodPost, "/api/v1/postgres/databases/project_a/truncate", confirm},
		"rows":        {http.MethodDelete, postgresRowsPath, rowsDeleteJSON("items", ownerPassword, `["1"]`)},
		"rotate":      {http.MethodPost, "/api/v1/postgres/databases/project_a/credentials/rotate", `{"confirmation":"project_a"}`},
		"create name": {http.MethodPost, "/api/v1/postgres/databases", `{"database":"project_a_copy","owner":"app_x"}`},
		"create role": {http.MethodPost, "/api/v1/postgres/databases", `{"database":"project_x","owner":"app_project_a_copy"}`},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authed(tc.method, tc.path, cookie, csrf, tc.body))
		var body errorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if rec.Code != http.StatusConflict || body.Error.Code != CodeOperationInProgress {
			t.Errorf("%s = %d %s", name, rec.Code, body.Error.Code)
		}
	}
	if cat.DropCalls+cat.TerminateCalls+cat.TruncateCalls+cat.DeleteRowsCalls+cat.AlterRolePasswordCalls+cat.CreateRoleCalls != 0 {
		t.Fatal("SQL ran against a locked resource")
	}
}

func TestPostgresRowDeleteKeysStayExact(t *testing.T) {
	cat := rowDeleteCatalog()
	srv := rowDeleteServer(t, cat, true)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodDelete, postgresRowsPath, cookie, csrf,
		rowsDeleteJSON("items", ownerPassword, `[9007199254740993, "9007199254740995", 1.10, true, "it's"]`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
	want := []any{"9007199254740993", "9007199254740995", "1.10", "true", "it's"}
	if !reflect.DeepEqual(cat.LastDeleteValues, want) {
		t.Fatalf("keys = %#v", cat.LastDeleteValues)
	}
}

func TestPostgresExtensionTableRowDeleteIsProtected(t *testing.T) {
	cat := rowDeleteCatalog()
	table := cat.TableData["project_a.public.items"]
	table.Extension = true
	cat.TableData["project_a.public.items"] = table
	srv := rowDeleteServer(t, cat, true)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodDelete, postgresRowsPath, cookie, csrf, rowsDeleteJSON("items", ownerPassword, `["1"]`)))
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if rec.Code != http.StatusForbidden || body.Error.Code != CodeProtectedResource || cat.DeleteRowsCalls != 0 {
		t.Fatalf("status = %d %s", rec.Code, rec.Body.String())
	}
}

func TestPostgresHandlerBoundsFitResponseBudget(t *testing.T) {
	for name, bound := range map[string]time.Duration{
		"create": postgresCreateTimeout, "rotate": postgresRotateTimeout, "rows": postgresRowsDeleteTimeout,
		"truncate": postgresTruncateTimeout, "drop": postgresDropTimeout,
	} {
		if bound >= longRequestWriteLimit-5*time.Second {
			t.Errorf("%s bound %s leaves no room for the response", name, bound)
		}
	}
	if total := postgresDropTimeout + postgresadmin.DropWait + postgresadmin.DropCleanupTimeout; total > 90*time.Second {
		t.Errorf("a drop can take %s, more than the 90 second handler budget", total)
	}
	if postgresBackupVerifyTimeout >= postgresDropTimeout {
		t.Error("hashing must end before the drop bound")
	}
	if postgresDuplicateTimeout >= 30*time.Second {
		t.Error("the duplicate POST must answer inside the ordinary write timeout")
	}
}
