package httpapi

import (
	"bytes"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// On a host without the root helper nothing ever takes a queued request.

func TestDomainAbandonedTLSRequestStopsBlocking(t *testing.T) {
	srv, handler, cookie, csrf, _ := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	useTLSHelper(t, srv)
	request := srv.cfg.TLSIssueRequestFile
	if err := os.WriteFile(request, []byte("db.example.com\nrs.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	allow := func() int {
		return serve(handler, authed(http.MethodPost, "/api/v1/domain/access-policy", cookie, csrf, `{"emails":["owner@example.com"]}`)).Code
	}
	if code := allow(); code != http.StatusConflict {
		t.Fatalf("fresh request: %d", code)
	}
	old := time.Now().Add(-hostTLSMaxAge - time.Minute)
	if err := os.Chtimes(request, old, old); err != nil {
		t.Fatal(err)
	}
	if code := allow(); code != http.StatusOK {
		t.Fatalf("abandoned request: %d", code)
	}
	if _, err := os.Stat(request); !os.IsNotExist(err) {
		t.Fatal("the abandoned request is still queued")
	}
}

func TestDomainDisconnectFinishesWithoutTheRootHelper(t *testing.T) {
	for name, rootCopy := range map[string]bool{"nothing was copied": false, "a root copy remains": true} {
		t.Run(name, func(t *testing.T) {
			srv, handler, cookie, csrf, _ := newCFServer(t)
			mustApply(t, handler, cookie, csrf)
			useTLSHelper(t, srv)
			srv.domainTimeouts.tlsClaim = 50 * time.Millisecond
			srv.domainTimeouts.disconnect = 5 * time.Second
			var logged bytes.Buffer
			srv.log = slog.New(slog.NewTextHandler(&logged, nil))
			copyPath := filepath.Join(filepath.Dir(srv.cfg.TLSIssueResultFile), "certbot-dns.ini")
			if rootCopy {
				if err := os.WriteFile(copyPath, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, ""))
			if rec.Code != http.StatusOK {
				t.Fatalf("disconnect = %d %s", rec.Code, rec.Body.String())
			}
			if _, err := os.Stat(srv.cfg.TLSIssueRequestFile); !os.IsNotExist(err) {
				t.Fatal("the cleanup request stays queued")
			}
			audited := strings.Join(auditRows(t, srv), "\n")
			if strings.Contains(audited, `"root_copy_removed":false`) != rootCopy ||
				strings.Contains(rec.Body.String(), `"root_copy_removed":false`) != rootCopy ||
				strings.Contains(logged.String(), "certbot-dns.ini") != rootCopy {
				t.Fatalf("body=%s\naudit=%s\nlog=%s", rec.Body.String(), audited, logged.String())
			}
		})
	}
}

// A helper that still works on a certificate takes the cleanup afterwards.
func TestDomainDisconnectWaitsForABusyRootHelper(t *testing.T) {
	srv, handler, cookie, csrf, _ := newCFServer(t)
	mustApply(t, handler, cookie, csrf)
	useTLSHelper(t, srv)
	srv.domainTimeouts.tlsClaim = 20 * time.Millisecond
	dir := filepath.Dir(srv.cfg.TLSIssueResultFile)
	active := filepath.Join(dir, "active.request")
	if err := os.WriteFile(active, []byte("db.example.com\nrs.example.com\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		time.Sleep(200 * time.Millisecond)
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
			if os.Rename(srv.cfg.TLSIssueRequestFile, active) == nil {
				break
			}
		}
		_ = os.WriteFile(filepath.Join(dir, "cleanup.result"), []byte("cleaned\n"), 0o644)
		_ = os.Remove(active)
	}()
	rec := serve(handler, authed(http.MethodDelete, "/api/v1/domain", cookie, csrf, ""))
	<-done
	if rec.Code != http.StatusOK || strings.Contains(rec.Body.String(), "root_copy_removed") {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body.String())
	}
}

func TestDomainApplyLogsWhatItReplaces(t *testing.T) {
	srv, handler, cookie, csrf, api := newCFServer(t)
	var logged bytes.Buffer
	srv.log = slog.New(slog.NewTextHandler(&logged, nil))
	api.mu.Lock()
	id := api.id()
	api.records[id] = map[string]any{"id": id, "name": "console.example.com", "type": "A", "content": "198.51.100.77", "proxied": true, "ttl": 300}
	api.mu.Unlock()
	api.seedApp("Company portal", "console.example.com")
	api.before = func(r *http.Request) int {
		if r.Method == http.MethodDelete && strings.HasSuffix(r.URL.Path, "/"+id) && !strings.Contains(logged.String(), "198.51.100.77") {
			t.Error("the record was deleted before it was logged")
		}
		return 0
	}
	body := strings.Replace(domainApplyBody, "{", `{"replace_existing":true,`, 1)
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, body)); rec.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
	for _, want := range []string{"domain.replaced", "name=console.example.com", "type=A", "content=198.51.100.77", "proxied=true", "ttl=300", `name="Company portal"`} {
		if !strings.Contains(logged.String(), want) {
			t.Errorf("log lacks %s:\n%s", want, logged.String())
		}
	}
}
