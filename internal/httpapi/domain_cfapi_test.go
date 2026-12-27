package httpapi

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/cloudflare"
)

// cfAPI is a stateful stand-in for the Cloudflare v4 API, so tests observe what
// would really be left in the owner's account. It enforces the documented rule
// that a CNAME cannot share a name with A, AAAA, or another CNAME.
type cfAPI struct {
	mu       sync.Mutex
	srv      *httptest.Server
	next     int
	tunnels  map[string]map[string]any
	records  map[string]map[string]any
	apps     map[string]map[string]any
	policies map[string]map[string]any // value["app"] is the owning app
	calls    []string
	zones    []map[string]any
	noAccess bool // the account never chose a team name

	// before may answer instead of the API (non-zero status). after runs once the
	// request took effect; returning true drops the connection without a reply.
	before func(r *http.Request) int
	after  func(r *http.Request) bool
}

func newCFAPI(t *testing.T) *cfAPI {
	t.Helper()
	api := &cfAPI{
		tunnels:  map[string]map[string]any{},
		records:  map[string]map[string]any{},
		apps:     map[string]map[string]any{},
		policies: map[string]map[string]any{},
		zones:    []map[string]any{{"id": "zone-1", "name": "example.com", "status": "active", "account": map[string]any{"id": "acct-1"}}},
	}
	api.srv = httptest.NewServer(http.HandlerFunc(api.serve))
	t.Cleanup(api.srv.Close)
	return api
}

func (a *cfAPI) client() cloudflare.Client {
	return &cloudflare.HTTPClient{Token: "test-token", BaseURL: a.srv.URL, Client: a.srv.Client()}
}

func (a *cfAPI) id() string {
	a.next++
	return fmt.Sprintf("00000000-0000-4000-8000-%012d", a.next)
}

func (a *cfAPI) seedTunnel(name, status string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := a.id()
	conns := []any{}
	if status == "healthy" {
		conns = append(conns, map[string]any{"id": "conn"})
	}
	a.tunnels[id] = map[string]any{"id": id, "name": name, "status": status, "connections": conns}
	return id
}

func (a *cfAPI) seedRecord(name, typ, content, comment string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := a.id()
	a.records[id] = map[string]any{"id": id, "name": name, "type": typ, "content": content, "comment": comment}
	return id
}

func (a *cfAPI) seedApp(name, domain string, uris ...string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	id := a.id()
	destinations := []map[string]any{}
	for _, uri := range uris {
		destinations = append(destinations, map[string]any{"type": "public", "uri": uri})
	}
	a.apps[id] = map[string]any{"id": id, "name": name, "domain": domain, "destinations": destinations}
	return id
}

func (a *cfAPI) counts() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return fmt.Sprintf("tunnels=%d records=%d apps=%d policies=%d", len(a.tunnels), len(a.records), len(a.apps), len(a.policies))
}

func (a *cfAPI) hasRecord(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.records[id]
	return ok
}

func (a *cfAPI) hasApp(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	_, ok := a.apps[id]
	return ok
}

func (a *cfAPI) mutations() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, call := range a.calls {
		if !strings.HasPrefix(call, "GET ") {
			out = append(out, call)
		}
	}
	return out
}

