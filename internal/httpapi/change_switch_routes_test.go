package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/changes"
)

func putSwitch(t *testing.T, h http.Handler, cookie, csrf, name, body string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodPut, "/api/v1/settings/changes/"+name, cookie, csrf, body))
	return rec
}

func readSwitches(t *testing.T, h http.Handler, cookie string) map[changes.Name]changeSwitch {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/settings/changes", cookie, "", ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("read switches: %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		Switches []changeSwitch `json:"switches"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	out := map[changes.Name]changeSwitch{}
	for _, item := range body.Switches {
		out[item.Name] = item
	}
	return out
}

func TestChangeSwitchesStartOffAndNeedThePasswordToTurnOn(t *testing.T) {
	cat := truncateCatalog()
	srv := truncateServer(t, cat, false)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)

	start := readSwitches(t, h, cookie)
	if len(start) != len(changes.Names) {
		t.Fatalf("switches = %v", start)
	}
	for name, item := range start {
		if item.Allowed || item.SetBy != changeSetByConsole {
			t.Fatalf("%s starts as %+v", name, item)
		}
	}

	wrong := putSwitch(t, h, cookie, csrf, "postgres_truncate", `{"allowed":true,"owner_password":"`+postgresTruncateCanary+`"}`)
	if wrong.Code != http.StatusForbidden || !strings.Contains(wrong.Body.String(), CodeReauthRequired) || srv.changeAllowed(changes.Truncate) {
		t.Fatalf("wrong password: %d %s", wrong.Code, wrong.Body.String())
	}
	if on := putSwitch(t, h, cookie, csrf, "postgres_truncate", `{"allowed":true,"owner_password":"`+ownerPassword+`"}`); on.Code != http.StatusOK {
		t.Fatalf("turn on: %d %s", on.Code, on.Body.String())
	}
	if got := readSwitches(t, h, cookie); !got[changes.Truncate].Allowed || got[changes.Drop].Allowed {
		t.Fatalf("after turning truncate on: %v", got)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodPost, postgresTruncatePath, cookie, csrf, truncateJSON("project_a", ownerPassword)))
	if rec.Code != http.StatusOK {
		t.Fatalf("truncate after turning it on: %d %s", rec.Code, rec.Body.String())
	}

	if off := putSwitch(t, h, cookie, csrf, "postgres_truncate", `{"allowed":false}`); off.Code != http.StatusOK || srv.changeAllowed(changes.Truncate) {
		t.Fatalf("turn off: %d %s", off.Code, off.Body.String())
	}
	var failures, successes int
	if err := srv.db.QueryRow(`SELECT count(*) FILTER (WHERE outcome = 'failure'), count(*) FILTER (WHERE outcome = 'success') FROM audit_events WHERE action = 'settings.change' AND target = 'postgres_truncate'`).Scan(&failures, &successes); err != nil {
		t.Fatal(err)
	}
	if failures != 1 || successes != 2 {
		t.Fatalf("audit: %d failures, %d successes", failures, successes)
	}
}

func TestChangeSwitchesTheServerDecidesCannotBeChanged(t *testing.T) {
	srv, _ := testServer(t, nil)
	srv.cfg.FeaturesFixed = map[changes.Name]bool{changes.Drop: true, changes.RowEdit: true}
	srv.cfg.FeaturePostgresRowEdit = true
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)

	got := readSwitches(t, h, cookie)
	if d := got[changes.Drop]; d.Allowed || d.SetBy != changeSetByServer {
		t.Fatalf("drop = %+v", d)
	}
	if e := got[changes.RowEdit]; !e.Allowed || e.SetBy != changeSetByServer {
		t.Fatalf("row edit = %+v", e)
	}
	if rec := putSwitch(t, h, cookie, csrf, "postgres_drop", `{"allowed":true,"owner_password":"`+ownerPassword+`"}`); rec.Code != http.StatusConflict || srv.changeAllowed(changes.Drop) {
		t.Fatalf("fixed off: %d %s", rec.Code, rec.Body.String())
	}
	if rec := putSwitch(t, h, cookie, csrf, "postgres_row_edit", `{"allowed":false}`); rec.Code != http.StatusConflict || !srv.changeAllowed(changes.RowEdit) {
		t.Fatalf("fixed on: %d %s", rec.Code, rec.Body.String())
	}
}

func TestChangeSwitchRefusals(t *testing.T) {
	srv, _ := testServer(t, nil)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	for name, tc := range map[string]struct {
		cookie, csrf, name, body string
		want                     int
	}{
		"no session":   {"", csrf, "postgres_drop", `{"allowed":false}`, http.StatusUnauthorized},
		"no csrf":      {cookie, "", "postgres_drop", `{"allowed":false}`, http.StatusForbidden},
		"unknown name": {cookie, csrf, "postgres_everything", `{"allowed":false}`, http.StatusNotFound},
		"no value":     {cookie, csrf, "postgres_drop", `{}`, http.StatusBadRequest},
		"extra field":  {cookie, csrf, "postgres_drop", `{"allowed":false,"force":true}`, http.StatusBadRequest},
	} {
		if rec := putSwitch(t, h, tc.cookie, tc.csrf, tc.name, tc.body); rec.Code != tc.want {
			t.Errorf("%s: %d %s, want %d", name, rec.Code, rec.Body.String(), tc.want)
		}
	}
}

func TestChangeSwitchIsOffWhenItCannotBeRead(t *testing.T) {
	srv, _ := testServer(t, nil)
	if _, err := srv.db.Exec(`DROP TABLE change_switches`); err != nil {
		t.Fatal(err)
	}
	if srv.changeAllowed(changes.RowDelete) {
		t.Fatal("an unreadable switch must be off")
	}
}
