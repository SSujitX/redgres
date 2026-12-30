package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
)

const (
	activityPath   = "/api/v1/postgres/activity"
	activitySecret = "canary-secret-of-a-website"
	websiteID      = "4211-1700000000000001-1700000095000003-1700000100000002"
)

// activityFixture is a server on which a website runs one long query, with a password in
// its text.
func activityFixture(t *testing.T, changeIt func(*postgresadmin.MemoryCatalog)) (*keyFixture, *postgresadmin.MemoryCatalog) {
	t.Helper()
	f := newKeyFixture(t)
	bytes := int64(5000)
	catalog := &postgresadmin.MemoryCatalog{MemoryActivity: postgresadmin.MemoryActivity{
		Activity: postgresadmin.ActivityFacts{SeesAll: true,
			Connections: postgresadmin.ConnectionsInUse{Max: 100, Kept: 3, Databases: []postgresadmin.ConnectionsOfBase{{Database: "shop", Used: 9, Running: 1, Owner: "shop_app"}}},
			Sessions: []postgresadmin.SessionFacts{{PID: 4211, Backend: "client backend", Database: "shop", User: "app_shop", Member: true, State: "active",
				BackendStart: 1_700_000_000_000_001, TransactionStart: 1_700_000_095_000_003, QueryStart: 1_700_000_100_000_002, SinceQuery: 90,
				Query: []byte("SELECT 1 WHERE pass = '" + activitySecret + "'")}}},
		Times: postgresadmin.StatementTimes{State: postgresadmin.CountersOn, SeesAll: true, Rows: []postgresadmin.StatementTime{{
			Database: postgresadmin.CatalogRow{Name: "shop", Owner: "app_shop", AllowConn: true}, User: "app_shop", Calls: 2, TotalMS: 10, AllMS: 10,
			Query: []byte("ALTER ROLE x PASSWORD '" + activitySecret + "'")}}},
		Sizes: []postgresadmin.DatabaseSize{{CatalogRow: postgresadmin.CatalogRow{Name: "shop", Owner: "app_shop", AllowConn: true}, Bytes: &bytes}},
		Uses:  map[string][]postgresadmin.TableUse{"shop": {{Schema: "public", Name: "orders", SizeBytes: 4000, IndexBytes: 1000}}},
	}}
	if changeIt != nil {
		changeIt(catalog)
	}
	f.srv.postgres = postgresadmin.NewService(catalog, postgresadmin.NewPolicy(config.Config{PostgresDatabase: "postgres", PostgresUser: "redgres_admin"}))
	return f, catalog
}

func (f *keyFixture) stop(what, id string) *httptest.ResponseRecorder {
	f.Helper()
	cookie, csrf := login(f.T, f.h)
	return f.send(authed(http.MethodPost, activityPath+"/"+what, cookie, csrf, `{"id":"`+id+`"}`))
}

// nowhere fails when the text of a query is in the log or in the audit.
func (f *keyFixture) nowhere(text string) {
	f.Helper()
	if strings.Contains(f.log.String(), text) || strings.Contains(strings.Join(auditRows(f.T, f.srv), "\n"), text) {
		f.Errorf("%q was written down", text)
	}
}

func TestActivityAnswers(t *testing.T) {
	f, _ := activityFixture(t, nil)
	cookie, csrf := login(t, f.h)
	for path, want := range map[string][]string{
		"?live=1":  {`"id":"` + websiteID + `"`, `"who":"project"`, `"may_end":true`, `"query":"SELECT 1 WHERE pass = '…'"`, `"used":9`, `"max":100`, `"kept":3`, `"sees_all":true`, `"locks":{"percent":0}`, `"locks":0`},
		"":         {`{"database":"shop","used":9,"running":1,"open":0,"project":true}`},
		"/queries": {`"state":"on"`, `"calls":2`, `"mean_ms":5`, `"query":"ALTER ROLE x PASSWORD '…'"`},
		"/tables":  {`"name":"orders"`, `"size_bytes":4000`, `"unknown":[]`},
	} {
		rec := f.send(authed(http.MethodGet, activityPath+path, cookie, csrf, ""))
		if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("%s: %d %v", path, rec.Code, rec.Header())
		}
		for _, part := range append(want, `"request_id":"`) {
			if !strings.Contains(rec.Body.String(), part) {
				t.Errorf("%s: %s is not in %s", path, part, rec.Body)
			}
		}
		if strings.Contains(rec.Body.String(), activitySecret) {
			t.Errorf("%s: a text in quotes left the server", path)
		}
	}
	f.nowhere(activitySecret)
}

