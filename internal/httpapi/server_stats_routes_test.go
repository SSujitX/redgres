package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/hoststats"
)

const statsPath = "/api/v1/server/stats"

type fakeStats struct {
	*testing.T
	stats  hoststats.Stats
	points []hoststats.Point
	err    error
}

func (f *fakeStats) Now(ctx context.Context) (hoststats.Stats, error) {
	if until, ok := ctx.Deadline(); !ok || time.Until(until) > statsWait {
		f.Error("the page would wait for a measurement without an end")
	}
	return f.stats, f.err
}
func (f *fakeStats) History() []hoststats.Point { return f.points }
func (f *fakeStats) Keep(_ context.Context, failed func(error)) {
	failed(f.err)
}

func statsSession(t *testing.T) (*Server, *fakeStats, *strings.Builder, func(path string) *httptest.ResponseRecorder) {
	t.Helper()
	srv, _ := testServer(t, nil)
	seedOwner(t, srv)
	stats, log := &fakeStats{T: t, points: []hoststats.Point{}}, &strings.Builder{}
	srv.stats, srv.log = stats, slog.New(slog.NewJSONHandler(log, nil))
	h := srv.Handler()
	cookie, _ := login(t, h)
	return srv, stats, log, func(path string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authed(http.MethodGet, path, cookie, "", ""))
		return rec
	}
}

// The pages are built on these names.
func TestServerStats(t *testing.T) {
	_, source, _, get := statsSession(t)
	at := time.Date(2026, 12, 24, 10, 0, 0, 0, time.UTC)
	source.stats = hoststats.Stats{At: at}
	rec := get(statsPath + "?live=1")
	var body map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	for _, name := range []string{"at", "system", "cpu", "memory", "disks", "disk_activity", "network", "services", "processes", "request_id"} {
		if _, ok := body[name]; !ok {
			t.Errorf("%s is missing", name)
		}
		delete(body, name)
	}
	if len(body) != 0 {
		t.Errorf("more than agreed: %v", body)
	}

	if rec := get(statsPath + "/history"); rec.Code != http.StatusOK || !strings.HasPrefix(rec.Body.String(), `{"every_seconds":10,"points":[],"request_id":"`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
	source.points = []hoststats.Point{{At: at}}
	if rec := get(statsPath + "/history"); !strings.HasPrefix(rec.Body.String(), `{"every_seconds":10,"points":[{"at":"2026-12-24T10:00:00Z","cpu_percent":0,"memory_percent":0,"received":null,"sent":null,"read":null,"written":null}],`) {
		t.Fatalf("%d %s", rec.Code, rec.Body)
	}
}

func TestServerStatsThatCannotBeRead(t *testing.T) {
	srv, source, log, get := statsSession(t)
	source.err = errors.New("open /proc/stat: permission denied")
	for range 3 {
		rec := get(statsPath)
		if got := errorOf(t, rec); rec.Code != http.StatusServiceUnavailable || got.Code != CodeDependencyUnavailable || strings.Contains(rec.Body.String(), "/proc") {
			t.Fatalf("%d %s", rec.Code, rec.Body)
		}
		srv.KeepServerHistory(context.Background())
	}
	if n := strings.Count(log.String(), "\n"); n != 1 || !strings.Contains(log.String(), "/proc/stat") {
		t.Fatalf("%d lines: %s", n, log)
	}
}

func TestServerStatsNeedASession(t *testing.T) {
	srv, _ := testServer(t, nil)
	h := srv.Handler()
	for _, path := range []string{statsPath, statsPath + "/history"} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, authed(http.MethodGet, path, "", "", ""))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s: %d", path, rec.Code)
		}
	}
}

// A page that is left open must be signed out like any other.
func TestOpenServerPagesDoNotKeepTheSession(t *testing.T) {
	srv, _, _, get := statsSession(t)
	idle := func() (at string) {
		t.Helper()
		if err := srv.db.QueryRow(`SELECT idle_expires_at FROM sessions`).Scan(&at); err != nil {
			t.Fatal(err)
		}
		return at
	}
	for _, path := range []string{statsPath, statsPath + "/history", carePath, carePath + "/output", "/api/v1/status", "/api/v1/audit"} {
		before := idle()
		time.Sleep(20 * time.Millisecond)
		if rec := get(path + "?live=1"); rec.Code != http.StatusOK || idle() != before {
			t.Errorf("%s: an open page keeps the session alive: %d", path, rec.Code)
		}
		if rec := get(path); rec.Code != http.StatusOK || idle() == before {
			t.Errorf("%s: a visit does not keep the session alive: %d", path, rec.Code)
		}
	}
	if _, err := srv.db.Exec(`UPDATE sessions SET idle_expires_at = ?`, time.Now().Add(-time.Minute).UTC().Format(time.RFC3339Nano)); err != nil {
		t.Fatal(err)
	}
	if rec := get(statsPath + "?live=1"); rec.Code != http.StatusUnauthorized {
		t.Fatalf("an expired session: %d", rec.Code)
	}
}