func cfReply(w http.ResponseWriter, status int, result any, info map[string]any) {
	body := map[string]any{"success": status < 400, "errors": []any{}, "messages": []any{}, "result": result}
	if status >= 400 {
		body["errors"] = []map[string]any{{"code": status * 10, "message": "canary upstream detail"}}
	}
	if info != nil {
		body["result_info"] = info
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}

func (a *cfAPI) page(w http.ResponseWriter, r *http.Request, items []map[string]any) {
	sort.Slice(items, func(i, j int) bool { return items[i]["id"].(string) < items[j]["id"].(string) })
	page, _ := strconv.Atoi(r.URL.Query().Get("page"))
	size, _ := strconv.Atoi(r.URL.Query().Get("per_page"))
	if page < 1 {
		page = 1
	}
	if size < 1 {
		size = 20
	}
	total := len(items)
	start := min((page-1)*size, total)
	out := items[start:min(start+size, total)]
	cfReply(w, http.StatusOK, out, map[string]any{"page": page, "per_page": size, "count": len(out), "total_count": total, "total_pages": (total + size - 1) / size})
}

func (a *cfAPI) serve(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	a.calls = append(a.calls, r.Method+" "+r.URL.Path)
	before, after := a.before, a.after
	a.mu.Unlock()
	if before != nil {
		if status := before(r); status != 0 {
			cfReply(w, status, nil, nil)
			return
		}
	}
	if after == nil {
		a.apply(w, r)
		return
	}
	rec := httptest.NewRecorder()
	a.apply(rec, r)
	if after(r) {
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
		return
	}
	w.WriteHeader(rec.Code)
	_, _ = w.Write(rec.Body.Bytes())
}

func (a *cfAPI) apply(w http.ResponseWriter, r *http.Request) {
	a.mu.Lock()
	defer a.mu.Unlock()
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	var body map[string]any
	if r.Method == http.MethodPost || r.Method == http.MethodPut {
		_ = json.NewDecoder(r.Body).Decode(&body)
	}
	last := parts[len(parts)-1]
	item := func(store map[string]map[string]any) {
		found, ok := store[last]
		if !ok {
			cfReply(w, http.StatusNotFound, nil, nil)
			return
		}
		if r.Method == http.MethodDelete {
			delete(store, last)
		}
		cfReply(w, http.StatusOK, found, nil)
	}
	switch {
	case r.URL.Path == "/zones":
		cfReply(w, http.StatusOK, a.zones, nil)
	case a.noAccess && strings.Contains(r.URL.Path, "/access/"):
		w.WriteHeader(http.StatusForbidden)
		_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []map[string]any{{"code": 9999, "message": "access.api.error.not_enabled"}}})
	case last == "cfd_tunnel" && r.Method == http.MethodGet:
		var items []map[string]any
		for _, t := range a.tunnels {
			if name := r.URL.Query().Get("name"); name != "" && t["name"] != name {
				continue
			}
			items = append(items, t)
		}
		a.page(w, r, items)
	case last == "cfd_tunnel" && r.Method == http.MethodPost:
		for _, t := range a.tunnels {
			if t["name"] == body["name"] {
				cfReply(w, http.StatusConflict, nil, nil)
				return
			}
		}
		id := a.id()
		a.tunnels[id] = map[string]any{"id": id, "name": body["name"], "status": "inactive", "connections": []any{}, "token": "fake-tunnel-token"}
		cfReply(w, http.StatusOK, a.tunnels[id], nil)
	case last == "configurations":
		cfReply(w, http.StatusOK, map[string]any{}, nil)
	case last == "dns_records" && r.Method == http.MethodGet:
		var items []map[string]any
		name := r.URL.Query().Get("name.exact") + r.URL.Query().Get("name")
		for _, rec := range a.records {
			if name != "" && !strings.EqualFold(rec["name"].(string), name) {
				continue
			}
			if typ := r.URL.Query().Get("type"); typ != "" && rec["type"] != typ {
				continue
			}
			items = append(items, rec)
		}
		a.page(w, r, items)
	case last == "dns_records" && r.Method == http.MethodPost:
		for _, rec := range a.records {
			address := rec["type"] == "A" || rec["type"] == "AAAA" || rec["type"] == "CNAME"
			if rec["name"] == body["name"] && address && (rec["type"] == "CNAME" || body["type"] == "CNAME") {
				w.WriteHeader(http.StatusBadRequest)
				_ = json.NewEncoder(w).Encode(map[string]any{"success": false, "errors": []map[string]any{{"code": 81053, "message": "An A, AAAA, or CNAME record with that host already exists."}}})
				return
			}
		}
		id := a.id()
		body["id"] = id
		a.records[id] = body
		cfReply(w, http.StatusOK, body, nil)
	case last == "apps" && r.Method == http.MethodGet:
		var items []map[string]any
		for _, app := range a.apps {
			items = append(items, app)
		}
		a.page(w, r, items)
	case last == "apps" && r.Method == http.MethodPost:
		for _, app := range a.apps {
			if app["domain"] == body["domain"] {
				cfReply(w, http.StatusConflict, nil, nil)
				return
			}
		}
		id := a.id()
		body["id"] = id
		a.apps[id] = body
		cfReply(w, http.StatusCreated, body, nil)
	case last == "policies" && r.Method == http.MethodGet:
		var items []map[string]any
		for _, p := range a.policies {
			if p["app"] == parts[len(parts)-2] {
				items = append(items, p)
			}
		}
		a.page(w, r, items)
	case last == "policies" && r.Method == http.MethodPost:
		id := a.id()
		body["id"], body["app"] = id, parts[len(parts)-2]
		a.policies[id] = body
		cfReply(w, http.StatusCreated, body, nil)
	case strings.Contains(r.URL.Path, "/policies/"):
		item(a.policies)
	case strings.Contains(r.URL.Path, "/dns_records/"):
		item(a.records)
	case strings.Contains(r.URL.Path, "/cfd_tunnel/"):
		item(a.tunnels)
	case strings.Contains(r.URL.Path, "/apps/"):
		if r.Method == http.MethodDelete {
			for id, p := range a.policies {
				if p["app"] == last {
					delete(a.policies, id)
				}
			}
		}
		item(a.apps)
	default:
		cfReply(w, http.StatusNotFound, nil, nil)
	}
}

// newCFServer is newDomainServer wired to a stateful fake API with a stored token.
func newCFServer(t *testing.T) (*Server, http.Handler, string, string, *cfAPI) {
	t.Helper()
	srv, handler, cookie, csrf, tokenPath := newDomainServer(t)
	if err := writeTokenFile(tokenPath, "test-token"); err != nil {
		t.Fatal(err)
	}
	api := newCFAPI(t)
	srv.cloudflare = api.client()
	return srv, handler, cookie, csrf, api
}

func useTLSHelper(t *testing.T, srv *Server) {
	t.Helper()
	dir := t.TempDir()
	srv.cfg.CertbotDNSCredentialsFile = filepath.Join(dir, "dns.ini")
	srv.cfg.TLSIssueRequestFile = filepath.Join(dir, "tls-issue.request")
	srv.cfg.TLSIssueResultFile = filepath.Join(dir, "issue.result")
}

func mustApply(t *testing.T, handler http.Handler, cookie, csrf string) {
	t.Helper()
	if rec := serve(handler, authed(http.MethodPost, "/api/v1/domain/apply", cookie, csrf, domainApplyBody)); rec.Code != http.StatusOK {
		t.Fatalf("apply = %d %s", rec.Code, rec.Body.String())
	}
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func auditCount(t *testing.T, srv *Server, action, outcome string) int {
	t.Helper()
	var n int
	if err := srv.db.QueryRow(`SELECT COUNT(*) FROM audit_events WHERE action = ? AND outcome = ?`, action, outcome).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}