func TestActivityNeedsTheOwner(t *testing.T) {
	f, catalog := activityFixture(t, nil)
	cookie, _ := login(t, f.h)
	for _, path := range []string{"", "/queries", "/tables"} {
		f.expect(f.send(httptest.NewRequest(http.MethodGet, activityPath+path, nil)), http.StatusUnauthorized, CodeUnauthorized)
	}
	// It has every right a key can have.
	key := f.key("everything", apikeys.Grantable...)
	for _, what := range []string{"cancel", "end"} {
		body := `{"id":"` + websiteID + `"}`
		if rec := f.send(httptest.NewRequest(http.MethodPost, activityPath+"/"+what, strings.NewReader(body))); rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without a session: %d", what, rec.Code)
		}
		if rec := f.send(authed(http.MethodPost, activityPath+"/"+what, cookie, "wrong", body)); rec.Code != http.StatusForbidden {
			t.Errorf("%s without the token of the page: %d", what, rec.Code)
		}
		req := httptest.NewRequest(http.MethodPost, activityPath+"/"+what, strings.NewReader(body))
		req.Header.Set("Authorization", "Bearer "+key)
		req.Header.Set("Content-Type", "application/json")
		if rec := f.send(req); rec.Code != http.StatusForbidden {
			t.Errorf("%s with a key: %d %s", what, rec.Code, rec.Body)
		}
	}
	if len(catalog.Signals) != 0 {
		t.Fatalf("stopped %v", catalog.Signals)
	}
}

// Rows are open to a key that may read, so this is too, with less in it.
func TestActivityForAnAssistant(t *testing.T) {
	f, _ := activityFixture(t, nil)
	session := f.assistant(f.key("reader", "postgres.read"))
	for _, tool := range []string{"redgres_postgres_activity", "redgres_postgres_slow_queries", "redgres_postgres_largest_tables"} {
		text, failed := f.use(session, tool, map[string]any{})
		if failed || !strings.Contains(text, "shop") || strings.Contains(text, activitySecret) {
			t.Errorf("%s: %v %s", tool, failed, text)
		}
	}
	f.nowhere(activitySecret)
}

// A key may read the rows of the projects and no others. The start of a query has the
// names of tables and columns, and every number.
func TestActivityHidesForeignQueriesFromAKey(t *testing.T) {
	others := map[string]func(*postgresadmin.SessionFacts){
		"a protected database": func(s *postgresadmin.SessionFacts) { s.Database = "postgres" },
		"an administrator":     func(s *postgresadmin.SessionFacts) { s.Superuser = true },
		"made by hand":         func(s *postgresadmin.SessionFacts) { s.Member = false },
		"a superuser's own":    func(s *postgresadmin.SessionFacts) { s.Database = "reports" },
		"vacuum":               func(s *postgresadmin.SessionFacts) { s.Backend = "autovacuum worker" },
	}
	for name, change := range others {
		f, _ := activityFixture(t, func(c *postgresadmin.MemoryCatalog) {
			foreign := c.Activity.Sessions[0]
			change(&foreign)
			foreign.Query = []byte("SELECT * FROM salaries WHERE employee_number = 48213")
			c.Activity.Sessions = append(c.Activity.Sessions, foreign)
			c.Activity.Connections.Databases = append(c.Activity.Connections.Databases, postgresadmin.ConnectionsOfBase{Database: "reports", Used: 1, Owner: "postgres"})
		})
		rec := f.send(keyRequest(http.MethodGet, activityPath, f.key("reader", "postgres.read"), ""))
		if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "salaries") || !strings.Contains(rec.Body.String(), `"query":"SELECT 1 WHERE pass = '…'"`) || strings.Count(rec.Body.String(), `"pid":`) != 2 {
			t.Errorf("%s, with a key: %d %s", name, rec.Code, rec.Body)
		}
		if text, failed := f.use(f.assistant(f.key("assistant", "postgres.read")), "redgres_postgres_activity", map[string]any{}); failed || strings.Contains(text, "salaries") || !strings.Contains(text, "SELECT 1") {
			t.Errorf("%s, with an assistant: %s", name, text)
		}
		cookie, csrf := login(t, f.h)
		if rec := f.send(authed(http.MethodGet, activityPath, cookie, csrf, "")); !strings.Contains(rec.Body.String(), "salaries WHERE employee_number = 48213") {
			t.Errorf("%s, for the owner: %s", name, rec.Body)
		}
	}
}

