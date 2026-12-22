package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/bootstrap"
)

func TestDomainDisconnectSurvivesClientDisconnect(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	api.after = func(r *http.Request) bool {
		if r.Method == http.MethodDelete {
			cancel()
		}
		return false
	}
	rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, "").WithContext(ctx))
	if rec.Code != http.StatusOK || api.counts() != "tunnels=0 records=0 apps=0 policies=0" {
		t.Fatalf("disconnect = %d %s; %s", rec.Code, rec.Body.String(), api.counts())
	}
}

func TestDomainDisconnectCountsMissingResourcesAsDeleted(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	api.mu.Lock()
	clear(api.tunnels)
	clear(api.records)
	clear(api.apps)
	api.mu.Unlock()
	if rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, "")); rec.Code != http.StatusOK {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDomainDisconnectRetriesTransientFailures(t *testing.T) {
	_, handler, cookie, csrf, api := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	failed := map[string]bool{}
	api.before = func(r *http.Request) int {
		api.mu.Lock()
		defer api.mu.Unlock()
		if r.Method == http.MethodDelete && !failed[r.URL.Path] {
			failed[r.URL.Path] = true
			return http.StatusBadGateway
		}
		return 0
	}
	if rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, "")); rec.Code != http.StatusOK {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body.String())
	}
}

// A pending disconnect blocks every other mutation, so the owner must still be
// able to replace the credential it is waiting for.
func TestDomainDisconnectCanRecoverWithANewToken(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	revoked := true
	api.before = func(r *http.Request) int {
		if revoked {
			return http.StatusForbidden
		}
		return 0
	}
	rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, ""))
	if rec.Code != http.StatusForbidden || !strings.Contains(rec.Body.String(), "Cloudflare token is unauthorized") {
		t.Fatalf("disconnect with revoked token = %d %s", rec.Code, rec.Body.String())
	}
	if err := os.Remove(srv.cfg.CloudflareTokenFile); err != nil {
		t.Fatal(err)
	}
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/token", cookie, csrf, `{"token":"new-token"}`)); rec.Code != http.StatusOK {
		t.Fatalf("token while disconnect pending = %d %s", rec.Code, rec.Body.String())
	}
	revoked = false
	if rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, "")); rec.Code != http.StatusOK {
		t.Fatalf("disconnect retry = %d %s", rec.Code, rec.Body.String())
	}
}

func confirmServer(t *testing.T) (*Server, http.Handler, string, string, string) {
	t.Helper()
	srv, handler, cookie, csrf, _ := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/access-policy", cookie, csrf, `{"emails":["owner@example.com"]}`)); rec.Code != http.StatusOK {
		t.Fatal(rec.Body.String())
	}
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	helper := filepath.Join(dir, "helper.sh")
	script := "#!/bin/sh\necho ran > '" + ran + "'\n"
	if runtime.GOOS == "windows" {
		helper = filepath.Join(dir, "helper.bat")
		script = "@echo off\r\necho ran> \"" + ran + "\"\r\n"
	}
	if err := os.WriteFile(helper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	srv.cfg.BootstrapUFWRemoveCmd = helper
	return srv, handler, cookie, csrf, ran
}

func TestDomainConfirmReachableWaitsForTheRootHelper(t *testing.T) {
	cases := map[string]struct {
		act  func(request, failed string) error
		want string
	}{
		"removed": {func(request, _ string) error { return os.Remove(request) }, `"bootstrap_ufw_removed":true`},
		"failed":  {func(request, failed string) error { return os.Rename(request, failed) }, `"bootstrap_ufw_removed":false`},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv, handler, cookie, csrf, ran := confirmServer(t)
			request := bootstrap.UFWRemoveRequestPath(srv.cfg.SQLitePath)
			failed := filepath.Join(filepath.Dir(request), "bootstrap-ufw-remove.failed")
			// A failure left by an earlier attempt must not decide this one.
			if err := os.WriteFile(failed, []byte("1\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() {
				// Windows refuses to rename a file the app still has open.
				var err error
				for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
					if err = tc.act(request, failed); err == nil {
						break
					}
				}
				done <- err
			}()
			rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/confirm-reachable", cookie, csrf, `{}`))
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), tc.want) || !strings.Contains(rec.Body.String(), `"bootstrap_ufw_attempted":true`) {
				t.Fatalf("confirm = %d %s", rec.Code, rec.Body.String())
			}
			if _, err := os.Stat(ran); !os.IsNotExist(err) {
				t.Fatal("the unprivileged app executed the root helper")
			}
		})
	}
}

