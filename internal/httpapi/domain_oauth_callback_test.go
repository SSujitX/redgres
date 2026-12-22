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
	handler       http.Handler
	cookie, csrf  string
	state         string
	binding       *http.Cookie
	exchanges     atomic.Int32
	exchangeFails atomic.Bool
}

func startOAuthFlow(t *testing.T) *oauthFlow {
	t.Helper()
	srv, handler, cookie, csrf, _ := newCFServer(t)
	f := &oauthFlow{srv: srv, handler: handler, cookie: cookie, csrf: csrf}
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
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/oauth-client", cookie, csrf, `{"client_id":"cid","client_secret":"csecret"}`)); rec.Code != http.StatusOK {
		t.Fatalf("oauth client = %d %s", rec.Code, rec.Body.String())
	}
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/oauth/start", cookie, csrf, `{}`))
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
	var stored string
	if err := f.srv.db.QueryRow(`SELECT COUNT(*) FROM domain_oauth_pending`).Scan(&stored); err != nil || stored != "0" {
		t.Fatalf("pending rows = %s err=%v", stored, err)
	}
}

func TestDomainOAuthPendingStoresOnlyHashes(t *testing.T) {
	f := startOAuthFlow(t)
	if f.binding == nil {
		t.Fatal("oauth/start set no binding cookie")
	}
	var stateHash, bindingHash string
	if err := f.srv.db.QueryRow(`SELECT state_hash, binding_hash FROM domain_oauth_pending`).Scan(&stateHash, &bindingHash); err != nil {
		t.Fatal(err)
	}
	if stateHash == f.state || bindingHash == f.binding.Value || bindingHash == "" {
		t.Fatal("pending row stores a raw value")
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
			old := time.Now().UTC().Add(-11 * time.Minute).Format(time.RFC3339Nano)
			if _, err := f.srv.db.Exec(`UPDATE domain_oauth_pending SET created_at = ?`, old); err != nil {
				t.Fatal(err)
			}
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
