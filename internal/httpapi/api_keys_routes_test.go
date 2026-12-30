package httpapi

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

// keyFixture is a server with PostgreSQL, Redis, an owner and every data change
// allowed.
type keyFixture struct {
	*testing.T
	srv   *Server
	h     http.Handler
	redis *redisadmin.MemoryClient
	pg    *postgresadmin.MemoryCatalog
	log   strings.Builder
}

func newKeyFixture(t *testing.T) *keyFixture {
	t.Helper()
	f := &keyFixture{T: t, pg: rowChangeCatalog()}
	f.srv = rowDeleteServer(t, f.pg, true)
	_, f.redis = keyServer(t, true, true)
	f.redis.ACLLines = []string{"user default on nopass ~* &* +@all", "user worker on #0000000000000000000000000000000000000000000000000000000000000000 ~jobs:* -@all +get"}
	f.srv.redis = redisadmin.NewService(f.redis)
	f.srv.log = slog.New(slog.NewJSONHandler(&f.log, nil))
	f.srv.cfg.FeaturePostgresRowEdit = true
	f.srv.cfg.FeaturePostgresTruncate = true
	f.srv.cfg.FeatureRedisKeyEdit = true
	f.srv.cfg.FeatureRedisKeyDelete = true
	seedOwner(t, f.srv)
	f.h = f.srv.Handler()
	return f
}

// key makes a key without the console, which would hash a password each time.
func (f *keyFixture) key(name string, capabilities ...string) string {
	f.Helper()
	tx, err := f.srv.db.Begin()
	if err != nil {
		f.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	_, token, err := apikeys.CreateTx(tx, name, capabilities, 30, time.Now())
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		f.Fatal(err)
	}
	return token
}

