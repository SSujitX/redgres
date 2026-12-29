package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

func TestStatusRequiresSession(t *testing.T) {
	srv, _ := testServer(t, nil)
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/status", nil))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	raw := rec.Body.String()
	if strings.Contains(raw, `"components"`) {
		t.Fatalf("401 leaked components: %s", raw)
	}
	var body errorBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Error.Code != CodeUnauthorized {
		t.Fatalf("code = %q", body.Error.Code)
	}
}

func TestStatusDefaultPostgresNotConfigured(t *testing.T) {
	srv, _ := testServer(t, nil)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("Cache-Control = %q", rec.Header().Get("Cache-Control"))
	}
	var body struct {
		Components []struct {
			ID     string `json:"id"`
			State  string `json:"state"`
			Reason string `json:"reason"`
		} `json:"components"`
		RequestID string `json:"request_id"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if !requestIDOK(body.RequestID) {
		t.Fatalf("request_id = %q", body.RequestID)
	}
	want := []struct{ id, state string }{
		{"redgres_state", "ok"},
		{"postgres_direct", "not_configured"},
		{"pgbouncer", "not_configured"},
		{"redis", "not_configured"},
		{"tool_links", "not_configured"},
	}
	if len(body.Components) != 5 {
		t.Fatalf("components = %#v", body.Components)
	}
	for i, item := range want {
		got := body.Components[i]
		if got.ID != item.id || got.State != item.state || got.Reason != "" {
			t.Fatalf("index %d = %#v want %+v", i, got, item)
		}
	}
}

func TestStatusPostgresUnavailableKeepsRedis(t *testing.T) {
	svc := postgresadmin.NewService(&postgresadmin.MemoryCatalog{PingErr: postgresadmin.ErrUnavailable}, postgresadmin.NewPolicy(config.Config{}))
	srv := testServerWithPostgres(t, svc)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	got := decodeStatus(t, rec)
	if got["redgres_state"].state != "ok" || got["redgres_state"].reason != "" {
		t.Fatalf("state = %#v", got["redgres_state"])
	}
	if got["postgres_direct"].state != "unavailable" || got["postgres_direct"].reason != "unreachable" {
		t.Fatalf("postgres = %#v", got["postgres_direct"])
	}
	if got["redis"].state != "not_configured" {
		t.Fatalf("redis = %#v", got["redis"])
	}
}

func TestStatusHealthyPostgresKeepsRedisNotConfigured(t *testing.T) {
	svc := postgresadmin.NewService(&postgresadmin.MemoryCatalog{}, postgresadmin.NewPolicy(config.Config{}))
	srv := testServerWithPostgres(t, svc)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	got := decodeStatus(t, rec)
	if got["postgres_direct"].state != "ok" || got["postgres_direct"].reason != "" {
		t.Fatalf("postgres = %#v", got["postgres_direct"])
	}
	if got["redis"].state != "not_configured" || got["redis"].reason != "" {
		t.Fatalf("redis = %#v", got["redis"])
	}
}

func testServerWithRedis(t *testing.T, redis redisHealth) *Server {
	t.Helper()
	srv, _ := testServer(t, nil)
	srv.redis = redis
	return srv
}

func TestStatusRedisPingErrIndependentOfPostgres(t *testing.T) {
	pg := postgresadmin.NewService(&postgresadmin.MemoryCatalog{}, postgresadmin.NewPolicy(config.Config{}))
	rd := redisadmin.NewService(&redisadmin.MemoryClient{PingErr: redisadmin.ErrUnavailable})
	srv := testServerWithPostgres(t, pg)
	srv.redis = rd
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	got := decodeStatus(t, rec)
	if got["postgres_direct"].state != "ok" || got["postgres_direct"].reason != "" {
		t.Fatalf("postgres = %#v", got["postgres_direct"])
	}
	if got["redis"].state != "unavailable" || got["redis"].reason != "unreachable" {
		t.Fatalf("redis = %#v", got["redis"])
	}
}

func TestStatusSaysWhatRedisAnswered(t *testing.T) {
	for answer, want := range map[string]struct{ state, reason string }{
		"LOADING Redis is loading the dataset in memory":        {"unavailable", "starting"},
		"WRONGPASS invalid username-password pair":              {"unavailable", "auth_failed"},
		"NOPERM User has no permissions to run the 'ping'":      {"unavailable", "permission_denied"},
		"MISCONF Redis is configured to save RDB snapshots":     {"ok", ""},
		"dial tcp 127.0.0.1:6380: connect: connection refused.": {"unavailable", "unreachable"},
	} {
		srv := testServerWithRedis(t, redisadmin.NewService(&redisadmin.MemoryClient{PingErr: errors.New(answer)}))
		seedOwner(t, srv)
		h := srv.Handler()
		cookie, csrf := login(t, h)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
		if got := decodeStatus(t, rec)["redis"]; got.state != want.state || got.reason != want.reason {
			t.Fatalf("%s: %#v", answer, got)
		}
	}
}

// The log says when a service goes, why, and when it is back. A console that asks every
// minute, or a page every few seconds, adds nothing to that.
func TestTheLogSaysOnceThatAServiceIsAway(t *testing.T) {
	client := &redisadmin.MemoryClient{}
	srv := testServerWithRedis(t, redisadmin.NewService(client))
	var log bytes.Buffer
	srv.log = slog.New(slog.NewTextHandler(&log, nil))
	ask := func(ctx context.Context, answer error) string {
		log.Reset()
		client.PingErr = answer
		for range 3 {
			_ = srv.redisPing(ctx)
		}
		return log.String()
	}
	refused := errors.New("dial tcp 10.0.0.1:6380: connect: connection refused password=canary-secret")
	if got := ask(t.Context(), nil); got != "" {
		t.Fatalf("a service that answers: %q", got)
	}
	left, leave := context.WithCancel(t.Context())
	leave()
	if got := ask(left, refused); got != "" {
		t.Fatalf("nobody waited for the answer: %q", got)
	}
	if got := ask(t.Context(), refused); strings.Count(got, "\n") != 1 || !strings.Contains(got, "does not get into Redis") || strings.Contains(got, "canary") {
		t.Fatalf("it went: %q", got)
	}
	if got := ask(t.Context(), errors.New("LOADING Redis is loading")); strings.Count(got, "\n") != 1 || !strings.Contains(got, "reads its data") {
		t.Fatalf("another reason: %q", got)
	}
	if got := ask(t.Context(), nil); strings.Count(got, "\n") != 1 || !strings.Contains(got, "gets into Redis again") {
		t.Fatalf("it is back: %q", got)
	}
}

// The installer asks whether the console gets into the services. Nobody else is told.
func TestHealthzAboutAService(t *testing.T) {
	redis := &redisadmin.MemoryClient{}
	srv := testServerWithRedis(t, redisadmin.NewService(redis))
	postgres := &postgresadmin.MemoryCatalog{}
	srv.postgres = postgresadmin.NewService(postgres, postgresadmin.NewPolicy(config.Config{}))
	h := srv.Handler()
	ask := func(query, from, tunnel string) int {
		req := httptest.NewRequest(http.MethodGet, "/api/v1/healthz"+query, nil)
		req.RemoteAddr = from
		if tunnel != "" {
			req.Header.Set("CF-Connecting-IP", tunnel)
		}
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, req)
		return rec.Code
	}
	const here = "127.0.0.1:40000"
	if a, b := ask("?service=postgres", here, ""), ask("?service=redis", here, ""); a != 200 || b != 200 {
		t.Fatalf("both answer: %d %d", a, b)
	}
	redis.PingErr = errors.New("connection refused")
	if a, b, c := ask("?service=postgres", here, ""), ask("?service=redis", here, ""), ask("", here, ""); a != 200 || b != 503 || c != 200 {
		t.Fatalf("without Redis: %d %d, the console itself %d", a, b, c)
	}
	redis.PingErr = errors.New("LOADING Redis is loading the dataset in memory")
	if b := ask("?service=redis", here, ""); b != 200 {
		t.Fatalf("while Redis reads its data: %d", b)
	}
	redis.PingErr = errors.New("NOAUTH Authentication required.")
	if b := ask("?service=redis", here, ""); b != 503 {
		t.Fatalf("while Redis does not let the console in: %d", b)
	}
	postgres.PingErr = errors.New("connection refused")
	if a, c := ask("?service=postgres", here, ""), ask("", here, ""); a != 503 || c != 200 {
		t.Fatalf("without PostgreSQL: %d, the console itself %d", a, c)
	}
	if a, b := ask("?service=redis", "203.0.113.9:40000", ""), ask("?service=redis", here, "203.0.113.9"); a != 403 || b != 403 {
		t.Fatalf("from outside: %d %d", a, b)
	}
	if a := ask("?service=pgadmin", here, ""); a != 400 {
		t.Fatalf("an unknown service: %d", a)
	}
}

func TestStatusRedisPingOK(t *testing.T) {
	srv := testServerWithRedis(t, redisadmin.NewService(&redisadmin.MemoryClient{}))
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	got := decodeStatus(t, rec)
	if got["postgres_direct"].state != "not_configured" {
		t.Fatalf("postgres = %#v", got["postgres_direct"])
	}
	if got["redis"].state != "ok" || got["redis"].reason != "" {
		t.Fatalf("redis = %#v", got["redis"])
	}
}

func TestStatusRejectsMutatingMethods(t *testing.T) {
	srv, _ := testServer(t, nil)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authed(method, "/api/v1/status", cookie, csrf, "{}"))
		if rec.Code != http.StatusMethodNotAllowed {
			t.Fatalf("%s status = %d body = %s", method, rec.Code, rec.Body.Bytes())
		}
		var body errorBody
		if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body.Error.Code != CodeMethodNotAllowed {
			t.Fatalf("%s code = %q", method, body.Error.Code)
		}
	}
}

func TestStatusOmitsCanarySecrets(t *testing.T) {
	svc := postgresadmin.NewService(&postgresadmin.MemoryCatalog{PingErr: errors.New("password=canary-secret host=10.0.0.1")}, postgresadmin.NewPolicy(config.Config{}))
	srv := testServerWithPostgres(t, svc)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "canary-secret") || strings.Contains(raw, "10.0.0.1") || strings.Contains(raw, "password=") {
		t.Fatalf("leaked canary: %s", raw)
	}
}

func TestStatusOmitsPgBouncerVersionString(t *testing.T) {
	const version = "PgBouncer 1.24.1"
	svc := postgresadmin.NewService(&postgresadmin.MemoryCatalog{
		PooledConfigured: true,
		PingPooledErr:    errors.New("password=canary-secret host=10.0.0.1 " + version),
	}, postgresadmin.NewPolicy(config.Config{}))
	srv := testServerWithPostgres(t, svc)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	raw := rec.Body.String()
	if strings.Contains(raw, version) || strings.Contains(raw, "canary-secret") || strings.Contains(raw, "10.0.0.1") {
		t.Fatalf("leaked version/canary: %s", raw)
	}
	got := decodeStatus(t, rec)
	if got["pgbouncer"].state != "unavailable" || got["pgbouncer"].reason != "unreachable" {
		t.Fatalf("pgbouncer = %#v", got["pgbouncer"])
	}
	if got["postgres_direct"].state != "ok" {
		t.Fatalf("postgres = %#v", got["postgres_direct"])
	}
}

func TestStatusPostgresUnavailableKeepsPgbouncerOK(t *testing.T) {
	svc := postgresadmin.NewService(&postgresadmin.MemoryCatalog{
		PingErr:          postgresadmin.ErrUnavailable,
		PooledConfigured: true,
	}, postgresadmin.NewPolicy(config.Config{}))
	srv := testServerWithPostgres(t, svc)
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	got := decodeStatus(t, rec)
	if got["postgres_direct"].state != "unavailable" || got["postgres_direct"].reason != "unreachable" {
		t.Fatalf("postgres = %#v", got["postgres_direct"])
	}
	if got["pgbouncer"].state != "ok" || got["pgbouncer"].reason != "" {
		t.Fatalf("pgbouncer = %#v", got["pgbouncer"])
	}
}

func TestHealthzUnchangedWithoutComponents(t *testing.T) {
	srv, _ := testServer(t, nil)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/healthz", nil)
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	var body healthzBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "ok" {
		t.Fatalf("status = %q", body.Status)
	}
	raw := rec.Body.String()
	if strings.Contains(raw, `"components"`) {
		t.Fatalf("healthz included components: %s", raw)
	}
}

type statusComponent struct {
	id, state, reason string
}

func decodeStatus(t *testing.T, rec *httptest.ResponseRecorder) map[string]statusComponent {
	t.Helper()
	var body struct {
		Components []struct {
			ID     string `json:"id"`
			State  string `json:"state"`
			Reason string `json:"reason"`
		} `json:"components"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	out := make(map[string]statusComponent, len(body.Components))
	for _, item := range body.Components {
		out[item.ID] = statusComponent{id: item.ID, state: item.State, reason: item.Reason}
	}
	return out
}

