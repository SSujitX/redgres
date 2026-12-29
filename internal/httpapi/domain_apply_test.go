package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func applyBody(t *testing.T, replace bool) string {
	t.Helper()
	if !replace {
		return domainApplyBody
	}
	return strings.TrimSuffix(domainApplyBody, "}") + `,"replace_existing":true}`
}

func errorFields(t *testing.T, raw []byte) (string, string, map[string]string) {
	t.Helper()
	var body errorBody
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body.Error.Code, body.Error.Message, body.Error.Fields
}

func TestDomainApplySurvivesClientDisconnect(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api.after = func(r *http.Request) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/dns_records") {
			cancel()
		}
		return false
	}
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody).WithContext(ctx))
	if rec.Code != http.StatusOK {
		t.Fatalf("apply = %d %s; %s", rec.Code, rec.Body.String(), api.counts())
	}
	if _, err := (domainStore{srv.db}).Get(context.Background()); err != nil {
		t.Fatalf("deployment not saved: %v", err)
	}
	if srv.ConsoleOrigin().Get() != "https://console.example.com" {
		t.Fatalf("console origin = %q", srv.ConsoleOrigin().Get())
	}
}

func TestDomainApplyCompensationRetriesTransientFailures(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	var deletes atomic.Int32
	api.before = func(r *http.Request) int {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/access/apps") {
			return http.StatusInternalServerError
		}
		if r.Method == http.MethodDelete && deletes.Add(1)%2 == 1 {
			return http.StatusServiceUnavailable
		}
		return 0
	}
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	if got := api.counts(); got != "tunnels=0 records=0 apps=0 policies=0" {
		t.Fatalf("orphans after compensation: %s", got)
	}
	if strings.Contains(rec.Body.String(), "remain") {
		t.Fatalf("complete cleanup reported leftovers: %s", rec.Body.String())
	}
	if auditCount(t, srv, "domain.apply", "failure") != 1 {
		t.Fatal("failure audit missing")
	}
}

func TestDomainApplyReportsLeftoversWhenCompensationFails(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	var logs bytes.Buffer
	srv.log = slog.New(slog.NewTextHandler(&logs, nil))
	api.before = func(r *http.Request) int {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/access/apps") {
			return http.StatusForbidden
		}
		if r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "/cfd_tunnel/") {
			return http.StatusInternalServerError
		}
		return 0
	}
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody))
	code, message, _ := errorFields(t, rec.Body.Bytes())
	if rec.Code != http.StatusForbidden || code != CodeForbidden || !strings.Contains(message, "can still be at Cloudflare") {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	if got := api.counts(); got != "tunnels=1 records=0 apps=0 policies=0" {
		t.Fatalf("left behind: %s", got)
	}
	if !strings.Contains(logs.String(), "domain.leftovers") || !strings.Contains(logs.String(), "kind=tunnel") {
		t.Fatalf("leftovers not logged: %s", logs.String())
	}
	var found bool
	for _, row := range auditRows(t, srv) {
		found = found || strings.HasPrefix(row, "domain.apply|failure|") && strings.Contains(row, `"leftover_count":1`)
	}
	if !found {
		t.Fatalf("leftovers not audited: %v", auditRows(t, srv))
	}
	if all := logs.String() + rec.Body.String(); strings.Contains(all, "token=") || strings.Contains(all, "fake-tunnel-token") || strings.Contains(all, "canary") {
		t.Fatalf("secret or upstream detail leaked: %s", all)
	}
}

// A create whose reply is lost still happened; its id is unknown to the caller.
func TestDomainApplyCompensationFindsResourcesWithLostReplies(t *testing.T) {
	for _, suffix := range []string{"/cfd_tunnel", "/dns_records", "/access/apps"} {
		t.Run(suffix, func(t *testing.T) {
			_, handler, cookie, csrf, api := newCFServer(t)
			api.after = func(r *http.Request) bool {
				return r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, suffix)
			}
			rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
			}
			if got := api.counts(); got != "tunnels=0 records=0 apps=0 policies=0" {
				t.Fatalf("orphans: %s", got)
			}
		})
	}
}

