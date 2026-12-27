package postgresadmin

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/config"
)

// The answers of PgBouncer 1.26.2, without the columns that nothing reads.
func poolerAnswers() (version, settings, pools, stats []map[string]string) {
	version = []map[string]string{{"version": "PgBouncer 1.26.2"}}
	settings = []map[string]string{
		{"key": "max_client_conn", "value": "200", "default": "100"},
		{"key": "max_db_client_connections", "value": "0"},
		{"key": "pool_mode", "value": "transaction", "default": "session"},
	}
	pool := func(database, active, waiting, busy, idle string) map[string]string {
		return map[string]string{
			"database": database, "cl_active": active, "cl_waiting": waiting, "cl_active_cancel_req": "7",
			"sv_active": busy, "sv_idle": idle, "sv_used": "1", "sv_tested": "0", "sv_login": "0", "maxwait": "3",
		}
	}
	pools = []map[string]string{pool("shop", "12", "2", "3", "4"), pool("billing", "1", "0", "0", "1"), pool("pgbouncer", "2", "0", "0", "0")}
	stats = []map[string]string{
		{"database": "shop", "avg_query_count": "40"},
		{"database": "billing", "avg_query_count": "2"},
		{"database": "pgbouncer", "avg_query_count": "9"},
	}
	return version, settings, pools, stats
}

func TestPoolerStatusCountsAppsAndNotItsOwnConsole(t *testing.T) {
	got, err := readPoolerStatus(poolerAnswers())
	if err != nil {
		t.Fatal(err)
	}
	want := PoolerStatus{
		Version: "1.26.2", PoolMode: "transaction", Clients: 15, MaxClients: 200,
		ServerConnections: 10, WaitingClients: 2, QueriesPerSecond: 42,
	}
	if got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

// Without an app the console is the only pool.
func TestPoolerStatusWithoutApps(t *testing.T) {
	version, settings, pools, stats := poolerAnswers()
	got, err := readPoolerStatus(version, settings, pools[2:], stats[2:])
	if err != nil {
		t.Fatal(err)
	}
	if want := (PoolerStatus{Version: "1.26.2", PoolMode: "transaction", MaxClients: 200}); got != want {
		t.Fatalf("got %+v want %+v", got, want)
	}
}

// A number that is missing must never be shown as zero.
func TestPoolerStatusRefusesAnswersItCannotRead(t *testing.T) {
	for name, spoil := range map[string]func(version, settings, pools, stats []map[string]string){
		"no version":     func(version, _, _, _ []map[string]string) { version[0]["version"] = "PgBouncer" },
		"no limit":       func(_, settings, _, _ []map[string]string) { settings[0]["key"] = "other" },
		"limit is text":  func(_, settings, _, _ []map[string]string) { settings[0]["value"] = "many" },
		"unknown mode":   func(_, settings, _, _ []map[string]string) { settings[2]["value"] = "canary-secret" },
		"no clients":     func(_, _, pools, _ []map[string]string) { delete(pools[0], "cl_active") },
		"no waiting":     func(_, _, pools, _ []map[string]string) { delete(pools[1], "cl_waiting") },
		"no connections": func(_, _, pools, _ []map[string]string) { delete(pools[0], "sv_idle") },
		"no queries":     func(_, _, _, stats []map[string]string) { delete(stats[1], "avg_query_count") },
	} {
		version, settings, pools, stats := poolerAnswers()
		spoil(version, settings, pools, stats)
		if got, err := readPoolerStatus(version, settings, pools, stats); !errors.Is(err, ErrUnavailable) {
			t.Errorf("%s: got %+v err %v", name, got, err)
		}
	}
	if _, err := readPoolerStatus(nil, nil, nil, nil); !errors.Is(err, ErrUnavailable) {
		t.Errorf("no answer: %v", err)
	}
}

// The console gets in where an application does not.
func TestPoolerRoomCountsLikePgBouncer(t *testing.T) {
	_, settings, _, _ := poolerAnswers()
	lists := func(used string) []map[string]string {
		return []map[string]string{{"list": "free_clients", "items": "250"}, {"list": "used_clients", "items": used}}
	}
	if err := poolerRoom(lists("199"), settings); err != nil {
		t.Fatal(err)
	}
	for _, used := range []string{"200", "201"} {
		full, ok := poolerRoom(lists(used), settings).(Unavailable)
		if !ok || full.Reason != ReasonTooManyConnections || full.Limit != 200 || full.Message != poolerFullMessage {
			t.Fatalf("%s: got %#v", used, full)
		}
	}
	// It has answered, so it is not gone.
	if err := errors.Join(poolerRoom(nil, settings), poolerRoom(lists("many"), settings), poolerRoom(lists("200"), nil)); err != nil {
		t.Fatal(err)
	}
}

// A list of databases that hangs must not hold up the state.
func TestStatusDoesNotAskForTheDatabases(t *testing.T) {
	hit := 99.5
	want := ServerStatus{Version: "18.7", UptimeSeconds: 60, Connections: 4, MaxConnections: 100, LatencyMS: 0.4, CacheHitPercent: &hit}
	svc := NewService(&MemoryCatalog{Err: errors.New("canary-secret"), StatusValue: want}, NewPolicy(config.Config{}))
	if got, err := svc.Status(context.Background()); err != nil || got != want {
		t.Fatalf("got %+v %v", got, err)
	}
}

func TestStatusErrorsHoldNoSecrets(t *testing.T) {
	canary := errors.New("password=canary-secret host=10.0.0.1")
	svc := NewService(&MemoryCatalog{StatusErr: canary, PooledConfigured: true, PingPooledErr: canary}, NewPolicy(config.Config{}))
	_, direct := svc.Status(context.Background())
	_, pooled := svc.PoolerStatus(context.Background())
	for _, err := range []error{direct, pooled} {
		if !errors.Is(err, ErrUnavailable) || strings.Contains(err.Error(), "canary") {
			t.Fatalf("err = %v", err)
		}
	}
	var none *Service
	_, direct = none.Status(context.Background())
	_, pooled = none.PoolerStatus(context.Background())
	_, unset := NewService(&MemoryCatalog{}, NewPolicy(config.Config{})).PoolerStatus(context.Background())
	for _, err := range []error{direct, pooled, unset} {
		if !errors.Is(err, ErrNotConfigured) {
			t.Fatalf("err = %v", err)
		}
	}
	var catalog PoolCatalog
	if _, err := catalog.ServerStatus(context.Background()); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("err = %v", err)
	}
	if _, err := catalog.PoolerStatus(context.Background()); !errors.Is(err, ErrNotConfigured) {
		t.Fatalf("err = %v", err)
	}
}
