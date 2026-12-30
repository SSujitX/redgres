package postgresadmin

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/jackc/pgx/v5/pgconn"
)

// shopSession is a query of a website that has been running for 90 seconds.
func shopSession(change func(*SessionFacts)) SessionFacts {
	open := int64(95)
	facts := SessionFacts{
		PID: 4211, Backend: "client backend", Database: "shop", User: "app_shop", Member: true,
		Program: "php", Client: "10.0.0.7", State: "active",
		BackendStart: 1_700_000_000_000_001, TransactionStart: 1_700_000_095_000_003, QueryStart: 1_700_000_100_000_002,
		SinceQuery: 90, SinceState: 90, SinceTransaction: &open,
		Query: []byte("SELECT * FROM orders WHERE mail = 'a@b.c'"),
	}
	if change != nil {
		change(&facts)
	}
	return facts
}

func activityService(catalog *MemoryCatalog) *Service {
	return NewService(catalog, NewPolicy(config.Config{
		PostgresDatabase: "postgres", PostgresUser: "redgres_admin",
		PostgresProtectedDatabases: []string{"kept"}, PostgresProtectedRoles: []string{"kept_role"},
	}))
}

func withSessions(sessions ...SessionFacts) *MemoryCatalog {
	return &MemoryCatalog{MemoryActivity: MemoryActivity{Activity: ActivityFacts{At: time.Unix(1_700_000_200, 0), SeesAll: true, Sessions: sessions}}}
}

func TestSessionIDReadsWhatItWrites(t *testing.T) {
	for _, id := range []SessionID{
		{PID: 2147483647, BackendStart: 1_700_000_000_000_001, TransactionStart: 1_700_000_000_000_002, QueryStart: 7},
		{PID: 1, BackendStart: 1, QueryStart: 1},
	} {
		if got, err := ParseSessionID(id.String()); err != nil || got != id {
			t.Fatalf("%+v %v", got, err)
		}
	}
	for _, text := range []string{
		"", "1", "1-2", "1-2-3", "0-2-3-4", "1-0-3-4", "1-2-3-0", "1-2-00-4", "01-2-3-4", "-1-2-3-4", "1-2-3-4-5", "1-2-3-4 ", " 1-2-3-4", "1-2-3-4\n", "1-2-3-x", "2147483648-2-3-4",
		"1-9999999999999999999-3-4", "1-2-9999999999999999999-4", "1-2-3-9999999999999999999", "1;SELECT 1-2-3-4", strings.Repeat("1", 5000),
	} {
		if got, err := ParseSessionID(text); !errors.Is(err, ErrInvalidIdentifier) || got != (SessionID{}) {
			t.Fatalf("%.40q = %+v %v", text, got, err)
		}
	}
}

func TestActivitySaysWhoASessionBelongsTo(t *testing.T) {
	policy := activityService(nil).policy
	for name, c := range map[string]struct {
		change func(*SessionFacts)
		who    string
		keeps  bool
	}{
		"a website":                          {func(*SessionFacts) {}, SessionProject, false},
		"the console":                        {func(f *SessionFacts) { f.User = "redgres_admin" }, SessionRedgres, true},
		"the console as the user of a site":  {func(f *SessionFacts) { f.Own = true }, SessionRedgres, true},
		"a superuser":                        {func(f *SessionFacts) { f.User, f.Superuser, f.Replicates = "postgres", true, true }, SessionAdministrator, true},
		"a role made by hand":                {func(f *SessionFacts) { f.User, f.Member = "by_hand", false }, SessionByHand, true},
		"a role made by hand, in a kept db":  {func(f *SessionFacts) { f.Database, f.Member = "kept", false }, SessionOther, true},
		"a role on the list of the owner":    {func(f *SessionFacts) { f.User = "kept_role" }, SessionOther, true},
		"a database on the list":             {func(f *SessionFacts) { f.Database = "kept" }, SessionOther, true},
		"a session whose kind is hidden":     {func(f *SessionFacts) { f.Backend = "" }, SessionOther, true},
		"a restore, by its database":         {func(f *SessionFacts) { f.Database = "redgres_restore_1" }, SessionRestore, true},
		"a restore, by its role":             {func(f *SessionFacts) { f.User = "redgres_restore_1" }, SessionRestore, true},
		"a copy that follows":                {func(f *SessionFacts) { f.Backend = "walsender" }, SessionReplication, true},
		"a role for copies":                  {func(f *SessionFacts) { f.Replicates = true }, SessionReplication, true},
		"vacuum":                             {func(f *SessionFacts) { f.Backend, f.User = "autovacuum worker", "" }, SessionVacuum, true},
		"a worker of a website's own query":  {func(f *SessionFacts) { f.Backend = "parallel worker" }, SessionSystem, true},
		"a part of PostgreSQL":               {func(f *SessionFacts) { f.Backend, f.User, f.Database = "checkpointer", "", "" }, SessionSystem, true},
		"a website whose query has no start": {func(f *SessionFacts) { f.QueryStart = 0 }, SessionProject, true},
	} {
		got := policy.session(shopSession(c.change))
		if got.Who != c.who || got.MayEnd == c.keeps {
			t.Errorf("%s: %s, may end %v", name, got.Who, got.MayEnd)
		}
	}
}

