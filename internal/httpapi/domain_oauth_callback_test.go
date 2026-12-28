package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

type oauthFlow struct {
	srv           *Server
	api           *cfAPI
	handler       http.Handler
	cookie, csrf  string
	state         string
	binding       *http.Cookie
	exchanges     atomic.Int32
	exchangeFails atomic.Bool
}

func oauthClientBody(password string) string {
	return `{"client_id":"cid","client_secret":"csecret","owner_password":"` + password + `"}`
}

func oauthStartBody(password string) string { return `{"owner_password":"` + password + `"}` }

func startOAuthFlow(t *testing.T) *oauthFlow {
	t.Helper()
	srv, handler, cookie, csrf, api := newCFServer(t)
	f := &oauthFlow{srv: srv, api: api, handler: handler, cookie: cookie, csrf: csrf}
	mustApply(t, handler, cookie, csrf)
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.exchanges.Add(1)
		if f.exchangeFails.Load() {
			http.Error(w, "canary-provider-detail", http.StatusBadRequest)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "oauth-access-canary", "refresh_token": "oauth-refresh-canary", "expires_in": 3600})
	}))
	t.Cleanup(provider.Close)
	dir := t.TempDir()
	srv.cfg.CloudflareOAuthClientFile = filepath.Join(dir, "client.json")
	srv.cfg.CloudflareOAuthTokenFile = filepath.Join(dir, "token.json")
	srv.cfg.CloudflareOAuthAuthURL = provider.URL + "/auth"
	srv.cfg.CloudflareOAuthTokenURL = provider.URL + "/token"
	srv.cfg.CloudflareOAuthRevokeURL = provider.URL + "/revoke"
	srv.cfg.CookieSecure = true
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/oauth-client", cookie, csrf, oauthClientBody(ownerPassword))); rec.Code != http.StatusOK {
		t.Fatalf("oauth client = %d %s", rec.Code, rec.Body.String())
	}
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/oauth/start", cookie, csrf, oauthStartBody(ownerPassword)))
	if rec.Code != http.StatusOK {
		t.Fatalf("oauth start = %d %s", rec.Code, rec.Body.String())
	}
	var body struct {
		AuthorizeURL string `json:"authorize_url"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	u, err := url.Parse(body.AuthorizeURL)
	if err != nil {
		t.Fatal(err)
	}
	f.state = u.Query().Get("state")
	if cookies := rec.Result().Cookies(); len(cookies) > 0 {
		f.binding = cookies[0]
	}
	return f
}

// callback mimics the cross-site redirect from Cloudflare: the SameSite=Strict
// session cookie is never on the request.
func (f *oauthFlow) callback(query string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
	req := httptest.NewRequest(http.MethodGet, "/api/v1/domain/oauth/callback?"+query, nil)
	for _, c := range cookies {
		if c != nil {
			req.AddCookie(&http.Cookie{Name: c.Name, Value: c.Value})
		}
	}
	return serve(f.handler, req)
}

func (f *oauthFlow) wantFailed(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?oauth=failed" {
		t.Fatalf("callback = %d location=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if _, err := os.Stat(f.srv.cfg.CloudflareOAuthTokenFile); !os.IsNotExist(err) {
		t.Fatal("rejected callback stored an OAuth token")
	}
	if _, err := os.Stat(f.srv.cfg.CloudflareTokenFile); err != nil {
		t.Fatal("rejected callback removed the API token")
	}
}

func TestDomainOAuthCallbackWorksWithoutSessionCookie(t *testing.T) {
	f := startOAuthFlow(t)
	rec := f.callback("code=good&state="+f.state, f.binding)
	if rec.Code != http.StatusFound || rec.Header().Get("Location") != "/?oauth=connected" {
		t.Fatalf("callback = %d location=%q body=%s", rec.Code, rec.Header().Get("Location"), rec.Body.String())
	}
	if f.binding == nil || !f.binding.HttpOnly || !f.binding.Secure || f.binding.SameSite != http.SameSiteLaxMode ||
		f.binding.Path != "/api/v1/domain/oauth/callback" || f.binding.MaxAge != 600 {
		t.Fatalf("binding cookie attributes = %+v", f.binding)
	}
	cleared := rec.Result().Cookies()
	if len(cleared) != 1 || cleared[0].Name != f.binding.Name || cleared[0].MaxAge >= 0 || cleared[0].Path != f.binding.Path {
		t.Fatalf("binding cookie not cleared: %+v", cleared)
	}
	if _, err := os.Stat(f.srv.cfg.CloudflareOAuthTokenFile); err != nil {
		t.Fatal("OAuth token was not stored")
	}
	if auditCount(t, f.srv, "domain.oauth.connect", "success") != 1 {
		t.Fatal("missing success audit")
	}
	for _, row := range auditRows(t, f.srv) {
		for _, secret := range []string{"canary", f.state, f.binding.Value, "code=good"} {
			if strings.Contains(row, secret) {
				t.Fatalf("audit leaked a secret: %s", row)
			}
		}
	}
	if _, ok := f.srv.oauth.current(); ok {
		t.Fatal("the finished flow is still pending")
	}
}

func TestDomainOAuthPendingStoresOnlyHashes(t *testing.T) {
	f := startOAuthFlow(t)
	if f.binding == nil {
		t.Fatal("oauth/start set no binding cookie")
	}
	pending, ok := f.srv.oauth.current()
	if !ok || pending.stateHash == f.state || pending.bindingHash == f.binding.Value || pending.bindingHash == "" {
		t.Fatal("the pending flow keeps a raw value")
	}
	var rows int
	if err := f.srv.db.QueryRow(`SELECT COUNT(*) FROM domain_oauth_pending`).Scan(&rows); err != nil || rows != 0 {
		t.Fatalf("the flow was written to disk: %d rows, %v", rows, err)
	}
}

func TestDomainOAuthCallbackRejects(t *testing.T) {
	cases := map[string]struct {
		prepare func(t *testing.T, f *oauthFlow)
		query   func(f *oauthFlow) string
		cookie  func(f *oauthFlow) *http.Cookie
	}{
		"no binding cookie": {cookie: func(*oauthFlow) *http.Cookie { return nil }},
		"wrong binding cookie": {cookie: func(f *oauthFlow) *http.Cookie {
			return &http.Cookie{Name: f.binding.Name, Value: strings.Repeat("0", 64)}
		}},
		"wrong state":   {query: func(*oauthFlow) string { return "code=good&state=" + strings.Repeat("0", 64) }},
		"missing code":  {query: func(f *oauthFlow) string { return "state=" + f.state }},
		"missing state": {query: func(*oauthFlow) string { return "code=good" }},
		"denied by owner": {query: func(f *oauthFlow) string {
			return "error=access_denied&error_description=canary-provider-detail&state=" + f.state
		}},
		"expired flow": {prepare: func(t *testing.T, f *oauthFlow) {
			f.srv.oauth.pending.createdAt = time.Now().Add(-11 * time.Minute)
		}},
		"session logged out": {prepare: func(t *testing.T, f *oauthFlow) {
			if rec := serve(f.handler, authed(http.MethodPost, "/api/v1/auth/logout", f.cookie, f.csrf, "")); rec.Code != http.StatusOK {
				t.Fatalf("logout = %d", rec.Code)
			}
		}},
		// SQLite reuses the session row id, so a later login must not adopt the flow.
		"logged out and in again": {prepare: func(t *testing.T, f *oauthFlow) { login(t, f.handler) }},
		"session expired": {prepare: func(t *testing.T, f *oauthFlow) {
			old := time.Now().UTC().Add(-time.Minute).Format(time.RFC3339Nano)
			if _, err := f.srv.db.Exec(`UPDATE sessions SET idle_expires_at = ?`, old); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := startOAuthFlow(t)
			if f.binding == nil {
				t.Fatal("oauth/start set no binding cookie")
			}
			if tc.prepare != nil {
				tc.prepare(t, f)
			}
			query, cookie := "code=good&state="+f.state, f.binding
			if tc.query != nil {
				query = tc.query(f)
			}
			if tc.cookie != nil {
				cookie = tc.cookie(f)
			}
			f.wantFailed(t, f.callback(query, cookie))
			if f.exchanges.Load() != 0 {
				t.Fatal("rejected callback reached the token endpoint")
			}
			if auditCount(t, f.srv, "domain.oauth.connect", "failure") != 1 {
				t.Fatalf("failure audit rows: %v", auditRows(t, f.srv))
			}
		})
	}
}

func TestDomainOAuthCallbackIsSingleUse(t *testing.T) {
	f := startOAuthFlow(t)
	f.exchangeFails.Store(true)
	f.wantFailed(t, f.callback("code=good&state="+f.state, f.binding))
	f.exchangeFails.Store(false)
	f.wantFailed(t, f.callback("code=good&state="+f.state, f.binding))
	if n := f.exchanges.Load(); n != 1 {
		t.Fatalf("token exchanges = %d, want 1", n)
	}
}

func TestDomainOAuthCallbackWithoutAnyFlowIsNotAudited(t *testing.T) {
	f := startOAuthFlow(t)
	f.wantFailed(t, f.callback("code=x&state=y"))
	if auditCount(t, f.srv, "domain.oauth.connect", "failure") != 0 {
		t.Fatal("anonymous garbage must not write audit rows")
	}
}

// An authorization at Cloudflare changes DNS and Access just as a token does.
func TestDomainOAuthTakesTheOwnerPassword(t *testing.T) {
	for title, tc := range map[string]struct {
		path, action string
		body         func(password string) string
	}{
		"client": {"/api/v1/domain/oauth-client", "domain.oauth.client", oauthClientBody},
		"start":  {"/api/v1/domain/oauth/start", "domain.oauth.connect", oauthStartBody},
	} {
		for name, password := range map[string]string{"without": "", "wrong": "not-it"} {
			t.Run(title+" "+name, func(t *testing.T) {
				f := startOAuthFlow(t)
				before, _ := f.srv.oauth.current()
				client := readText(t, f.srv.cfg.CloudflareOAuthClientFile)
				rec := serve(f.handler, authed(http.MethodPost, tc.path, f.cookie, f.csrf, strings.Replace(tc.body(password), "csecret", "another", 1)))
				if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), CodeReauthRequired) || len(rec.Result().Cookies()) != 0 {
					t.Fatalf("%d %s", rec.Code, rec.Body.String())
				}
				if readText(t, f.srv.cfg.CloudflareOAuthClientFile) != client {
					t.Fatal("the client that worked was replaced")
				}
				if after, ok := f.srv.oauth.current(); !ok || after.stateHash != before.stateHash {
					t.Fatal("another sign-in at Cloudflare began")
				}
				if auditCount(t, f.srv, tc.action, "failure") != 1 {
					t.Fatalf("audit = %v", auditRows(t, f.srv))
				}
			})
		}
	}
}

// Before a domain is connected there is no authorization that the client could end.
func TestDomainOAuthClientWithoutADomainTakesNoPassword(t *testing.T) {
	srv, handler, cookie, csrf, _ := newDomainServer(t)
	srv.cfg.CloudflareOAuthClientFile = filepath.Join(t.TempDir(), "client.json")
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/oauth-client", cookie, csrf, `{"client_id":"cid","client_secret":"csecret"}`)); rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}

func TestDomainOAuthKeepsWhatWorksWhenTheNewGrantDoesNot(t *testing.T) {
	for name, tc := range map[string]struct {
		zones  []map[string]any
		before func(r *http.Request) int
	}{
		"another account": {zones: []map[string]any{{"id": "zone-9", "name": "example.com", "status": "active", "account": map[string]any{"id": "acct-9"}}}},
		"no domain":       {zones: []map[string]any{}},
		"can only read":   {before: func(r *http.Request) int { return map[bool]int{true: 403}[r.Method == http.MethodPatch] }},
		"no answer":       {before: func(*http.Request) int { return 502 }},
	} {
		t.Run(name, func(t *testing.T) {
			f := startOAuthFlow(t)
			f.api.mu.Lock()
			if tc.zones != nil {
				f.api.zones = tc.zones
			}
			f.api.before = tc.before
			f.api.mu.Unlock()
			f.wantFailed(t, f.callback("code=good&state="+f.state, f.binding))
			if f.exchanges.Load() != 1 || auditCount(t, f.srv, "domain.oauth.connect", "failure") != 1 {
				t.Fatalf("exchanges = %d, audit = %v", f.exchanges.Load(), auditRows(t, f.srv))
			}
		})
	}
}

func TestDomainOAuthOfADomainSetUpByHand(t *testing.T) {
	f := startOAuthFlow(t)
	dep, err := (domainStore{f.srv.db}).Get(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	dep.DNSProvider = "manual"
	if err := (domainStore{f.srv.db}).Save(t.Context(), dep); err != nil {
		t.Fatal(err)
	}
	rec := serve(f.handler, authed(http.MethodPost, "/api/v1/domain/oauth/start", f.cookie, f.csrf, oauthStartBody(ownerPassword)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), manualDomainMessage) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}