func TestActivityStops(t *testing.T) {
	for what, action := range map[string]string{"cancel": "postgres.activity.cancel", "end": "postgres.activity.end"} {
		f, catalog := activityFixture(t, nil)
		rec := f.stop(what, websiteID)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"stopped":true`) || !slices.Equal(catalog.Signals, []string{what + " " + websiteID}) {
			t.Fatalf("%s: %d %s %v", what, rec.Code, rec.Body, catalog.Signals)
		}
		if got := f.audited(action); len(got) != 1 || !strings.HasPrefix(got[0], "admin|shop|success|") || !strings.Contains(got[0], `"user":"app_shop"`) ||
			!strings.Contains(got[0], `"seconds":90`) || !strings.Contains(got[0], `"stopped":true`) {
			t.Fatalf("%s: audit = %q", what, got)
		}
		f.nowhere(activitySecret)
		f.nowhere("SELECT 1")
	}
}

func TestActivityRefusals(t *testing.T) {
	first := func(change func(*postgresadmin.SessionFacts)) func(*postgresadmin.MemoryCatalog) {
		return func(catalog *postgresadmin.MemoryCatalog) { change(&catalog.Activity.Sessions[0]) }
	}
	for name, c := range map[string]struct {
		change  func(*postgresadmin.MemoryCatalog)
		what    string
		status  int
		code    string
		message string
		target  string
	}{
		"another query runs": {first(func(s *postgresadmin.SessionFacts) { s.QueryStart++ }), "cancel", http.StatusConflict, CodeConflict, "ended by itself", "shop"},
		"another connection": {first(func(s *postgresadmin.SessionFacts) { s.BackendStart++ }), "end", http.StatusConflict, CodeConflict, "ended by itself", "process 4211"},
		"another program":    {first(func(s *postgresadmin.SessionFacts) { s.TransactionStart++; s.QueryStart++ }), "end", http.StatusConflict, CodeConflict, "the connection goes on. Nothing was stopped.", "shop"},
		"made by hand":       {first(func(s *postgresadmin.SessionFacts) { s.Member = false }), "end", http.StatusForbidden, CodeProtectedResource, "was made by hand", "shop"},
		"nothing runs":       {first(func(s *postgresadmin.SessionFacts) { s.State = "idle in transaction" }), "cancel", http.StatusConflict, CodeConflict, "nothing to cancel", "shop"},
		"an administrator":   {first(func(s *postgresadmin.SessionFacts) { s.Superuser = true }), "end", http.StatusForbidden, CodeProtectedResource, "only the queries and connections of project users", "shop"},
		"the console":        {first(func(s *postgresadmin.SessionFacts) { s.User = "redgres_admin" }), "end", http.StatusForbidden, CodeProtectedResource, "only the queries", "shop"},
		"no answer":          {func(c *postgresadmin.MemoryCatalog) { c.ActivityErr = errors.New(activitySecret) }, "end", http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable", "process 4211"},
		"no connection": {func(c *postgresadmin.MemoryCatalog) {
			c.ActivityErr = postgresadmin.NoConnectionLeft{Message: "All are in use."}
		}, "end", http.StatusServiceUnavailable, CodeDependencyUnavailable, "All are in use.", "process 4211"},
		"the signal fails":    {func(c *postgresadmin.MemoryCatalog) { c.SignalErr = errors.New(activitySecret) }, "cancel", http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable", "shop"},
		"gone at last moment": {func(c *postgresadmin.MemoryCatalog) { c.BeforeEnd = func() { c.Activity.Sessions = nil } }, "cancel", http.StatusConflict, CodeConflict, "Nothing was stopped", "shop"},
	} {
		f, catalog := activityFixture(t, c.change)
		if got := f.expect(f.stop(c.what, websiteID), c.status, c.code); !strings.Contains(got.Message, c.message) || strings.Contains(got.Message, activitySecret) {
			t.Errorf("%s: %+v", name, got)
		}
		if len(catalog.Signals) != 0 {
			t.Errorf("%s: stopped %v", name, catalog.Signals)
		}
		if got := f.audited("postgres.activity." + c.what); len(got) != 1 || !strings.HasPrefix(got[0], "admin|"+c.target+"|failure|") {
			t.Errorf("%s: audit = %q", name, got)
		}
		f.nowhere(activitySecret)
	}

	f, catalog := activityFixture(t, nil)
	for _, id := range []string{"", "4211", "4211-0-1-1", "4211-1-1", websiteID + " ", "4211; SELECT 1"} {
		if got := f.expect(f.stop("end", id), http.StatusBadRequest, CodeValidationError); got.Fields["id"] != "invalid" {
			t.Errorf("%q: %+v", id, got)
		}
	}
	if len(catalog.Signals) != 0 || len(f.audited("postgres.activity.end")) != 0 {
		t.Errorf("stopped %v", catalog.Signals)
	}
}

// The owner clicks and closes the page at once. It is done all the same, and the audit
// says so.
func TestActivityStopsForWhoeverHasLeft(t *testing.T) {
	f, catalog := activityFixture(t, nil)
	cookie, csrf := login(t, f.h)
	ctx, leave := context.WithCancel(context.Background())
	catalog.BeforeEnd = leave
	f.send(authed(http.MethodPost, activityPath+"/end", cookie, csrf, `{"id":"`+websiteID+`"}`).WithContext(ctx))
	if got := f.audited("postgres.activity.end"); len(catalog.Signals) != 1 || len(got) != 1 || !strings.HasPrefix(got[0], "admin|shop|success|") || !strings.Contains(got[0], `"stopped":true`) {
		t.Fatalf("%v, audit = %q", catalog.Signals, got)
	}
}

func TestActivityWithoutPostgres(t *testing.T) {
	f := newKeyFixture(t)
	f.srv.postgres = nil
	cookie, csrf := login(t, f.h)
	for _, path := range []string{"", "/queries", "/tables"} {
		f.expect(f.send(authed(http.MethodGet, activityPath+path, cookie, csrf, "")), http.StatusServiceUnavailable, CodeDependencyUnavailable)
	}
	f.expect(f.stop("cancel", websiteID), http.StatusServiceUnavailable, CodeDependencyUnavailable)
	for reason, why := range map[string]error{
		"too_many_connections": postgresadmin.NoConnectionLeft{Message: "All are in use."},
		"locks_full":           postgresadmin.NoRoomForLocks{},
	} {
		full, _ := activityFixture(t, func(c *postgresadmin.MemoryCatalog) { c.ActivityErr = why })
		cookie, csrf = login(t, full.h)
		if got := full.expect(full.send(authed(http.MethodGet, activityPath, cookie, csrf, "")), http.StatusServiceUnavailable, CodeDependencyUnavailable); got.Message != why.Error() || got.Fields["reason"] != reason {
			t.Errorf("%s: %+v", reason, got)
		}
	}
}
