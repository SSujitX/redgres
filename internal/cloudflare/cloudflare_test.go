package cloudflare

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
)

func TestCreateTunnelRetriesAfterNameConflict(t *testing.T) {
	t.Parallel()
	var creates atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cfd_tunnel"):
			if r.URL.Query().Get("name") == "" {
				http.NotFound(w, r)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{"id": "old-tun", "name": "redgres-console.example.com", "status": "inactive", "connections": []any{}},
				},
			})
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "old-tun"):
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cfd_tunnel"):
			n := creates.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": false,
					"errors":  []map[string]any{{"code": 1013, "message": "A tunnel with this name already exists"}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": map[string]string{
					"id":    "new-tun",
					"name":  "redgres-console.example.com",
					"token": "connector-token",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := &HTTPClient{Token: "test-token", BaseURL: srv.URL, Client: srv.Client()}
	tun, err := client.CreateTunnel(context.Background(), "acct-1", "redgres-console.example.com")
	if err != nil {
		t.Fatalf("CreateTunnel: %v", err)
	}
	if tun.ID != "new-tun" || tun.Token != "connector-token" {
		t.Fatalf("tunnel = %#v", tun)
	}
	if creates.Load() != 2 {
		t.Fatalf("creates = %d, want 2", creates.Load())
	}
}

func TestCreateTunnelRefusesActiveNameConflict(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cfd_tunnel"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{"id": "live-tun", "name": "redgres-console.example.com", "status": "healthy", "connections": []any{map[string]any{}}},
				},
			})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cfd_tunnel"):
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": false,
				"errors":  []map[string]any{{"code": 1013, "message": "A tunnel with this name already exists"}},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := &HTTPClient{Token: "test-token", BaseURL: srv.URL, Client: srv.Client()}
	_, err := client.CreateTunnel(context.Background(), "acct-1", "redgres-console.example.com")
	if !errors.Is(err, ErrTunnelNameInUse) {
		t.Fatalf("err = %v, want ErrTunnelNameInUse", err)
	}
}

func TestCreateTunnelRetriesAfterDownNameConflict(t *testing.T) {
	t.Parallel()
	var creates atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/cfd_tunnel"):
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": []map[string]any{
					{"id": "old-tun", "name": "redgres-console.example.com", "status": "down", "connections": []any{}},
				},
			})
		case r.Method == http.MethodDelete && strings.Contains(r.URL.Path, "old-tun"):
			if !strings.Contains(r.URL.RawQuery, "cascade=true") {
				http.Error(w, "missing cascade", http.StatusBadRequest)
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": map[string]any{}})
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/cfd_tunnel"):
			n := creates.Add(1)
			if n == 1 {
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]any{
					"success": false,
					"errors":  []map[string]any{{"code": 1013, "message": "A tunnel with this name already exists"}},
				})
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{
				"success": true,
				"result": map[string]string{
					"id":    "new-tun",
					"name":  "redgres-console.example.com",
					"token": "connector-token",
				},
			})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	client := &HTTPClient{Token: "test-token", BaseURL: srv.URL, Client: srv.Client()}
	tun, err := client.CreateTunnel(context.Background(), "acct-1", "redgres-console.example.com")
	if err != nil {
		t.Fatalf("CreateTunnel: %v", err)
	}
	if tun.ID != "new-tun" || tun.Token != "connector-token" {
		t.Fatalf("tunnel = %#v", tun)
	}
	if creates.Load() != 2 {
		t.Fatalf("creates = %d, want 2", creates.Load())
	}
}

// The owner's own record or Access app must never be deleted as a side effect of
// creating ours (contract C3).
func TestCreateNeverTouchesAnExistingResource(t *testing.T) {
	t.Parallel()
	var mutations atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			mutations.Add(1)
		}
		w.WriteHeader(http.StatusBadRequest)
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": false,
			"errors":  []map[string]any{{"code": 81053, "message": "An A, AAAA, or CNAME record with that host already exists."}},
		})
	}))
	t.Cleanup(srv.Close)
	client := &HTTPClient{Token: "test-token", BaseURL: srv.URL, Client: srv.Client()}
	if _, err := client.CreateDNSRecord(context.Background(), "zone-1", "console.example.com", "CNAME", "tun.cfargotunnel.com", true, "c"); !errors.Is(err, ErrResourceExists) {
		t.Fatalf("CreateDNSRecord: %v", err)
	}
	if _, err := client.CreateAccessApp(context.Background(), "acct-1", "console.example.com"); !errors.Is(err, ErrResourceExists) {
		t.Fatalf("CreateAccessApp: %v", err)
	}
	if mutations.Load() != 0 {
		t.Fatal("create read or deleted an existing resource")
	}
}

