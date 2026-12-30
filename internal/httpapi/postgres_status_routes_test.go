package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/watch"
)

func getPostgresStatus(t *testing.T, srv *Server) map[string]any {
	t.Helper()
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/postgres/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("status = %d cache = %q body = %s", rec.Code, rec.Header().Get("Cache-Control"), rec.Body.Bytes())
	}
	for _, leak := range []string{"canary-secret", "10.0.0.1", "password="} {
		if strings.Contains(rec.Body.String(), leak) {
			t.Fatalf("leaked %q in %s", leak, rec.Body.Bytes())
		}
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if id, _ := body["request_id"].(string); !requestIDOK(id) {
		t.Fatalf("request_id = %q", id)
	}
	delete(body, "request_id")
	return body
}

func postgresStatusServer(t *testing.T, catalog *postgresadmin.MemoryCatalog) *Server {
	t.Helper()
	return testServerWithPostgres(t, postgresadmin.NewService(catalog, postgresadmin.NewPolicy(config.Config{})))
}

func TestPostgresStatusRequiresSession(t *testing.T) {
	srv, _ := testServer(t, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/postgres/status", nil))
	if rec.Code != http.StatusUnauthorized || strings.Contains(rec.Body.String(), `"state"`) {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
}

func TestPostgresStatusNotConfigured(t *testing.T) {
	srv, _ := testServer(t, nil)
	want := map[string]any{"state": "not_configured", "pooled": map[string]any{"state": "not_configured"}}
	if got := getPostgresStatus(t, srv); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
}

func TestPostgresStatusOfBoth(t *testing.T) {
	hit := 99.5
	got := getPostgresStatus(t, postgresStatusServer(t, &postgresadmin.MemoryCatalog{
		StatusValue:      postgresadmin.ServerStatus{Version: "18.7", UptimeSeconds: 60, Connections: 4, MaxConnections: 100, LatencyMS: 0.4, CacheHitPercent: &hit},
		PooledConfigured: true,
		PoolerValue:      postgresadmin.PoolerStatus{Version: "1.26.2", PoolMode: "transaction", MaxClients: 200, LatencyMS: 0.1},
	}))
	want := map[string]any{
		"state": "ok",
		"metrics": map[string]any{
			"version": "18.7", "uptime_seconds": 60.0, "connections": 4.0, "max_connections": 100.0, "latency_ms": 0.4,
			"cache_hit_percent": 99.5,
		},
		// The zeros are answers, so they are there.
		"pooled": map[string]any{"state": "ok", "metrics": map[string]any{
			"version": "1.26.2", "pool_mode": "transaction", "clients": 0.0, "max_clients": 200.0,
			"server_connections": 0.0, "waiting_clients": 0.0, "queries_per_second": 0.0, "latency_ms": 0.1,
		}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %v\nwant %v", got, want)
	}
}

func TestPostgresStatusOneFailsAlone(t *testing.T) {
	canary := errors.New("password=canary-secret host=10.0.0.1")
	unavailable := map[string]any{"state": "unavailable", "reason": "unreachable"}

	got := getPostgresStatus(t, postgresStatusServer(t, &postgresadmin.MemoryCatalog{StatusErr: canary, PooledConfigured: true}))
	if pooled, _ := got["pooled"].(map[string]any); got["state"] != "unavailable" || got["metrics"] != nil || pooled["state"] != "ok" {
		t.Fatalf("without PostgreSQL: %v", got)
	}
	got = getPostgresStatus(t, postgresStatusServer(t, &postgresadmin.MemoryCatalog{PooledConfigured: true, PingPooledErr: canary}))
	if got["state"] != "ok" || !reflect.DeepEqual(got["pooled"], unavailable) {
		t.Fatalf("without PgBouncer: %v", got)
	}
}

// The reserved connections are none for websites, and the console can hold some of them.
func TestWatchedConnectionsAreThoseOfWebsites(t *testing.T) {
	for _, one := range []struct{ used, want int }{{80, 80}, {90, 87}} {
		srv := postgresStatusServer(t, &postgresadmin.MemoryCatalog{StatusValue: postgresadmin.ServerStatus{Connections: one.used, MaxConnections: 100, Kept: 13}})
		if used, most, err := srv.watchConnections(t.Context()); err != nil || used != one.want || most != 87 {
			t.Errorf("%d of 100 are %d of %d, %v", one.used, used, most, err)
		}
	}
}

// Another program has the port of a service that does not run, and Overview says whose it is.
func TestStatusNamesTheAccountThatHasAPort(t *testing.T) {
	taken := postgresadmin.Unavailable{Reason: postgresadmin.ReasonOtherProgram, Message: "canary-secret", Account: "www-data"}
	srv := postgresStatusServer(t, &postgresadmin.MemoryCatalog{PooledConfigured: true, PingErr: taken, PingPooledErr: taken})
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	health := call(h, http.MethodGet, "/api/v1/status", cookie, csrf, "").Body.String()
	for component, finding := range map[string]string{"postgres_direct": "postgres_down", "pgbouncer": "pgbouncer_down"} {
		if !strings.Contains(health, `{"id":"`+component+`","state":"unavailable","reason":"other_program"}`) {
			t.Errorf("%s: %s", component, health)
		}
		if !regexp.MustCompile(`"id":"` + finding + `","level":"serious","since":"[^"]+","params":\{"reason":"other_program","account":"www-data"\}`).MatchString(health) {
			t.Errorf("%s: %s", finding, health)
		}
	}
	if strings.Contains(health, "canary") {
		t.Error("the message of the error is in the answer")
	}
}

// PostgreSQL runs and lets nobody in: that is something else than a server that is gone.
func TestPostgresStatusSaysThatAllConnectionsAreUsed(t *testing.T) {
	full := postgresadmin.Unavailable{Reason: postgresadmin.ReasonTooManyConnections, Message: "canary-secret", Limit: 100}
	cat := &postgresadmin.MemoryCatalog{StatusErr: full, PingErr: full, Err: full, PooledConfigured: true, PingPooledErr: postgresadmin.Unavailable{Reason: postgresadmin.ReasonTooManyConnections, Limit: 200}}
	srv := postgresStatusServer(t, cat)
	got := getPostgresStatus(t, srv)
	want := map[string]any{
		"state": "unavailable", "reason": "too_many_connections", "limit": 100.0,
		"pooled": map[string]any{"state": "unavailable", "reason": "too_many_connections", "limit": 200.0},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v", got)
	}
	h := srv.Handler()
	cookie, csrf := login(t, h)
	health := call(h, http.MethodGet, "/api/v1/status", cookie, csrf, "").Body.String()
	if !strings.Contains(health, `{"id":"postgres_direct","state":"unavailable","reason":"too_many_connections"}`) || !strings.Contains(health, `{"id":"pgbouncer","state":"unavailable","reason":"too_many_connections"}`) {
		t.Fatal(health)
	}
	// Overview says it at once, and the messages after three looks.
	for _, id := range []string{"postgres_down", "pgbouncer_down"} {
		if !regexp.MustCompile(`"id":"` + id + `","level":"serious","since":"[^"]+","params":\{"reason":"too_many_connections"\}`).MatchString(health) {
			t.Errorf("%s without its reason: %s", id, health)
		}
	}
	for i := range 3 {
		srv.lookAfter(t.Context(), time.Now().Add(time.Duration(i)*watch.Every))
	}
	refused := 0
	for _, f := range srv.alerts.watcher.Findings(time.Now(), nil) {
		if (f.ID == watch.PostgresDown || f.ID == watch.PgBouncerDown) && f.Params.Reason == postgresadmin.ReasonTooManyConnections {
			refused++
		}
	}
	if refused != 2 {
		t.Errorf("the messages know the reason of %d services", refused)
	}
	rec := call(h, http.MethodGet, "/api/v1/postgres/databases", cookie, csrf, "")
	if rec.Code != http.StatusServiceUnavailable || !strings.Contains(rec.Body.String(), `"dependency_unavailable","message":"canary-secret"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
}