func TestDomainApplyReportsConflictsBeforeAnyChange(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	foreign := api.seedTunnel("office", "down")
	owned := []string{
		api.seedRecord("console.example.com", "A", "198.51.100.1", ""), // a CNAME would collide with it
		api.seedRecord("db.example.com", "A", "198.51.100.2", "my database"),
		api.seedRecord("rs.example.com", "CNAME", "elsewhere.example.net", ""),
		api.seedRecord("redis.example.com", "CNAME", foreign+".cfargotunnel.com", ""),
	}
	app := api.seedApp("Company login", "pgadmin.example.com/admin")
	unrelated := api.seedRecord("console.example.com", "TXT", "verification", "")

	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody))
	code, message, fields := errorFields(t, rec.Body.Bytes())
	want := map[string]string{
		"hostnames.console": "exists", "hostnames.db": "exists", "hostnames.rs": "exists",
		"hostnames.pgadmin": "exists", "hostnames.redisinsight": "exists",
	}
	if rec.Code != http.StatusConflict || code != CodeConflict || message != "Existing Cloudflare resources use these hostnames" || !reflect.DeepEqual(fields, want) {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	if got := api.mutations(); len(got) != 0 {
		t.Fatalf("conflict changed Cloudflare: %v", got)
	}
	if state := serve(handler, authed(http.MethodGet, "/api/v1/domain", cookie, csrf, "")).Body.String(); strings.Contains(state, "discover_zone") {
		t.Fatalf("the question is shown as a step that failed: %s", state)
	}

	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, applyBody(t, true))); rec.Code != http.StatusOK {
		t.Fatalf("replace = %d %s", rec.Code, rec.Body.String())
	}
	for _, id := range owned {
		if api.hasRecord(id) {
			t.Fatalf("record %s was not replaced", id)
		}
	}
	if api.hasApp(app) {
		t.Fatal("access app was not replaced")
	}
	if !api.hasRecord(unrelated) {
		t.Fatal("a TXT record that does not conflict was deleted")
	}
}

func TestDomainApplyReplacesOwnLeftoversWithoutAsking(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	before := api.counts()
	// The server was reinstalled without a disconnect: control state is gone.
	if err := (domainStore{srv.db}).Clear(context.Background()); err != nil {
		t.Fatal(err)
	}
	mustApply(t, handler, cookie, csrf)
	if got := api.counts(); got != before {
		t.Fatalf("resources = %s, want %s", got, before)
	}
}

func TestDomainApplyReplacesUnmarkedLeftoverTunnelRecords(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	old := api.seedTunnel("redgres-old.example.com", "down")
	ours := api.seedRecord("console.example.com", "CNAME", old+".cfargotunnel.com", "")
	gone := api.seedRecord("pgadmin.example.com", "CNAME", "11111111-2222-4333-8444-555555555555.cfargotunnel.com", "")
	mustApply(t, handler, cookie, csrf)
	if api.hasRecord(ours) || api.hasRecord(gone) {
		t.Fatal("leftover tunnel records were kept")
	}
}

func TestDomainApplyAsksBeforeTakingOverALiveRedgres(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	live := api.seedTunnel("redgres-other.example.com", "healthy")
	kept := api.seedRecord("db.example.com", "A", "198.51.100.9", "Managed by Redgres (tunnel "+live+")")
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody))
	if rec.Code != http.StatusConflict || !api.hasRecord(kept) || len(api.mutations()) != 0 {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDomainApplyDetectsActiveTunnelBeforeAnyChange(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	api.seedTunnel("redgres-console.example.com", "healthy")
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, applyBody(t, true)))
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "Another server is still connected to this domain. Disconnect the domain there, or turn that server off, then try again.") {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	if got := api.mutations(); len(got) != 0 {
		t.Fatalf("changed Cloudflare: %v", got)
	}
}

// Deleting such an app would drop Access protection from a hostname the owner
// never named in this request.
func TestDomainApplyNeverDeletesAnAccessAppThatProtectsOtherHostnames(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	app := api.seedApp("Company", "console.example.com", "console.example.com", "payroll.example.com")
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, applyBody(t, true)))
	_, _, fields := errorFields(t, rec.Body.Bytes())
	if rec.Code != http.StatusConflict || fields["hostnames.console"] != "exists" || !api.hasApp(app) || len(api.mutations()) != 0 {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDomainApplyRejectsHostnamesOutsideTheZoneOrRepeated(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	for _, hosts := range []string{
		`{"console":"console.other.com"}`,
		`{"console":"console.notexample.com"}`,
		`{"console":"db.example.com"}`,
	} {
		rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, `{"zone":"example.com","origin_ip":"203.0.113.10","hostnames":`+hosts+`}`))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("%s = %d %s", hosts, rec.Code, rec.Body.String())
		}
	}
	if got := api.mutations(); len(got) != 0 {
		t.Fatalf("changed Cloudflare: %v", got)
	}
}