func TestStatusToolLinksSetUp(t *testing.T) {
	srv, _ := testServer(t, nil)
	srv.cfg.PgAdminURL = "https://pgadmin-canary.example.test/browser"
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	got := decodeStatus(t, rec)
	if got["tool_links"].state != "set_up" || got["tool_links"].reason != "" {
		t.Fatalf("tool_links = %#v", got["tool_links"])
	}
	if got["tool_links"].state == "unavailable" || got["tool_links"].state == "not_implemented" {
		t.Fatalf("tool_links forbidden state: %#v", got["tool_links"])
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "pgadmin-canary.example.test") || strings.Contains(raw, "https://") {
		t.Fatalf("status included URL: %s", raw)
	}
}

func TestStatusToolLinksSetUpWithRedisInsightAlone(t *testing.T) {
	srv, _ := testServer(t, nil)
	srv.cfg.RedisInsightURL = "https://redis-insight-canary.example.test"
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	got := decodeStatus(t, rec)
	if got["tool_links"].state != "set_up" {
		t.Fatalf("tool_links = %#v", got["tool_links"])
	}
	if strings.Contains(rec.Body.String(), "redis-insight-canary.example.test") {
		t.Fatalf("status included URL: %s", rec.Body.String())
	}
}

func TestStatusPostgresUnavailableKeepsToolLinks(t *testing.T) {
	svc := postgresadmin.NewService(&postgresadmin.MemoryCatalog{PingErr: postgresadmin.ErrUnavailable}, postgresadmin.NewPolicy(config.Config{}))
	srv := testServerWithPostgres(t, svc)
	srv.cfg.PgAdminURL = "https://pgadmin.example.com"
	srv.cfg.RedisInsightURL = "https://redis-insight.example.com"
	seedOwner(t, srv)
	h := srv.Handler()
	cookie, csrf := login(t, h)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, authed(http.MethodGet, "/api/v1/status", cookie, csrf, ""))
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	got := decodeStatus(t, rec)
	if got["postgres_direct"].state != "unavailable" {
		t.Fatalf("postgres = %#v", got["postgres_direct"])
	}
	if got["tool_links"].state != "set_up" || got["tool_links"].reason != "" {
		t.Fatalf("tool_links = %#v", got["tool_links"])
	}
	raw := rec.Body.String()
	if strings.Contains(raw, "pgadmin.example.com") || strings.Contains(raw, "redis-insight.example.com") {
		t.Fatalf("status included URL: %s", raw)
	}
	if len(got) != 5 {
		t.Fatalf("components = %#v", got)
	}
}

func TestHealthzUnchangedDoesNotReadToolURLs(t *testing.T) {
	srv, _ := testServer(t, nil)
	srv.cfg.PgAdminURL = "https://pgadmin-canary.example.test"
	srv.cfg.RedisInsightURL = "https://redis-insight-canary.example.test"
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/healthz", nil)
	srv.Handler().ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d body = %s", rec.Code, rec.Body.Bytes())
	}
	var body healthzBody
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body.Status != "ok" {
		t.Fatalf("status = %q", body.Status)
	}
	raw := rec.Body.String()
	if strings.Contains(raw, `"components"`) || strings.Contains(raw, "tool_links") || strings.Contains(raw, "pgadmin-canary.example.test") || strings.Contains(raw, "redis-insight-canary.example.test") {
		t.Fatalf("healthz leaked tool URLs: %s", raw)
	}
}