func TestActivitySaysWhatASessionDoes(t *testing.T) {
	policy := activityService(nil).policy
	idle := func(f *SessionFacts) { f.State, f.SinceState = "idle in transaction", 30 }
	for name, c := range map[string]struct {
		change  func(*SessionFacts)
		state   string
		seconds int64
		waits   string
	}{
		"runs":                        {func(*SessionFacts) {}, SessionRuns, 90, ""},
		"runs a function":             {func(f *SessionFacts) { f.State = "fastpath function call" }, SessionRuns, 90, ""},
		"waits for another":           {func(f *SessionFacts) { f.WaitType = "Lock" }, SessionRuns, 90, WaitsLock},
		"waits for the disk":          {func(f *SessionFacts) { f.WaitType = "IO" }, SessionRuns, 90, WaitsDisk},
		"waits for its program":       {func(f *SessionFacts) { f.WaitType = "Client" }, SessionRuns, 90, WaitsClient},
		"sleeps":                      {func(f *SessionFacts) { f.WaitType = "Timeout" }, SessionRuns, 90, WaitsTimer},
		"waits inside":                {func(f *SessionFacts) { f.WaitType = "LWLock" }, SessionRuns, 90, WaitsInternal},
		"open":                        {idle, SessionOpen, 30, ""},
		"open, waits for its program": {func(f *SessionFacts) { idle(f); f.WaitType = "Client" }, SessionOpen, 30, ""},
		"open after a mistake":        {func(f *SessionFacts) { idle(f); f.State = "idle in transaction (aborted)" }, SessionOpen, 30, ""},
		"idle":                        {func(f *SessionFacts) { f.State = "idle" }, SessionIdle, 90, ""},
		"does not say":                {func(f *SessionFacts) { f.State = "disabled" }, SessionSays, 90, ""},
	} {
		got := policy.session(shopSession(c.change))
		if got.State != c.state || got.Seconds != c.seconds || got.Waits != c.waits {
			t.Errorf("%s: %+v", name, got)
		}
	}
}