func TestDomainApplyActivatesToolURLsWhenTLSCannotBeQueued(t *testing.T) {
	srv, handler, cookie, csrf, _ := newCFServer(t)
	useTLSHelper(t, srv)
	srv.cfg.TLSIssueRequestFile = filepath.Join(t.TempDir(), "missing", "tls-issue.request")
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	if srv.cfg.PgAdminURL != "https://pgadmin.example.com" || srv.ConsoleOrigin().Get() != "https://console.example.com" {
		t.Fatalf("saved deployment is not active: %q %q", srv.cfg.PgAdminURL, srv.ConsoleOrigin().Get())
	}
}

func TestDomainAccessPolicyFailureLeavesNoAllowPolicy(t *testing.T) {
	cases := map[string]func(t *testing.T, srv *Server, api *cfAPI){
		"third create fails": func(t *testing.T, _ *Server, api *cfAPI) {
			var creates atomic.Int32
			api.before = func(r *http.Request) int {
				if r.Method == http.MethodPost && creates.Add(1) == 3 {
					return http.StatusInternalServerError
				}
				return 0
			}
		},
		"second reply is lost": func(t *testing.T, _ *Server, api *cfAPI) {
			var creates atomic.Int32
			api.after = func(r *http.Request) bool { return r.Method == http.MethodPost && creates.Add(1) == 2 }
		},
		"save fails": func(t *testing.T, srv *Server, _ *cfAPI) {
			if _, err := srv.db.Exec(`CREATE TRIGGER no_domain_update BEFORE UPDATE ON domain_deployment BEGIN SELECT RAISE(ABORT, 'disk'); END`); err != nil {
				t.Fatal(err)
			}
		},
	}
	for name, prepare := range cases {
		t.Run(name, func(t *testing.T) {
			srv, handler, cookie, csrf, api := newCFServer(t)
			mustApply(t, handler, cookie, csrf)
			prepare(t, srv, api)
			rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/access-policy", cookie, csrf, `{"emails":["owner@example.com"]}`))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("access policy = %d %s", rec.Code, rec.Body.String())
			}
			if got := api.counts(); !strings.HasSuffix(got, "policies=0") {
				t.Fatalf("allow policy left live: %s", got)
			}
			if auditCount(t, srv, "domain.access.allow", "failure") != 1 || auditCount(t, srv, "domain.access.allow", "success") != 0 {
				t.Fatalf("audit = %v", auditRows(t, srv))
			}
		})
	}
}

func TestDomainAccessPolicySurvivesClientDisconnect(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api.after = func(r *http.Request) bool {
		if r.Method == http.MethodPost {
			cancel()
		}
		return false
	}
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/access-policy", cookie, csrf, `{"emails":["owner@example.com"]}`).WithContext(ctx))
	if rec.Code != http.StatusOK || !strings.HasSuffix(api.counts(), "policies=3") {
		t.Fatalf("access policy = %d %s; %s", rec.Code, rec.Body.String(), api.counts())
	}
}