func keyRequest(method, path, token, body string) *http.Request {
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	req.Host, req.RemoteAddr = "127.0.0.1:8790", "127.0.0.1:12345"
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func (f *keyFixture) send(req *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	f.h.ServeHTTP(rec, req)
	return rec
}

func (f *keyFixture) expect(rec *httptest.ResponseRecorder, status int, code string) apiError {
	f.Helper()
	if rec.Code != status {
		f.Fatalf("status = %d %s, want %d %s", rec.Code, rec.Body.String(), status, code)
	}
	if code == "" {
		return apiError{}
	}
	got := errorOf(f.T, rec)
	if got.Code != code {
		f.Fatalf("error = %+v, want %s", got, code)
	}
	return got
}

// ownWords leaves out the events of refusals that a handler wrote nothing down for itself.
// TestEveryChangeIsInTheAuditLog looks for them.
const ownWords = `NOT (outcome = 'failure' AND target IS NULL AND metadata = '{}')`

func (f *keyFixture) audited(action string) []string {
	f.Helper()
	rows, err := f.srv.db.Query(`SELECT COALESCE(actor, '') || '|' || COALESCE(target, '') || '|' || outcome || '|' || COALESCE(metadata, '') FROM audit_events WHERE action = ? AND `+ownWords+` ORDER BY id`, action)
	if err != nil {
		f.Fatal(err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var event string
		if err := rows.Scan(&event); err != nil {
			f.Fatal(err)
		}
		out = append(out, event)
	}
	return out
}

func TestAPIKeyFromTheConsole(t *testing.T) {
	f := newKeyFixture(t)
	cookie, csrf := login(t, f.h)
	console := func(method, path, body string) *http.Request {
		req := authed(method, path, cookie, csrf, body)
		req.Host, req.RemoteAddr = "127.0.0.1:8790", "127.0.0.1:12345"
		return req
	}
	rec := f.send(console("POST", "/api/v1/api-keys", `{"name":"claude laptop","capabilities":["postgres.read","postgres.read"],"expires_in_days":90,"owner_password":"`+ownerPassword+`"}`))
	f.expect(rec, http.StatusCreated, "")
	if got := rec.Header().Get("Cache-Control"); !strings.HasPrefix(got, "no-store") {
		t.Fatalf("Cache-Control = %q", got)
	}
	var made apiKeyCreatedBody
	if err := json.Unmarshal(rec.Body.Bytes(), &made); err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(made.Secret, made.Key.Prefix) || !slices.Equal(made.Key.Capabilities, []string{"platform.read", "postgres.read"}) || made.Key.ExpiresAt.Sub(made.Key.CreatedAt) < 89*24*time.Hour || made.Key.LastUsedAt != nil {
		t.Fatalf("made = %+v", made.Key)
	}
	f.expect(f.send(keyRequest("GET", "/api/v1/postgres/databases", made.Secret, "")), http.StatusOK, "")

	rec = f.send(console("GET", "/api/v1/api-keys", ""))
	f.expect(rec, http.StatusOK, "")
	var list apiKeysBody
	if err := json.Unmarshal(rec.Body.Bytes(), &list); err != nil {
		t.Fatal(err)
	}
	if len(list.Keys) != 1 || list.Keys[0].LastUsedFrom == nil || *list.Keys[0].LastUsedFrom != "127.0.0.1" || list.Limit != 50 || !list.Secure || list.Endpoint.HTTPS != nil || list.Endpoint.Loopback != "http://127.0.0.1:8790" {
		t.Fatalf("list = %s", rec.Body.String())
	}
	rest := made.Secret[len(made.Key.Prefix):]
	if strings.Contains(rec.Body.String(), rest) {
		t.Fatal("the list holds the secret")
	}

	f.expect(f.send(console("DELETE", "/api/v1/api-keys/"+made.Key.ID, "")), http.StatusOK, "")
	f.expect(f.send(keyRequest("GET", "/api/v1/postgres/databases", made.Secret, "")), http.StatusUnauthorized, CodeUnauthorized)
	f.expect(f.send(console("DELETE", "/api/v1/api-keys/"+made.Key.ID, "")), http.StatusNotFound, CodeNotFound)

	created := f.audited("apikey.create")
	if len(created) != 1 || !strings.HasPrefix(created[0], "admin|claude laptop|success|") || !strings.Contains(created[0], `"capabilities":"platform.read postgres.read"`) || !strings.Contains(created[0], `"expires_at":"20`) {
		t.Fatalf("audit = %q", created)
	}
	if used := f.audited("apikey.use"); len(used) != 1 || !strings.HasPrefix(used[0], "key claude laptop|claude laptop|success|") {
		t.Fatalf("audit = %q", used)
	}
	if deleted := f.audited("apikey.delete"); len(deleted) != 1 || !strings.HasPrefix(deleted[0], "admin|claude laptop|success|") {
		t.Fatalf("audit = %q", deleted)
	}
	var trace string
	if err := f.srv.db.QueryRow(`SELECT group_concat(COALESCE(actor, '') || COALESCE(target, '') || COALESCE(metadata, '')) FROM audit_events`).Scan(&trace); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(trace+f.log.String(), rest) {
		t.Fatal("the secret is in the audit log or the service log")
	}
}

func TestAPIKeyMakingIsRefused(t *testing.T) {
	f := newKeyFixture(t)
	f.key("taken")
	cookie, csrf := login(t, f.h)
	body := func(name, capabilities, days, password string) string {
		return `{"name":"` + name + `","capabilities":[` + capabilities + `],"expires_in_days":` + days + `,"owner_password":"` + password + `"}`
	}
	good := body("new", `"redis.read"`, "30", ownerPassword)
	for name, tc := range map[string]struct {
		body   string
		change func(*http.Request)
		status int
		code   string
		field  string
	}{
		"empty name":          {body(" ", `"redis.read"`, "30", ownerPassword), nil, 400, CodeValidationError, "name"},
		"markup in the name":  {body("<b>", `"redis.read"`, "30", ownerPassword), nil, 400, CodeValidationError, "name"},
		"the terminal":        {body("new", `"redis.read","platform.terminal"`, "30", ownerPassword), nil, 400, CodeValidationError, "capabilities"},
		"making keys":         {body("new", `"platform.keys"`, "30", ownerPassword), nil, 400, CodeValidationError, "capabilities"},
		"the switches":        {body("new", `"platform.settings"`, "30", ownerPassword), nil, 400, CodeValidationError, "capabilities"},
		"the domain":          {body("new", `"platform.network"`, "30", ownerPassword), nil, 400, CodeValidationError, "capabilities"},
		"no end":              {body("new", `"redis.read"`, "0", ownerPassword), nil, 400, CodeValidationError, "expires_in_days"},
		"two years":           {body("new", `"redis.read"`, "730", ownerPassword), nil, 400, CodeValidationError, "expires_in_days"},
		"days as text":        {body("new", `"redis.read"`, `"30"`, ownerPassword), nil, 400, CodeValidationError, ""},
		"no days":             {`{"name":"new","capabilities":[],"owner_password":"` + ownerPassword + `"}`, nil, 400, CodeValidationError, "expires_in_days"},
		"unknown field":       {`{"name":"new","never_expires":true}`, nil, 400, CodeValidationError, ""},
		"wrong password":      {body("new", `"redis.read"`, "30", "not-the-password"), nil, 403, CodeReauthRequired, ""},
		"name in use":         {body("Taken", `"redis.read"`, "30", ownerPassword), nil, 409, CodeConflict, "name"},
		"without csrf":        {good, func(r *http.Request) { r.Header.Del(csrfHeader) }, 403, CodeCSRFInvalid, ""},
		"from another page":   {good, func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403, CodeCSRFInvalid, ""},
		"without a session":   {good, func(r *http.Request) { r.Header.Del("Cookie") }, 401, CodeUnauthorized, ""},
		"over plain http":     {good, func(r *http.Request) { r.Host = "203.0.113.10:8989" }, 403, CodeInsecureTransport, ""},
		"by another key":      {good, func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+f.key("maker", apikeys.Grantable...)) }, 403, CodeConsoleOnly, ""},
		"under a public name": {good, func(r *http.Request) { r.Host = "evil.example" }, 403, CodeInsecureTransport, ""},
	} {
		req := authed("POST", "/api/v1/api-keys", cookie, csrf, tc.body)
		req.Host, req.RemoteAddr = "127.0.0.1:8790", "127.0.0.1:12345"
		if tc.change != nil {
			tc.change(req)
		}
		rec := f.send(req)
		if rec.Code != tc.status {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
			continue
		}
		got := errorOf(t, rec)
		if got.Code != tc.code || (tc.field != "" && got.Fields[tc.field] == "") {
			t.Errorf("%s: %+v", name, got)
		}
		if strings.Contains(rec.Body.String(), "rgk_") {
			t.Errorf("%s: the answer holds a key", name)
		}
	}
	keys, err := apikeys.Store{DB: f.srv.db}.List(time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range keys {
		if key.Name != "taken" && key.Name != "maker" {
			t.Errorf("a refused request made %q", key.Name)
		}
	}
	if failed := f.audited("apikey.create"); len(failed) != 1 || !strings.HasPrefix(failed[0], "admin|new|failure|") {
		t.Fatalf("audit = %q", failed)
	}
}

// What a key can do, written down by hand. A route that opens to keys, or asks
// for less than before, must be entered here on purpose.
var keyRoutes = map[string]string{
	"GET /api/v1/openapi.json":         "platform.read",
	"GET /api/v1/status":               "platform.read",
	"GET /api/v1/backup":               "platform.read",
	"GET /api/v1/settings/changes":     "platform.read",
	"GET /api/v1/storage":              "platform.read",
	"GET /api/v1/server/stats":         "platform.read",
	"GET /api/v1/server/stats/history": "platform.read",
	"GET /api/v1/server/care":          "platform.read",
	"GET /api/v1/operations/{id}":      "platform.read",
	"GET /api/v1/search":               "platform.read postgres.read redis.read",
	"GET /api/v1/logs":                 "platform.logs",
	"GET /api/v1/logs/{source}":        "platform.logs",
	"GET /api/v1/audit":                "audit.read",

	"GET /api/v1/postgres/databases":                                          "postgres.read",
	"POST /api/v1/postgres/databases":                                         "postgres.provision",
	"GET /api/v1/postgres/databases/{db}":                                     "postgres.read",
	"DELETE /api/v1/postgres/databases/{db}":                                  "postgres.destructive",
	"POST /api/v1/postgres/databases/{db}/duplicate":                          "postgres.provision",
	"POST /api/v1/postgres/databases/{db}/truncate":                           "postgres.destructive",
	"GET /api/v1/postgres/databases/{db}/connection":                          "postgres.read",
	"POST /api/v1/postgres/databases/{db}/connection/reveal":                  "postgres.credentials",
	"POST /api/v1/postgres/databases/{db}/credentials/rotate":                 "postgres.credentials",
	"PUT /api/v1/postgres/databases/{db}/connection-limit":                    "postgres.provision",
	"GET /api/v1/postgres/databases/{db}/tables":                              "postgres.read",
	"GET /api/v1/postgres/databases/{db}/tables/{schema}/{table}/primary-key": "postgres.read",
	"GET /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows":        "postgres.read",
	"GET /api/v1/postgres/databases/{db}/tables/{schema}/{table}/row":         "postgres.read",
	"POST /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows":       "postgres.destructive",
	"PATCH /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows":      "postgres.destructive",
	"DELETE /api/v1/postgres/databases/{db}/tables/{schema}/{table}/rows":     "postgres.destructive",
	"POST /api/v1/postgres/databases/{db}/tables/{schema}/{table}/truncate":   "postgres.destructive",
	"GET /api/v1/postgres/status":                                             "postgres.read",
	"GET /api/v1/postgres/security":                                           "postgres.read",
	"GET /api/v1/postgres/access":                                             "postgres.read",
	"GET /api/v1/postgres/extensions":                                         "postgres.read",
	"GET /api/v1/postgres/activity":                                           "postgres.read",
	"GET /api/v1/postgres/activity/queries":                                   "postgres.read",
	"GET /api/v1/postgres/activity/tables":                                    "postgres.read",

	"GET /api/v1/redis/status":                               "redis.read",
	"GET /api/v1/redis/presets":                              "redis.read",
	"GET /api/v1/redis/commands":                             "redis.read",
	"GET /api/v1/redis/users":                                "redis.read",
	"POST /api/v1/redis/users":                               "redis.provision",
	"GET /api/v1/redis/users/{username}":                     "redis.read",
	"PATCH /api/v1/redis/users/{username}":                   "redis.provision",
	"DELETE /api/v1/redis/users/{username}":                  "redis.destructive",
	"POST /api/v1/redis/users/{username}/enable":             "redis.provision",
	"POST /api/v1/redis/users/{username}/disable":            "redis.provision",
	"GET /api/v1/redis/users/{username}/connection":          "redis.read",
	"POST /api/v1/redis/users/{username}/connection/reveal":  "redis.credentials",
	"POST /api/v1/redis/users/{username}/credentials/rotate": "redis.credentials",
	"GET /api/v1/redis/users/{username}/refused":             "redis.read",
	"GET /api/v1/redis/users/{username}/keys":                "redis.read",
	"POST /api/v1/redis/users/{username}/keys/clear":         "redis.destructive",
	"GET /api/v1/redis/keys/groups":                          "redis.read",
	"GET /api/v1/redis/keys":                                 "redis.read",
	"DELETE /api/v1/redis/keys":                              "redis.destructive",
	"GET /api/v1/redis/keys/value":                           "redis.read",
	"PATCH /api/v1/redis/keys/value":                         "redis.destructive",
	"PATCH /api/v1/redis/keys/expiry":                        "redis.destructive",
}

// Open to keys, but no help to an assistant: the description of this list, and 360
// points that say no more than the averages.
var routesWithoutTool = []string{"GET /api/v1/openapi.json", "GET /api/v1/server/stats/history"}

// Open without signing in, as before there were keys.
var openRoutes = []string{"GET /api/v1/healthz", "POST /api/v1/auth/login", "POST /api/v1/auth/login/code", "POST /api/v1/setup", "POST /api/v1/setup/check", "GET /api/v1/domain/oauth/callback"}

func TestKeysOpenTheseRoutesOnly(t *testing.T) {
	f := newKeyFixture(t)
	all := f.key("all", apikeys.Grantable...)
	without := map[string]string{}
	for _, capability := range apikeys.Grantable[1:] {
		without[capability] = f.key("without "+strings.ReplaceAll(capability, ".", "-"), slices.DeleteFunc(slices.Clone(apikeys.Grantable), func(name string) bool { return name == capability })...)
	}
	fill := strings.NewReplacer("{db}", "project_a", "{schema}", "public", "{table}", "items", "{username}", "worker", "{id}", "0123456789abcdef0123456789abcdef", "{source}", "redgres", "{name}", "postgres_drop", "{tool}", "pgadmin")
	// refusal is why a key may not use a route, or empty when its handler answers.
	refusal := func(rec *httptest.ResponseRecorder) string {
		if rec.Code != http.StatusUnauthorized && rec.Code != http.StatusForbidden {
			return ""
		}
		got := errorOf(t, rec)
		if got.Code == CodeForbidden && got.Fields["capability"] == "" {
			return "" // the handler: a change switch or a protected name
		}
		return got.Code + " " + got.Fields["capability"]
	}
	seen := 0
	err := chi.Walk(f.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		name := method + " " + route
		f.srv.keyUse.keys = nil // the limit has a test of its own
		request := func(token string) *httptest.ResponseRecorder {
			return f.send(keyRequest(method, fill.Replace(route), token, "{}"))
		}
		capabilities, open := keyRoutes[name]
		switch {
		case name == "POST "+mcpPath, slices.Contains(openRoutes, name):
			return nil
		case !open:
			if got := refusal(request(all)); got != CodeConsoleOnly+" " {
				t.Errorf("%s: a key with everything gets %q", name, got)
			}
			return nil
		}
		seen++
		if got := refusal(request(all)); got != "" {
			t.Errorf("%s: refused with every capability: %s", name, got)
		}
		if got := refusal(request("")); got != CodeUnauthorized+" " {
			t.Errorf("%s without a key: %q", name, got)
		}
		for _, capability := range strings.Fields(capabilities) {
			if capability == apikeys.Always {
				continue
			}
			if got := refusal(request(without[capability])); got != CodeForbidden+" "+capability {
				t.Errorf("%s without %s: %q", name, capability, got)
			}
		}
		for capability, token := range without {
			if slices.Contains(strings.Fields(capabilities), capability) {
				continue
			}
			if got := refusal(request(token)); got != "" {
				t.Errorf("%s also asks for %s: %s", name, capability, got)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if seen != len(keyRoutes) {
		t.Fatalf("%d of %d routes exist", seen, len(keyRoutes))
	}
}

func TestHowAKeySignsIn(t *testing.T) {
	f := newKeyFixture(t)
	token := f.key("script", "postgres.read")
	cookie, _ := login(t, f.h)
	const path = "/api/v1/postgres/databases"
	for name, tc := range map[string]struct {
		change func(*http.Request)
		status int
		code   string
	}{
		"plain":                          {func(*http.Request) {}, 200, ""},
		"scheme in capitals":             {func(r *http.Request) { r.Header.Set("Authorization", "BEARER "+token) }, 200, ""},
		"localhost":                      {func(r *http.Request) { r.Host = "localhost:9000" }, 200, ""},
		"with the origin of the console": {func(r *http.Request) { r.Header.Set("Origin", "http://127.0.0.1:8790") }, 200, ""},
		"from a page":                    {func(r *http.Request) { r.Header.Set("Origin", "https://evil.example") }, 403, CodeCSRFInvalid},
		"from a sandboxed page":          {func(r *http.Request) { r.Header.Set("Origin", "null") }, 403, CodeCSRFInvalid},
		"empty origin":                   {func(r *http.Request) { r.Header.Set("Origin", "") }, 403, CodeCSRFInvalid},
		"over the first-run address":     {func(r *http.Request) { r.Host = "203.0.113.10:8989" }, 403, CodeInsecureTransport},
		"under a name that points here":  {func(r *http.Request) { r.Host = "evil.example:8790" }, 403, CodeInsecureTransport},
		"unknown key":                    {func(r *http.Request) { r.Header.Set("Authorization", "Bearer rgk_"+strings.Repeat("A", 43)) }, 401, CodeUnauthorized},
		"empty key":                      {func(r *http.Request) { r.Header.Set("Authorization", "Bearer ") }, 401, CodeUnauthorized},
		"two keys":                       {func(r *http.Request) { r.Header.Add("Authorization", "Bearer "+token) }, 401, CodeUnauthorized},
		"key in the address":             {func(r *http.Request) { r.Header.Del("Authorization"); r.URL.RawQuery = "token=" + token }, 401, CodeUnauthorized},
		"another scheme":                 {func(r *http.Request) { r.Header.Set("Authorization", "Basic "+token) }, 401, CodeUnauthorized},
		"wrong key with the owner's cookie": {func(r *http.Request) {
			r.Header.Set("Authorization", "Bearer rgk_x")
			r.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookie})
		}, 401, CodeUnauthorized},
	} {
		req := keyRequest("GET", path, token, "")
		tc.change(req)
		rec := f.send(req)
		if rec.Code != tc.status {
			t.Errorf("%s: %d %s", name, rec.Code, rec.Body.String())
			continue
		}
		if tc.code != "" && errorOf(t, rec).Code != tc.code {
			t.Errorf("%s: %s", name, rec.Body.String())
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q", name, got)
		}
		if strings.Contains(rec.Body.String(), token[4:]) {
			t.Errorf("%s: the answer holds the key", name)
		}
	}
	if strings.Contains(f.log.String(), token[12:]) {
		t.Fatal("the service log holds the key")
	}

	// Over HTTPS the console has a name, and only that name counts.
	f.srv.cfg.BaseURL = "https://panel.example.com"
	req := keyRequest("GET", path, token, "")
	req.Host = "panel.example.com"
	f.expect(f.send(req), 200, "")
	req = keyRequest("GET", path, token, "")
	req.Host = "pgadmin.example.com"
	f.expect(f.send(req), 403, CodeInsecureTransport)
}

func TestKeyActsWithoutAPassword(t *testing.T) {
	f := newKeyFixture(t)
	token := f.key("cleaner", "postgres.destructive", "redis.destructive")
	cookie, _ := login(t, f.h)

	req := keyRequest("POST", postgresTruncatePath, token, `{"database_confirmation":"project_a"}`)
	req.AddCookie(&http.Cookie{Name: sessionCookieName, Value: cookie}) // never makes the owner the actor
	f.expect(f.send(req), 200, "")
	if got := f.audited("postgres.database.truncate"); len(got) != 1 || !strings.HasPrefix(got[0], "key cleaner|project_a|success|") {
		t.Fatalf("audit = %q", got)
	}
	f.expect(f.send(keyRequest("POST", postgresTruncatePath, token, `{"database_confirmation":"project_b"}`)), 400, CodeValidationError)

	// A client that knows the owner password must not send it around.
	for _, body := range []string{`{"database_confirmation":"project_a","owner_password":"` + ownerPassword + `"}`, `{"database_confirmation":"project_a","owner_password":"x"}`} {
		if got := f.expect(f.send(keyRequest("POST", postgresTruncatePath, token, body)), 400, CodeValidationError); got.Fields["owner_password"] != "not_with_key" {
			t.Fatalf("error = %+v", got)
		}
	}

	f.srv.cfg.FeaturePostgresTruncate = false
	f.expect(f.send(keyRequest("POST", postgresTruncatePath, token, `{"database_confirmation":"project_a"}`)), 403, CodeForbidden)
	if f.srv.changeAllowed(changes.Truncate) {
		t.Fatal("a key turned a switch")
	}

	f.expect(f.send(keyRequest("DELETE", "/api/v1/redis/users/worker", token, `{"username_confirmation":"worker"}`)), 200, "")
	if got := f.audited("redis.user.delete"); len(got) != 1 || !strings.HasPrefix(got[0], "key cleaner|worker|success|") {
		t.Fatalf("audit = %q", got)
	}
	f.expect(f.send(keyRequest("DELETE", "/api/v1/redis/keys", token, `{"ids":["`+keyID("shop:cart")+`"]}`)), 200, "")
	if _, there := f.redis.Keys["shop:cart"]; there {
		t.Fatal("the key is still there")
	}
}

func TestNewOwnerPasswordEndsTheKeys(t *testing.T) {
	f := newKeyFixture(t)
	token := f.key("old")
	cookie, csrf := login(t, f.h)
	f.expect(f.send(keyRequest("GET", "/api/v1/status", token, "")), 200, "")
	rec := f.send(authed("POST", "/api/v1/auth/password", cookie, csrf, `{"current_password":"`+ownerPassword+`","new_password":"another-owner-secret"}`))
	f.expect(rec, 200, "")
	f.expect(f.send(keyRequest("GET", "/api/v1/status", token, "")), 401, CodeUnauthorized)
	noneLeft := func() {
		t.Helper()
		var left int
		if err := f.srv.db.QueryRow(`SELECT count(*) FROM api_keys`).Scan(&left); err != nil || left != 0 {
			t.Fatalf("%d keys are left, %v", left, err)
		}
	}
	noneLeft()

	// Set anew on the server, even to the same password.
	token = f.key("newer")
	if _, err := auth.CreateOrReplaceOwner(f.srv.db, "admin", "another-owner-secret", true); err != nil {
		t.Fatal(err)
	}
	f.expect(f.send(keyRequest("GET", "/api/v1/status", token, "")), 401, CodeUnauthorized)
	noneLeft()
}

func TestWrongKeysAreSlowedDown(t *testing.T) {
	f := newKeyFixture(t)
	token := f.key("script")
	wrong := "rgk_" + strings.Repeat("A", 43)
	for i := range keyFailLimit {
		if rec := f.send(keyRequest("GET", "/api/v1/status", wrong, "")); rec.Code != 401 || rec.Header().Get("WWW-Authenticate") == "" {
			t.Fatalf("attempt %d: %d", i+1, rec.Code)
		}
	}
	for range 3 {
		rec := f.send(keyRequest("GET", "/api/v1/status", wrong, ""))
		f.expect(rec, 429, CodeRateLimited)
		if wait, err := strconv.Atoi(rec.Header().Get("Retry-After")); err != nil || wait < 60 || wait > 901 {
			t.Fatalf("Retry-After = %q", rec.Header().Get("Retry-After"))
		}
	}
	if got := f.audited("apikey.refused"); len(got) != 1 || !strings.HasPrefix(got[0], "||rate_limited|") {
		t.Fatalf("audit = %q", got)
	}
	// Someone who guesses must not be able to lock the owner's programs out.
	f.expect(f.send(keyRequest("GET", "/api/v1/status", token, "")), 200, "")
	f.srv.cfg.BaseURL = "https://console.example.com"
	other := keyRequest("GET", "/api/v1/status", wrong, "")
	other.Host = "console.example.com"
	other.Header.Set("CF-Connecting-IP", "198.51.100.9")
	f.expect(f.send(other), 401, CodeUnauthorized)
}

func TestLimitsOfOneKey(t *testing.T) {
	var limiter keyLimiter
	now := time.Now()
	var running []func()
	for i := range keyConcurrent {
		release, _ := limiter.take("a", now)
		if release == nil {
			t.Fatalf("request %d is refused", i+1)
		}
		running = append(running, release)
	}
	if release, wait := limiter.take("a", now); release != nil || wait <= 0 {
		t.Fatal("too many at once")
	}
	if release, _ := limiter.take("b", now); release == nil {
		t.Fatal("one key slows another down")
	}
	for _, release := range running {
		release()
	}
	for i := keyConcurrent; i < keyRateLimit; i++ {
		release, _ := limiter.take("a", now)
		if release == nil {
			t.Fatalf("request %d is refused", i+1)
		}
		release()
	}
	if release, wait := limiter.take("a", now.Add(10*time.Second)); release != nil || wait != 50*time.Second {
		t.Fatalf("over the limit: wait %v", wait)
	}
	if release, _ := limiter.take("a", now.Add(time.Minute)); release == nil {
		t.Fatal("a minute later")
	}

	f := newKeyFixture(t)
	token := f.key("busy")
	for i := range keyRateLimit {
		if rec := f.send(keyRequest("GET", "/api/v1/settings/changes", token, "")); rec.Code != 200 {
			t.Fatalf("request %d: %d %s", i+1, rec.Code, rec.Body.String())
		}
	}
	rec := f.send(keyRequest("GET", "/api/v1/settings/changes", token, ""))
	f.expect(rec, 429, CodeRateLimited)
	if rec.Header().Get("Retry-After") == "" {
		t.Fatal("no Retry-After")
	}
}

func TestRefusedKeyIsNotedOnce(t *testing.T) {
	f := newKeyFixture(t)
	token := f.key("curious")
	for range 3 {
		f.expect(f.send(keyRequest("GET", "/api/v1/postgres/databases", token, "")), 403, CodeForbidden)
		got := f.expect(f.send(keyRequest("POST", "/api/v1/terminal/open", token, `{"password":"x","cols":80,"rows":24}`)), 403, CodeConsoleOnly)
		if got.Message != consoleTerminal {
			t.Fatalf("message = %q", got.Message)
		}
	}
	if got := f.audited("apikey.refused"); len(got) != 2 || !strings.Contains(got[0], `"capability":"postgres.read"`) || !strings.Contains(got[1], `"capability":"console"`) {
		t.Fatalf("audit = %q", got)
	}
}

func TestManyAddressesOfOneKeyAreNotAllNoted(t *testing.T) {
	f := newKeyFixture(t)
	f.srv.cfg.BaseURL = "https://console.example.com"
	token := f.key("travels")
	for i := range keyUseAddresses + 5 {
		for range 2 {
			req := keyRequest("GET", "/api/v1/settings/changes", token, "")
			req.Host = "console.example.com"
			req.Header.Set("CF-Connecting-IP", fmt.Sprintf("198.51.100.%d", i+1))
			f.expect(f.send(req), 200, "")
		}
	}
	if got := f.audited("apikey.use"); len(got) != keyUseAddresses {
		t.Fatalf("%d rows", len(got))
	}
	// One more row, which the owner sees, says that later addresses are not noted.
	if got := f.audited("apikey.many_addresses"); len(got) != 1 {
		t.Fatalf("rows about too many addresses = %q", got)
	}
}

func TestKeyAddressBook(t *testing.T) {
	var book keyAddressBook
	now := time.Now()
	expect := func(id, address string, at time.Time, want addressNote) {
		t.Helper()
		if got := book.note(id, address, at); got != want {
			t.Fatalf("%s from %s = %d, want %d", id, address, got, want)
		}
	}
	expect("a", "2001:db8:1:2::1", now, addressNew)
	expect("a", "2001:db8:1:2:ffff::9", now, addressSeen) // the same network at home
	expect("a", "2001:db8:1:3::1", now, addressNew)
	expect("a", "::ffff:192.0.2.1", now, addressNew)
	expect("a", "::ffff:192.0.2.2", now, addressNew)
	expect("a", "", now, addressNew)
	for i := range keyUseAddresses - 5 {
		expect("a", fmt.Sprintf("198.51.100.%d", i), now, addressNew)
	}
	expect("a", "2001:db8:1:2::1", now, addressSeen)
	expect("a", "203.0.113.1", now, addressTooMany)
	expect("a", "203.0.113.2", now, addressSeen)
	expect("b", "203.0.113.2", now, addressNew)
	expect("a", "203.0.113.2", now.Add(keyUseNotice), addressNew)
	if len(book.keys) != 1 {
		t.Fatalf("%d keys kept", len(book.keys))
	}
}

func TestOpenAPIDescribesEveryRoute(t *testing.T) {
	f := newKeyFixture(t)
	rec := f.send(keyRequest("GET", "/api/v1/openapi.json", f.key("reader"), ""))
	f.expect(rec, 200, "")
	raw, _ := io.ReadAll(rec.Body)
	if strings.Contains(string(raw), "owner_password") {
		t.Fatal("the description asks a program for the owner password")
	}
	var document struct {
		OpenAPI string `json:"openapi"`
		Servers []struct{ URL string }
		Paths   map[string]map[string]struct {
			OperationID string `json:"operationId"`
			Summary     string
			Tags        []string
			Security    *[]map[string][]string
			Responses   map[string]any
			RequestBody any `json:"requestBody"`
			About       struct {
				Capabilities []string
				Effect       string
				Secret       bool
				Tool         *string
				ConsoleOnly  *string `json:"console_only"`
				Switch       *string
			} `json:"x-redgres"`
		}
	}
	if err := json.Unmarshal(raw, &document); err != nil {
		t.Fatal(err)
	}
	if document.OpenAPI != "3.1.1" || len(document.Servers) != 1 || document.Servers[0].URL != "http://127.0.0.1:8790" {
		t.Fatalf("document = %+v", document.Servers)
	}
	ids, tools, described := map[string]bool{}, map[string]bool{}, 0
	err := chi.Walk(f.h.(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		name := method + " " + route
		if name == "POST "+mcpPath {
			return nil
		}
		op, ok := document.Paths[route][strings.ToLower(method)]
		if !ok {
			t.Errorf("%s is not described", name)
			return nil
		}
		described++
		about := op.About
		if ids[op.OperationID] || op.OperationID == "" || op.Summary == "" || len(op.Tags) != 1 || len(op.Responses) != 2 {
			t.Errorf("%s: %+v", name, op)
		}
		ids[op.OperationID] = true
		capabilities, open := keyRoutes[name]
		if open != (about.ConsoleOnly == nil && !slices.Contains(openRoutes, name)) {
			t.Errorf("%s: console_only = %v", name, about.ConsoleOnly)
		}
		if open {
			if !slices.Equal(about.Capabilities, strings.Fields(capabilities)) || op.Security != nil {
				t.Errorf("%s: %+v", name, op)
			}
			if (about.Tool == nil) != slices.Contains(routesWithoutTool, name) {
				t.Errorf("%s has no tool", name)
			}
		}
		if about.Tool != nil {
			if tools[*about.Tool] || !strings.HasPrefix(*about.Tool, toolPrefix) || len(*about.Tool) > 50 || !open {
				t.Errorf("%s: tool %q", name, *about.Tool)
			}
			tools[*about.Tool] = true
		}
		if (method == "GET") != (about.Effect == "read") && !about.Secret && !strings.HasPrefix(route, "/api/v1/terminal/") && !strings.HasPrefix(route, "/api/v1/domain/oauth/") {
			t.Errorf("%s has the effect %q", name, about.Effect)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if want := len(keyRoutes) - len(routesWithoutTool); len(tools) != want {
		t.Errorf("%d tools, want %d", len(tools), want)
	}
	total := 0
	for _, methods := range document.Paths {
		total += len(methods)
	}
	if total != described {
		t.Errorf("%d operations for %d routes", total, described)
	}
}

func TestAPIAddressIsOneThatOpens(t *testing.T) {
	f := newKeyFixture(t)
	for listen, want := range map[string]string{
		"127.0.0.1:8790": "http://127.0.0.1:8790",
		"0.0.0.0:8791":   "http://127.0.0.1:8791",
		"[::]:8790":      "http://127.0.0.1:8790",
		":8790":          "http://127.0.0.1:8790",
		"[::1]:8790":     "http://[::1]:8790",
	} {
		f.srv.cfg.Address = listen
		if got := f.srv.apiAddress(httptest.NewRequest("GET", "/", nil)).Loopback; got != want {
			t.Errorf("%s: got %s, want %s", listen, got, want)
		}
	}
}