func TestDomainConfirmReachableReportsAnUnansweredFirewallRequest(t *testing.T) {
	srv, handler, cookie, csrf, _ := confirmServer(t)
	srv.domainTimeouts.ufwWait = 200 * time.Millisecond
	boot := &fakeBootstrap{open: true}
	srv.SetBootstrapCloser(boot)
	rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/confirm-reachable", cookie, csrf, `{}`))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), `"bootstrap_ufw_removed":false`) {
		t.Fatalf("confirm = %d %s", rec.Code, rec.Body.String())
	}
	eventually(t, "bootstrap close", func() bool { return !boot.Open() })
}

func TestSSHForwardCanSignInAfterThePublicAddressIsGone(t *testing.T) {
	srv, _ := testServer(t, nil)
	seedOwner(t, srv)
	srv.cfg.BaseURL = "https://console.example.com"
	handler := srv.Handler()
	for _, tc := range []struct {
		name, remote, host, origin, cf string
		want                           int
	}{
		{"forwarded port", "127.0.0.1:50000", "127.0.0.1:9000", "http://127.0.0.1:9000", "", http.StatusOK},
		{"localhost name", "127.0.0.1:50000", "localhost:8790", "http://localhost:8790", "", http.StatusOK},
		{"IPv6 loopback", "[::1]:50000", "[::1]:8790", "http://[::1]:8790", "", http.StatusOK},
		{"another local app", "127.0.0.1:50000", "127.0.0.1:8790", "http://127.0.0.1:3000", "", http.StatusForbidden},
		{"DNS rebinding", "127.0.0.1:50000", "evil.example:8790", "http://evil.example:8790", "", http.StatusForbidden},
		{"through the tunnel", "127.0.0.1:50000", "127.0.0.1:8790", "http://127.0.0.1:8790", "203.0.113.9", http.StatusForbidden},
		{"remote peer", "203.0.113.9:50000", "127.0.0.1:8790", "http://127.0.0.1:8790", "", http.StatusForbidden},
		{"no origin", "127.0.0.1:50000", "127.0.0.1:8790", "", "", http.StatusForbidden},
	} {
		req := httptest.NewRequest(http.MethodPost, "/api/v1/auth/login", strings.NewReader(`{"username":"admin","password":"`+ownerPassword+`"}`))
		req.Header.Set("Content-Type", "application/json")
		req.RemoteAddr, req.Host = tc.remote, tc.host
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		if tc.cf != "" {
			req.Header.Set("CF-Connecting-IP", tc.cf)
		}
		if rec := serve(handler, req); rec.Code != tc.want {
			t.Errorf("%s: login = %d, want %d: %s", tc.name, rec.Code, tc.want, rec.Body.String())
		}
	}
}

func TestDomainDisconnectRemovesToolLinks(t *testing.T) {
	srv, handler, cookie, csrf, _ := newCFServer(t)
	srv.cfg.EnvFile = filepath.Join(t.TempDir(), "redgres.env")
	if err := os.WriteFile(srv.cfg.EnvFile, []byte("REDGRES_ENVIRONMENT=production\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustApply(t, handler, cookie, csrf)
	if links := srv.sessionToolLinks(); len(links) != 2 {
		t.Fatalf("links after apply = %v", links)
	}
	if rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, "")); rec.Code != http.StatusOK {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body.String())
	}
	if links := srv.sessionToolLinks(); len(links) != 0 {
		t.Fatalf("links after disconnect = %v", links)
	}
	env, err := os.ReadFile(srv.cfg.EnvFile)
	if err != nil || !strings.Contains(string(env), "REDGRES_PGADMIN_URL=\nREDGRES_REDISINSIGHT_URL=\n") {
		t.Fatalf("env after disconnect = %q, %v", env, err)
	}
}