func TestDomainFailuresAreAudited(t *testing.T) {
	block := func(t *testing.T, srv *Server) {
		if _, err := srv.db.Exec(`CREATE TRIGGER no_insert BEFORE INSERT ON domain_deployment BEGIN SELECT RAISE(ABORT, 'disk'); END;
CREATE TRIGGER no_update BEFORE UPDATE ON domain_deployment BEGIN SELECT RAISE(ABORT, 'disk'); END`); err != nil {
			t.Fatal(err)
		}
	}
	manual := `{"dns_provider":"manual","zone":"example.com","origin_ip":"203.0.113.10"}`
	manualApply := func(t *testing.T, srv *Server, handler http.Handler, cookie, csrf string) {
		if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, manual)); rec.Code != http.StatusOK {
			t.Fatalf("manual apply = %d %s", rec.Code, rec.Body.String())
		}
	}
	cases := []struct {
		action, path, body string
		prepare            func(t *testing.T, srv *Server, handler http.Handler, cookie, csrf string)
	}{
		{"domain.manual.apply", "/api/v1/domain/apply", manual, func(t *testing.T, srv *Server, _ http.Handler, _, _ string) { block(t, srv) }},
		{"domain.manual.access", "/api/v1/domain/manual/confirm-access", `{}`, func(t *testing.T, srv *Server, h http.Handler, cookie, csrf string) {
			manualApply(t, srv, h, cookie, csrf)
			block(t, srv)
		}},
		{"domain.confirm_reachable", "/api/v1/domain/confirm-reachable", `{}`, func(t *testing.T, srv *Server, h http.Handler, cookie, csrf string) {
			manualApply(t, srv, h, cookie, csrf)
			if rec := serve(h, authed(http.MethodPost, "/api/v1/domain/manual/confirm-access", cookie, csrf, `{}`)); rec.Code != http.StatusOK {
				t.Fatal(rec.Body.String())
			}
			srv.cfg.EnvFile = t.TempDir() // not a file
		}},
		{"domain.token.set", "/api/v1/domain/token", `{"token":"canary-token"}`, func(t *testing.T, srv *Server, _ http.Handler, _, _ string) {
			srv.cfg.CloudflareTokenFile = filepath.Join(t.TempDir(), "missing", "token")
		}},
		{"domain.oauth.client", "/api/v1/domain/oauth-client", `{"client_id":"cid","client_secret":"canary-secret"}`, func(t *testing.T, srv *Server, _ http.Handler, _, _ string) {
			srv.cfg.CloudflareOAuthClientFile = filepath.Join(t.TempDir(), "missing", "client")
		}},
	}
	for _, tc := range cases {
		t.Run(tc.action, func(t *testing.T) {
			srv, handler, cookie, csrf, _ := newDomainServer(t)
			tc.prepare(t, srv, handler, cookie, csrf)
			rec := serve(handler, authed(http.MethodPost, tc.path, cookie, csrf, tc.body))
			if rec.Code != http.StatusServiceUnavailable {
				t.Fatalf("%s = %d %s", tc.path, rec.Code, rec.Body.String())
			}
			if auditCount(t, srv, tc.action, "failure") != 1 {
				t.Fatalf("audit = %v", auditRows(t, srv))
			}
			if strings.Contains(strings.Join(auditRows(t, srv), "\n"), "canary") {
				t.Fatal("audit leaked a secret")
			}
		})
	}
}

func TestDomainSecretFilesAreReplacedAtomically(t *testing.T) {
	path := filepath.Join(t.TempDir(), "token")
	if err := writeTokenFile(path, "first"); err != nil {
		t.Fatal(err)
	}
	reader, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	os.SameFile(reader, reader) // Windows loads the file identity lazily, by path
	if err := writeTokenFile(path, "second"); err != nil {
		t.Fatal(err)
	}
	now, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(reader, now) {
		t.Fatal("token file was rewritten in place; a crash would leave a truncated secret")
	}
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil || len(entries) != 1 {
		t.Fatalf("temporary files left: %v %v", entries, err)
	}
}

func TestDomainApplyCompensatesOnItsOwnTimeBudget(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	srv.domainTimeouts.work = 400 * time.Millisecond
	api.before = func(r *http.Request) int {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/access/apps") {
			time.Sleep(600 * time.Millisecond)
		}
		return 0
	}
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody))
	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	api.mu.Lock()
	tunnels, records := len(api.tunnels), len(api.records)
	api.mu.Unlock()
	if tunnels != 0 || records != 0 {
		t.Fatalf("timed-out apply left %d tunnels and %d records", tunnels, records)
	}
}

// Confirm and apply change the live configuration while other requests read it.
func TestDomainConfigUpdatesAreSynchronized(t *testing.T) {
	srv, _, _, _, _ := newDomainServer(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(2)
		go func() {
			defer wg.Done()
			for range 200 {
				srv.activateToolPublicURLs(domainHostnames{PgAdmin: "pgadmin.example.com", RedisInsight: "redis.example.com"})
			}
		}()
		go func() {
			defer wg.Done()
			for range 200 {
				_ = srv.toolPublicURL("pgadmin")
				_ = srv.originAllowed(httptest.NewRequest(http.MethodPost, "/", nil))
			}
		}()
	}
	wg.Wait()
}