func TestActivityAnswer(t *testing.T) {
	catalog := withSessions(
		shopSession(func(f *SessionFacts) { f.State, f.Blocks = "idle in transaction", true }),
		shopSession(func(f *SessionFacts) {
			f.PID, f.WaitType, f.BlockedBy, f.Query = 4212, "Lock", []int32{4211, 4211, 0}, []byte("<insufficient privilege>")
			f.Program, f.SinceTransaction = "caf\xe9", nil
		}),
	)
	catalog.Activity.Connections = ConnectionsInUse{Max: 100, Kept: 3, Databases: []ConnectionsOfBase{
		{Database: "shop", Used: 60, Running: 3, Open: 2, Owner: "shop_app"}, {Database: "postgres", Used: 3, Owner: "postgres"}, {Database: "by_hand", Used: 2, Owner: "postgres"},
	}}
	got, err := activityService(catalog).Activity(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if got.Connections.Used != 65 || got.Connections.Max != 100 || got.Connections.Kept != 3 || len(got.Connections.Databases) != 3 {
		t.Fatalf("connections = %+v", got.Connections)
	}
	// Only these have a page in the console.
	if bases := got.Connections.Databases; !bases[0].Project || bases[1].Project || bases[2].Project {
		t.Fatalf("databases = %+v", bases)
	}
	first, second := got.Sessions[0], got.Sessions[1]
	if first.ID != "4211-1700000000000001-1700000095000003-1700000100000002" || !first.Blocks || first.Query != "SELECT * FROM orders WHERE mail = '…'" || *first.TransactionSeconds != 95 {
		t.Fatalf("first = %+v", first)
	}
	if !slices.Equal(second.BlockedBy, []int32{4211, 0}) || second.Query != "" || second.Program != "caf\uFFFD" || second.TransactionSeconds != nil {
		t.Fatalf("second = %+v", second)
	}
	raw, err := json.Marshal(got)
	if err != nil || strings.Contains(string(raw), "a@b.c") || !strings.Contains(string(raw), `"blocked_by":[]`) {
		t.Fatalf("%s %v", raw, err)
	}

	raw, err = json.Marshal(Activity{Sessions: []ActivitySession{}, Connections: ConnectionsInUse{Databases: []ConnectionsOfBase{}}})
	empty, emptyErr := activityService(&MemoryCatalog{}).Activity(context.Background())
	quiet, quietErr := json.Marshal(empty)
	if err != nil || emptyErr != nil || quietErr != nil || strings.Contains(string(quiet), "null") || len(raw) == 0 {
		t.Fatalf("a quiet server: %s %v %v", quiet, emptyErr, quietErr)
	}
}

// The locks of a whole connection outlive its transaction, so its id has none, and the
// owner can end it whatever it runs in the meantime.
func TestActivityShowsWhoFillsTheRoomForLocks(t *testing.T) {
	catalog := withSessions(shopSession(func(f *SessionFacts) { f.Locks = 9000 }))
	catalog.Activity.Locks = LocksInUse{Percent: 88}
	got, err := activityService(catalog).Activity(context.Background())
	if err != nil || got.Locks.Percent != 88 || len(got.Sessions) != 1 || got.Sessions[0].Locks != 9000 || got.Sessions[0].ID != "4211-1700000000000001-0-1700000100000002" {
		t.Fatalf("%+v %v", got, err)
	}
}

func TestActivityIsBounded(t *testing.T) {
	sessions := make([]SessionFacts, activitySessions+1)
	for i := range sessions {
		sessions[i] = shopSession(func(f *SessionFacts) { f.PID, f.Query = int32(i+1), []byte("SELECT "+strings.Repeat("a,", 4000)) })
	}
	got, err := activityService(withSessions(sessions...)).Activity(context.Background())
	if err != nil || len(got.Sessions) != activitySessions || !got.More || !got.Sessions[0].Cut || len([]rune(got.Sessions[0].Query)) > queryRunes+1 {
		t.Fatalf("%d sessions, more %v, %v", len(got.Sessions), got.More, err)
	}
}

func idOf(facts SessionFacts) SessionID {
	return SessionID{PID: facts.PID, BackendStart: facts.BackendStart, TransactionStart: facts.TransactionStart, QueryStart: facts.QueryStart}
}

func TestStopASession(t *testing.T) {
	facts := shopSession(nil)
	id := idOf(facts)
	stop := map[string]func(*Service) (EndedSession, error){
		"cancel": func(s *Service) (EndedSession, error) { return s.CancelQuery(context.Background(), id) },
		"end":    func(s *Service) (EndedSession, error) { return s.EndConnection(context.Background(), id) },
	}
	for name, call := range stop {
		catalog := withSessions(facts)
		got, err := call(activityService(catalog))
		if err != nil || got != (EndedSession{Database: "shop", User: "app_shop", Seconds: 90, Stopped: true}) || !reflect.DeepEqual(catalog.Signals, []string{name + " " + id.String()}) {
			t.Errorf("%s: %+v %v %v", name, got, err, catalog.Signals)
		}

		for what, change := range map[string]func(*SessionFacts){
			"another connection": func(f *SessionFacts) { f.BackendStart++ },
			"another process":    func(f *SessionFacts) { f.PID++ },
		} {
			catalog = withSessions(shopSession(change))
			if _, err = call(activityService(catalog)); err != (SessionGone{}) || !errors.Is(err, ErrConflict) || len(catalog.Signals) != 0 {
				t.Errorf("%s, %s: %v %v", name, what, err, catalog.Signals)
			}
		}
		for what, change := range map[string]func(*SessionFacts){
			"the console":  func(f *SessionFacts) { f.User = "redgres_admin" },
			"its own":      func(f *SessionFacts) { f.Own = true },
			"a superuser":  func(f *SessionFacts) { f.Superuser = true },
			"a restore":    func(f *SessionFacts) { f.User = "redgres_restore_1" },
			"replication":  func(f *SessionFacts) { f.Backend = "walsender" },
			"by hand":      func(f *SessionFacts) { f.Member = false },
			"vacuum":       func(f *SessionFacts) { f.Backend = "autovacuum worker" },
			"on the list":  func(f *SessionFacts) { f.User = "kept_role" },
			"in a kept db": func(f *SessionFacts) { f.Database = "kept" },
		} {
			catalog = withSessions(shopSession(change))
			if _, err = call(activityService(catalog)); err != (SessionKept{ByHand: what == "by hand"}) || !errors.Is(err, ErrProtected) || len(catalog.Signals) != 0 {
				t.Errorf("%s, %s: %v %v", name, what, err, catalog.Signals)
			}
		}

		catalog = withSessions(facts)
		catalog.SignalErr = errors.New("canary")
		if _, err = call(activityService(catalog)); err != ErrUnavailable {
			t.Errorf("%s, PostgreSQL is gone: %v", name, err)
		}
		catalog.ActivityErr = NoConnectionLeft{Message: noConnectionsMessage}
		if _, err = call(activityService(catalog)); err != (NoConnectionLeft{Message: noConnectionsMessage}) {
			t.Errorf("%s, no connection: %v", name, err)
		}
	}
}

// Between the look and the click, and between the question and the signal, a connection
// goes on. What stops is the query that the owner saw, or the transaction with all its
// queries, and never what another program does in the same connection of PgBouncer.
func TestStopOnlyWhatTheOwnerSaw(t *testing.T) {
	alone := func(f *SessionFacts) { f.TransactionStart, f.State, f.Blocks = 0, "idle", true }
	for name, c := range map[string]struct {
		seen, now func(*SessionFacts)
		cancel    error
		end       error
	}{
		"the same":                         {nil, nil, nil, nil},
		"the next query of a transaction":  {nil, func(f *SessionFacts) { f.QueryStart++ }, SessionGone{}, nil},
		"a procedure that saves in parts":  {nil, func(f *SessionFacts) { f.TransactionStart++ }, nil, nil},
		"that one, between two parts":      {nil, func(f *SessionFacts) { f.TransactionStart = 0 }, nil, nil},
		"another transaction":              {nil, func(f *SessionFacts) { f.QueryStart++; f.TransactionStart++ }, SessionGone{}, SessionMoved{}},
		"its transaction is over":          {nil, func(f *SessionFacts) { f.State, f.TransactionStart = "idle", 0 }, NothingRuns{}, SessionMoved{}},
		"another one that is in the way":   {nil, func(f *SessionFacts) { f.QueryStart++; f.TransactionStart++; f.Blocks = true }, SessionGone{}, SessionMoved{}},
		"a lock of the whole connection":   {alone, func(f *SessionFacts) { f.QueryStart++; f.TransactionStart++; f.Blocks = true }, SessionGone{}, nil},
		"that lock, and nobody waits":      {alone, func(f *SessionFacts) { f.QueryStart++; f.TransactionStart++ }, SessionGone{}, SessionMoved{}},
		"that lock, and nothing has moved": {alone, alone, NothingRuns{}, nil},
		"many locks, and it goes on":       {alone, func(f *SessionFacts) { f.QueryStart++; f.TransactionStart++; f.Locks = 9000 }, SessionGone{}, nil},
	} {
		id := idOf(shopSession(c.seen))
		for what, want := range map[string]error{"cancel": c.cancel, "end": c.end} {
			call := (*Service).CancelQuery
			if what == "end" {
				call = (*Service).EndConnection
			}
			catalog := withSessions(shopSession(c.now))
			if got, err := call(activityService(catalog), context.Background(), id); err != want || (len(catalog.Signals) == 1) != (want == nil) || got.Database != "shop" {
				t.Errorf("%s, %s: %+v %v %v", name, what, got, err, catalog.Signals)
			}
			if want != nil {
				continue
			}
			// It moves on after the question, and just before the signal.
			catalog = withSessions(shopSession(c.now))
			catalog.BeforeEnd = func() {
				catalog.Activity.Sessions = []SessionFacts{shopSession(func(f *SessionFacts) { f.TransactionStart, f.QueryStart = 5, 5 })}
			}
			if _, err := call(activityService(catalog), context.Background(), id); !errors.Is(err, ErrConflict) || len(catalog.Signals) != 0 {
				t.Errorf("%s, %s, moved meanwhile: %v %v", name, what, err, catalog.Signals)
			}
		}
	}
}

func TestCancelNeedsAQueryThatRuns(t *testing.T) {
	facts := shopSession(func(f *SessionFacts) { f.State = "idle in transaction" })
	catalog := withSessions(facts)
	if _, err := activityService(catalog).CancelQuery(context.Background(), idOf(facts)); err != (NothingRuns{}) || !errors.Is(err, ErrConflict) || len(catalog.Signals) != 0 {
		t.Fatalf("%v %v", err, catalog.Signals)
	}
}

func TestStopSaysWhenItIsStillThere(t *testing.T) {
	facts := shopSession(nil)
	catalog := withSessions(facts)
	catalog.Unmoved = true
	start := time.Now()
	got, err := activityService(catalog).EndConnection(context.Background(), idOf(facts))
	if err != nil || got.Stopped || len(catalog.Signals) != 1 || time.Since(start) < endWait || time.Since(start) > 3*endWait {
		t.Fatalf("%+v %v %v after %s", got, err, catalog.Signals, time.Since(start))
	}
}

func TestActivityErrors(t *testing.T) {
	ctx := context.Background()
	var none *Service
	id := SessionID{PID: 1, BackendStart: 1, QueryStart: 1}
	for name, svc := range map[string]*Service{"nil": none, "empty": {}} {
		_, now := svc.Activity(ctx)
		_, end := svc.EndConnection(ctx, id)
		_, slow := svc.SlowQueries(ctx)
		_, large := svc.LargestTables(ctx)
		for _, err := range []error{now, end, slow, large} {
			if err != ErrNotConfigured {
				t.Errorf("%s: %v", name, err)
			}
		}
	}
	for routine, want := range map[string]error{
		"InitProcess": NoConnectionLeft{Message: noConnectionsMessage}, "InitPostgres": NoConnectionLeft{Message: noConnectionsMessage},
		// Somebody allowed one role or one database fewer. The server has room.
		"InitializeSessionUserId": NoConnectionLeft{Message: adminLimitMessage}, "CheckMyDatabase": ErrUnavailable,
	} {
		full := &pgconn.PgError{Code: "53300", Message: "canary", Routine: routine}
		if err := mapActivityError(fmt.Errorf("x: %w", full)); err != want || !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: %v", routine, err)
		}
	}
	locks := fmt.Errorf("x: %w", &pgconn.PgError{Code: "53200", Message: "canary", Routine: "LockAcquireExtended"})
	if err := mapActivityError(locks); err != (NoRoomForLocks{}) || !errors.Is(err, ErrUnavailable) {
		t.Fatalf("no room for locks: %v", err)
	}
	if err := unavailable(locks); err != (Unavailable{Reason: ReasonLocksFull, Message: locksFullMessage}) {
		t.Fatalf("no room for locks: %v", err)
	}
	memory := &pgconn.PgError{Code: "53200", Message: "canary", Routine: "AllocSetAllocLarge"}
	for _, err := range []error{memory, &pgconn.PgError{Code: "57014", Message: "canary"}, errors.New("canary"), context.DeadlineExceeded} {
		if got := mapActivityError(err); got != ErrUnavailable {
			t.Fatalf("%v = %v", err, got)
		}
	}
}