func TestListsFollowEveryPageAndSkipDeletedTunnels(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if strings.HasSuffix(r.URL.Path, "/cfd_tunnel") && q.Get("is_deleted") != "false" {
			http.Error(w, "deleted tunnels were not excluded", http.StatusBadRequest)
			return
		}
		items, total := []map[string]any{}, 0
		switch {
		case strings.HasSuffix(r.URL.Path, "/access/apps"):
			total = 3
			if q.Get("page") == "3" {
				items = append(items, map[string]any{"id": "app-3", "name": "Company", "domain": "console.example.com/admin"})
			} else {
				items = append(items, map[string]any{"id": "other-" + q.Get("page"), "name": "x", "domain": "x.example.com"})
			}
		case strings.HasSuffix(r.URL.Path, "/dns_records"):
			if q.Get("name.exact") != "console.example.com" || q.Get("type") != "" {
				http.Error(w, "wrong filter", http.StatusBadRequest)
				return
			}
			total = 2
			typ := map[string]string{"1": "TXT", "2": "AAAA"}[q.Get("page")]
			items = append(items, map[string]any{"id": "rec-" + q.Get("page"), "name": "console.example.com", "type": typ, "content": "x", "proxied": true, "ttl": 300})
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"success": true, "result": items, "result_info": map[string]any{"total_pages": total}})
	}))
	t.Cleanup(srv.Close)
	client := &HTTPClient{Token: "test-token", BaseURL: srv.URL, Client: srv.Client()}
	got, err := client.FindExisting(context.Background(), ExistingQuery{
		AccountID: "acct-1", ZoneID: "zone-1", TunnelName: TunnelName("console.example.com"),
		Hostnames: []string{"console.example.com"}, AccessHosts: []string{"console.example.com"},
	})
	if err != nil {
		t.Fatal(err)
	}
	want := []Existing{
		{Kind: ExistingRecord, ID: "rec-2", Hostname: "console.example.com", Name: "console.example.com", Type: "AAAA", Content: "x", Proxied: true, TTL: 300},
		{Kind: ExistingApp, ID: "app-3", Hostname: "console.example.com", Name: "Company"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("existing = %+v", got)
	}
}

func TestCallStatusHandling(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		status int
		body   string
		check  func(error) bool
	}{
		"documented delete reply without success": {200, `{"result":{"id":"rec-1"}}`, func(err error) bool { return err == nil }},
		"explicit failure on 200":                 {200, `{"success":false,"errors":[{"code":10000}]}`, func(err error) bool { return err != nil }},
		"already deleted":                         {404, `{"success":false,"errors":[{"code":81044}]}`, func(err error) bool { return errors.Is(err, ErrNotFound) }},
		"proxy error page": {502, `<html>bad gateway</html>`, func(err error) bool {
			var apiErr *APIError
			return errors.As(err, &apiErr) && apiErr.StatusCode == 502
		}},
		"non JSON 404 is not proof of deletion": {404, `<html>nope</html>`, func(err error) bool { return err != nil && !errors.Is(err, ErrNotFound) }},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			}))
			defer srv.Close()
			client := &HTTPClient{Token: "test-token", BaseURL: srv.URL, Client: srv.Client()}
			if err := client.DeleteRecord(context.Background(), "zone-1", "rec-1"); !tc.check(err) {
				t.Fatalf("err = %v", err)
			}
		})
	}
}

func TestVerifyTunnelTreatsDeletedTunnelAsMissing(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"success":true,"result":{"id":"tun-1","deleted_at":"2026-01-01T00:00:00Z"}}`))
	}))
	t.Cleanup(srv.Close)
	client := &HTTPClient{Token: "test-token", BaseURL: srv.URL, Client: srv.Client()}
	if err := client.VerifyTunnel(context.Background(), "acct-1", "tun-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("err = %v", err)
	}
}

func TestDefaultClientHasATimeoutAndDoesNotFollowRedirects(t *testing.T) {
	t.Parallel()
	var followed atomic.Bool
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Store(true) }))
	t.Cleanup(target.Close)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL, http.StatusTemporaryRedirect)
	}))
	t.Cleanup(srv.Close)
	if (&HTTPClient{}).http().Timeout <= 0 || (OAuthEndpoints{}).client().Timeout <= 0 {
		t.Fatal("default client has no timeout")
	}
	if _, err := ExchangeAuthorizationCode(context.Background(), OAuthEndpoints{TokenURL: srv.URL}, "id", "secret", "uri", "code", "verifier"); err == nil || followed.Load() {
		t.Fatalf("err = %v followed = %v", err, followed.Load())
	}
}

func TestDiscoverZoneEncodesQuery(t *testing.T) {
	t.Parallel()
	var gotName string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotName = r.URL.Query().Get("name")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"success": true,
			"result": []map[string]any{
				{
					"id":   "zone-1",
					"name": "redgres.com",
					"account": map[string]string{
						"id": "acct-1",
					},
				},
			},
		})
	}))
	t.Cleanup(srv.Close)

	client := &HTTPClient{Token: "test-token", BaseURL: srv.URL, Client: srv.Client()}
	z, err := client.DiscoverZone(context.Background(), "redgres.com")
	if err != nil {
		t.Fatalf("DiscoverZone: %v", err)
	}
	if gotName != "redgres.com" {
		t.Fatalf("query name = %q", gotName)
	}
	if z.ID != "zone-1" || z.AccountID != "acct-1" {
		t.Fatalf("zone = %#v", z)
	}
}
