package httpapi

import (
	"net/http"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/secrets"
)

const connectionLimitPath = "/api/v1/postgres/databases/project_a/connection-limit"

func limitCatalog(foreign bool) *postgresadmin.MemoryCatalog {
	return &postgresadmin.MemoryCatalog{
		Rows:  []postgresadmin.CatalogRow{{Name: "project_a", Owner: "app_a", AllowConn: true, OwnerCanLogin: true, OwnerForeign: foreign, SizeUnknown: foreign, OwnerConnectionLimit: 20}},
		Facts: map[string]postgresadmin.RoleFacts{"app_a": {Connections: 7, CanTakeOver: true}},
	}
}

func TestPostgresConnectionLimit(t *testing.T) {
	cat := limitCatalog(false)
	srv := testServerWithPostgres(t, postgresadmin.NewService(cat, postgresadmin.NewPolicy(config.Config{})))
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)

	details := call(h, http.MethodGet, "/api/v1/postgres/databases/project_a", cookie, "", "").Body.String()
	if !strings.Contains(details, `"managed":true,"can_take_over":false,"connection_limit":20,"owner_connections":7`) {
		t.Fatal(details)
	}
	for body, want := range map[string]int{`{"connection_limit":40}`: 40, `{"connection_limit":null}`: -1} {
		rec := call(h, http.MethodPut, connectionLimitPath, cookie, csrf, body)
		if rec.Code != http.StatusOK || cat.Limits["app_a"] != want || !strings.Contains(rec.Body.String(), `"owner":"app_a",`+body[1:len(body)-1]) {
			t.Fatalf("%s: %d %s %v", body, rec.Code, rec.Body.String(), cat.Limits)
		}
		event := lastAuditEvent(t, srv)
		logged := `"limit":40`
		if want < 0 {
			logged = `"limit":"none"`
		}
		if !strings.Contains(event, "postgres.role.limit") || !strings.Contains(event, "|success|") || !strings.Contains(event, logged) || !strings.Contains(event, `"owner":"app_a"`) {
			t.Fatal(event)
		}
	}

	cat.Limits = nil
	for _, body := range []string{`{}`, `{"connection_limit":1}`, `{"connection_limit":501}`, `{"connection_limit":"40"}`, `{"connection_limit":2.5}`, `{"limit":40}`} {
		if rec := call(h, http.MethodPut, connectionLimitPath, cookie, csrf, body); rec.Code != http.StatusBadRequest {
			t.Errorf("%s: %d %s", body, rec.Code, rec.Body.String())
		}
	}
	if rec := call(h, http.MethodPut, connectionLimitPath, cookie, "", `{"connection_limit":40}`); rec.Code != http.StatusForbidden {
		t.Errorf("without a CSRF token: %d", rec.Code)
	}
	if rec := call(h, http.MethodPut, "/api/v1/postgres/databases/bad.name/connection-limit", cookie, csrf, `{"connection_limit":40}`); rec.Code != http.StatusBadRequest {
		t.Errorf("name: %d", rec.Code)
	}
	if len(cat.Limits) != 0 {
		t.Fatalf("changed %v", cat.Limits)
	}
}

func TestPostgresMadeByHandIsRefusedWithTheReason(t *testing.T) {
	cat := limitCatalog(true)
	srv := testServerWithPostgres(t, createInventory(t, cat, secrets.DeriveVaultKey(loadPython49(t).SessionSecret)))
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	list := call(h, http.MethodGet, "/api/v1/postgres/databases", cookie, "", "").Body.String()
	if !strings.Contains(list, `"size":"","size_bytes":null`) || !strings.Contains(list, `"managed":false`) {
		t.Fatal(list)
	}
	details := call(h, http.MethodGet, "/api/v1/postgres/databases/project_a", cookie, "", "").Body.String()
	if !strings.Contains(details, `"managed":false,"can_take_over":true`) {
		t.Fatal(details)
	}
	for _, change := range []struct{ method, path, body string }{
		{http.MethodPut, connectionLimitPath, `{"connection_limit":40}`},
		{http.MethodPost, postgresRotatePath, `{"confirmation":"project_a"}`},
	} {
		rec := call(h, change.method, change.path, cookie, csrf, change.body)
		if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "The user app_a was made by hand") {
			t.Errorf("%s: %d %s", change.path, rec.Code, rec.Body.String())
		}
	}
	if cat.AlterRolePasswordCalls != 0 || len(cat.Limits) != 0 {
		t.Fatal("something was changed")
	}
}