// The console opens connections as the role of a project, and must not offer to end
// them. Two databases of the vault can have the same one twice.
func TestOwnSessions(t *testing.T) {
	var none *ownSessions
	none.add(1)
	none.remove(1)
	own := &ownSessions{}
	own.add(7)
	own.add(7)
	own.remove(7)
	if none.has(1) || !own.has(7) || own.has(8) {
		t.Fatalf("%+v", own.pids)
	}
	own.remove(7)
	own.remove(7)
	if own.has(7) || len(own.pids) != 0 {
		t.Fatalf("%+v", own.pids)
	}
}

func TestWatchPoolIsOneBoundedConnection(t *testing.T) {
	cfg, err := watchPoolConfig(config.Config{PostgresHost: "127.0.0.1", PostgresPort: "5432", PostgresDatabase: "postgres", PostgresUser: "redgres_admin", PostgresSSLMode: "disable"}, "canary")
	if err != nil {
		t.Fatal(err)
	}
	params := cfg.ConnConfig.RuntimeParams
	if cfg.MaxConns != 1 || cfg.MinConns != 1 || cfg.MaxConnLifetime < 24*time.Hour || params["statement_timeout"] != "2500" || params["lock_timeout"] != "1000" || params["search_path"] != "pg_catalog" || params["plan_cache_mode"] != "force_generic_plan" {
		t.Fatalf("%d %d %s %v", cfg.MaxConns, cfg.MinConns, cfg.MaxConnLifetime, params)
	}
	if _, err := watchPoolConfig(config.Config{PostgresPort: "x"}, ""); err == nil || strings.Contains(err.Error(), "canary") {
		t.Fatalf("a bad port: %v", err)
	}
}

// When the console ends a question itself, pgx closes the connection. So PostgreSQL has to
// end every statement of the longest look before that.
func TestPostgresEndsASlowLookFirst(t *testing.T) {
	const statementsOfALook = 4 // StatementTimes, the longest
	if activityWork <= statementsOfALook*activityStatement {
		t.Fatalf("%s for %d statements of %s", activityWork, statementsOfALook, activityStatement)
	}
}
