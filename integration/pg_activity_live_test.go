package integration

import (
	"context"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

const secretOfAWebsite = "canary-secret-of-a-website"

func (l livePG) activity(t *testing.T) postgresadmin.Activity {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := l.svc.Activity(ctx)
	if err != nil {
		t.Fatalf("Activity: %v", err)
	}
	for _, one := range out.Sessions {
		if strings.Contains(one.Query, secretOfAWebsite) {
			t.Fatalf("a text in quotes left PostgreSQL: %q", one.Query)
		}
	}
	return out
}

func sessionOf(all postgresadmin.Activity, conn *pgx.Conn) (postgresadmin.ActivitySession, bool) {
	at := slices.IndexFunc(all.Sessions, func(one postgresadmin.ActivitySession) bool { return one.PID == int32(conn.PgConn().PID()) })
	if at < 0 {
		return postgresadmin.ActivitySession{}, false
	}
	return all.Sessions[at], true
}

// await looks until the session is as the test needs it.
func (l livePG) await(t *testing.T, conn *pgx.Conn, what string, good func(postgresadmin.ActivitySession) bool) postgresadmin.ActivitySession {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); ; time.Sleep(200 * time.Millisecond) {
		all := l.activity(t)
		one, ok := sessionOf(all, conn)
		if ok && good(one) {
			return one
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s: %+v in %+v", what, one, all.Sessions)
		}
	}
}

// inBackground runs a statement that is stopped from outside.
func inBackground(conn *pgx.Conn, sql string) <-chan error {
	done := make(chan error, 1)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		_, err := conn.Exec(ctx, sql)
		done <- err
	}()
	return done
}

func sessionID(t *testing.T, one postgresadmin.ActivitySession) postgresadmin.SessionID {
	t.Helper()
	id, err := postgresadmin.ParseSessionID(one.ID)
	if err != nil {
		t.Fatalf("%q: %v", one.ID, err)
	}
	return id
}

func endedWith(t *testing.T, what string, done <-chan error, code string) {
	t.Helper()
	select {
	case err := <-done:
		var pgErr *pgconn.PgError
		if !errors.As(err, &pgErr) || pgErr.Code != code {
			t.Fatalf("%s: %v, wanted %s", what, err, code)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s still runs", what)
	}
}

// TestLiveActivity makes a server slow in the three usual ways, and looks at it as a role
// with exactly the rights that the installer gives the console: a query that takes long,
// one that waits for another, and a transaction that somebody forgot.
func TestLiveActivity(t *testing.T) {
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	suffix := liveSuffix(t)
	shop, owner := "shop_"+suffix, "app_shop_"+suffix
	byHand := "byhand_" + suffix
	l.dropLater(t, []string{shop}, []string{owner, byHand})
	created, err := l.svc.Create(ctx, shop, owner)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	open := func(user, password string) *pgx.Conn { return livePGConn(t, l.host, l.port, shop, user, password) }
	mustExec(t, l.super, "CREATE ROLE "+byHand+" LOGIN PASSWORD 'by-hand'")
	mustExec(t, l.super, "GRANT CONNECT ON DATABASE "+shop+" TO "+byHand)
	superPassword := livePGPassword(t, livePasswordFile(t))

	forgetful := open(owner, created.Password)
	mustExec(t, forgetful, "BEGIN")
	mustExec(t, forgetful, "SELECT '"+secretOfAWebsite+"'")
	forgotten := time.Now()

	holder, waiter, slow := open(owner, created.Password), open(owner, created.Password), open(owner, created.Password)
	mustExec(t, holder, "CREATE TABLE orders (id int PRIMARY KEY, note text)")
	mustExec(t, holder, "INSERT INTO orders SELECT g, repeat('x', 200) FROM generate_series(1, 30000) g")
	mustExec(t, holder, "BEGIN")
	mustExec(t, holder, "UPDATE orders SET note = '"+secretOfAWebsite+"' WHERE id = 1")
	waiterDone := inBackground(waiter, "UPDATE orders SET note = '"+secretOfAWebsite+"' WHERE id = 1")
	slowDone := inBackground(slow, "SELECT pg_sleep(300), '"+secretOfAWebsite+"'")
	foreign, admin := open(byHand, "by-hand"), open("postgres", superPassword)
	foreignDone, adminDone := inBackground(foreign, "SELECT pg_sleep(300)"), inBackground(admin, "SELECT pg_sleep(300)")

	runs := func(one postgresadmin.ActivitySession) bool { return one.State == postgresadmin.SessionRuns }
	l.await(t, slow, "the slow query, without the grant", runs)
	before := l.activity(t)
	if _, seen := sessionOf(before, foreign); before.SeesAll || seen {
		t.Fatalf("PostgreSQL hides a role that the console does not belong to: %+v", before)
	}
	// This is all that the installer adds for the page.
	mustExec(t, l.super, "GRANT pg_read_all_stats TO "+l.admin)

	one := l.await(t, slow, "the slow query", runs)
	if one.Who != postgresadmin.SessionProject || !one.MayEnd || one.Database != shop || one.User != owner || one.Waits != postgresadmin.WaitsTimer ||
		one.Query != "SELECT pg_sleep(300), '…'" || one.Seconds < 1 || one.TransactionSeconds == nil {
		t.Fatalf("slow = %+v", one)
	}
	blocked := l.await(t, waiter, "the query that waits", func(one postgresadmin.ActivitySession) bool { return one.Waits == postgresadmin.WaitsLock })
	if !slices.Equal(blocked.BlockedBy, []int32{int32(holder.PgConn().PID())}) || blocked.Query != "UPDATE orders SET note = '…' WHERE id = 1" {
		t.Fatalf("blocked = %+v", blocked)
	}
	all := l.activity(t)
	inTheWay, seen := sessionOf(all, holder)
	if !seen || !all.SeesAll || !inTheWay.Blocks || inTheWay.State != postgresadmin.SessionOpen || !inTheWay.MayEnd || all.Sessions[0].PID != inTheWay.PID {
		t.Fatalf("holder = %+v in %+v", inTheWay, all)
	}
	at := slices.IndexFunc(all.Connections.Databases, func(one postgresadmin.ConnectionsOfBase) bool { return one.Database == shop })
	if at < 0 || all.Connections.Max < 10 || all.Connections.Kept < 1 || all.Connections.Used < all.Connections.Databases[at].Used {
		t.Fatalf("connections = %+v", all.Connections)
	}
	if use := all.Connections.Databases[at]; use.Used != 6 || use.Running != 4 || use.Open != 2 || !use.Project {
		t.Fatalf("connections of %s = %+v", shop, use)
	}

	// Only a project's is ever stopped, and only what runs can be canceled.
	for name, kept := range map[string]struct {
		conn *pgx.Conn
		who  string
	}{"a role made by hand": {foreign, postgresadmin.SessionOther}, "a superuser": {admin, postgresadmin.SessionAdministrator}} {
		one := l.await(t, kept.conn, name, runs)
		if one.Who != kept.who || one.MayEnd {
			t.Fatalf("%s = %+v", name, one)
		}
		if _, err := l.svc.EndConnection(ctx, sessionID(t, one)); !errors.Is(err, postgresadmin.ErrProtected) {
			t.Fatalf("end %s: %v", name, err)
		}
		if _, err := l.svc.CancelQuery(ctx, sessionID(t, one)); !errors.Is(err, postgresadmin.ErrProtected) {
			t.Fatalf("cancel %s: %v", name, err)
		}
	}
	if _, err := l.svc.CancelQuery(ctx, sessionID(t, inTheWay)); !errors.As(err, new(postgresadmin.NothingRuns)) {
		t.Fatalf("cancel where nothing runs: %v", err)
	}
	wrong := sessionID(t, blocked)
	for name, id := range map[string]postgresadmin.SessionID{
		"another connection": {PID: wrong.PID, BackendStart: wrong.BackendStart + 1, QueryStart: wrong.QueryStart},
		"another query":      {PID: wrong.PID, BackendStart: wrong.BackendStart, QueryStart: wrong.QueryStart - 1},
	} {
		if _, err := l.svc.EndConnection(ctx, id); !errors.As(err, new(postgresadmin.SessionGone)) {
			t.Fatalf("%s: %v", name, err)
		}
	}

	ended, err := l.svc.CancelQuery(ctx, sessionID(t, blocked))
	if err != nil || !ended.Stopped || ended.Database != shop || ended.User != owner {
		t.Fatalf("cancel = %+v %v", ended, err)
	}
	endedWith(t, "the canceled query", waiterDone, "57014")
	mustExec(t, waiter, "SELECT 1") // its connection still works
	if _, err := l.svc.CancelQuery(ctx, sessionID(t, blocked)); !errors.As(err, new(postgresadmin.SessionGone)) {
		t.Fatalf("cancel again: %v", err)
	}
	if ended, err = l.svc.EndConnection(ctx, sessionID(t, inTheWay)); err != nil || !ended.Stopped {
		t.Fatalf("end = %+v %v", ended, err)
	}
	mustExec(t, waiter, "UPDATE orders SET note = 'free' WHERE id = 1") // nothing is in the way any more
	if ended, err = l.svc.EndConnection(ctx, sessionID(t, l.await(t, slow, "the slow query", runs))); err != nil || !ended.Stopped {
		t.Fatalf("end = %+v %v", ended, err)
	}
	endedWith(t, "the ended connection", slowDone, "57P01")

	l.largestTables(t, shop, open(owner, created.Password))
	l.slowQueries(t, shop, owner, waiter)

	// The page calls a transaction forgotten after a minute in which nothing ran.
	if _, seen := sessionOf(l.activity(t), forgetful); seen && time.Since(forgotten) < postgresadmin.TransactionForgotten {
		t.Fatal("the transaction is not forgotten yet")
	}
	time.Sleep(time.Until(forgotten.Add(postgresadmin.TransactionForgotten + time.Second)))
	one = l.await(t, forgetful, "the forgotten transaction", func(one postgresadmin.ActivitySession) bool { return one.State == postgresadmin.SessionOpen })
	if one.Blocks || one.Seconds < 60 || one.Query != "SELECT '…'" || !one.MayEnd {
		t.Fatalf("forgotten = %+v", one)
	}
	if ended, err = l.svc.EndConnection(ctx, sessionID(t, one)); err != nil || !ended.Stopped {
		t.Fatalf("end = %+v %v", ended, err)
	}

	// Seeing more, the console must not fail at the sessions that it may not end: those
	// of the project go, and PostgreSQL keeps the database while an administrator is in it.
	if _, err := l.svc.Drop(ctx, shop); err == nil {
		t.Fatal("the database went under an administrator")
	}
	if waiter.Ping(ctx) == nil {
		t.Fatal("a session of the project was left, because one of an administrator could not be ended")
	}
	_ = foreign.PgConn().CancelRequest(ctx)
	_ = admin.PgConn().CancelRequest(ctx)
	endedWith(t, "the query of the role made by hand", foreignDone, "57014")
	endedWith(t, "the query of the administrator", adminDone, "57014")
	_, _ = foreign.Close(ctx), admin.Close(ctx)
	if _, err := l.svc.Drop(ctx, shop); err != nil {
		t.Fatalf("Drop: %v", err)
	}
}

func (l livePG) largestTables(t *testing.T, database string, conn *pgx.Conn) {
	t.Helper()
	mustExec(t, conn, "CREATE TABLE parts (id int) PARTITION BY RANGE (id)")
	mustExec(t, conn, "CREATE TABLE parts_1 PARTITION OF parts FOR VALUES FROM (0) TO (40000)")
	mustExec(t, conn, "CREATE TABLE parts_2 PARTITION OF parts FOR VALUES FROM (40000) TO (100000)")
	mustExec(t, conn, "INSERT INTO parts SELECT generate_series(1, 80000)")
	mustExec(t, conn, "CREATE TABLE litter (id int) WITH (autovacuum_enabled = false)")
	mustExec(t, conn, "INSERT INTO litter SELECT generate_series(1, 20000)")
	mustExec(t, conn, "DELETE FROM litter WHERE id > 1000")
	mustExec(t, conn, "ANALYZE")
	mustExec(t, conn, "SELECT pg_stat_force_next_flush()")
	// A migration holds this one. The page is needed just then.
	mustExec(t, conn, "BEGIN")
	mustExec(t, conn, "LOCK TABLE orders IN ACCESS EXCLUSIVE MODE")
	defer mustExec(t, conn, "COMMIT")

	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	start := time.Now()
	largest, err := l.svc.LargestTables(ctx)
	if err != nil || slices.Contains(largest.Unknown, database) || time.Since(start) > 10*time.Second {
		t.Fatalf("LargestTables = %+v %v after %s", largest, err, time.Since(start))
	}
	tables := map[string]postgresadmin.LargeOne{}
	for _, one := range largest.Tables {
		if one.Database == database {
			tables[one.Schema+"."+one.Name] = one
		}
	}
	orders, parts, litter := tables["public.orders"], tables["public.parts"], tables["public.litter"]
	if len(tables) != 3 || orders.SizeBytes < 6_000_000 || orders.IndexBytes < 300_000 || orders.EstimatedRows == nil || *orders.EstimatedRows != 30000 {
		t.Fatalf("orders = %+v of %+v", orders, largest.Tables)
	}
	if parts.SizeBytes < 2_500_000 || parts.EstimatedRows == nil || *parts.EstimatedRows != 80000 || parts.VacuumLate {
		t.Fatalf("parts = %+v", parts)
	}
	if litter.DeadRows != 19000 || !litter.VacuumLate {
		t.Fatalf("litter = %+v", litter)
	}
}

func (l livePG) slowQueries(t *testing.T, database, owner string, conn *pgx.Conn) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	look := func() postgresadmin.SlowQueries {
		out, err := l.svc.SlowQueries(ctx)
		if err != nil {
			t.Fatalf("SlowQueries: %v", err)
		}
		return out
	}
	loaded := queryStrings(t, l.super, "SELECT count(*)::text FROM pg_settings WHERE name = 'pg_stat_statements.max'")[0] == "1"
	if !loaded {
		if os.Getenv("REDGRES_TEST_POSTGRES_COUNTS") != "" {
			t.Fatal("pg_stat_statements is not loaded, and this server must have it")
		}
		if got := look(); got.State != postgresadmin.CountersOff || len(got.Queries) != 0 || got.Since != nil {
			t.Fatalf("without the library: %+v", got)
		}
		return
	}
	mustExec(t, l.super, "DROP EXTENSION IF EXISTS pg_stat_statements")
	mustExec(t, l.super, "DROP SCHEMA IF EXISTS redgres_stats")
	if got := look(); got.State != postgresadmin.CountersHidden {
		t.Fatalf("without the extension: %+v", got)
	}
	// What the installer and the root job run.
	mustExec(t, l.super, "CREATE SCHEMA redgres_stats")
	mustExec(t, l.super, "REVOKE ALL ON SCHEMA redgres_stats FROM PUBLIC")
	mustExec(t, l.super, "CREATE EXTENSION pg_stat_statements WITH SCHEMA redgres_stats")
	t.Cleanup(func() {
		conn, err := pgx.Connect(context.Background(), livePGDSN(l.host, l.port, "postgres", "postgres", livePGPassword(t, livePasswordFile(t))))
		if err == nil {
			_, err = conn.Exec(context.Background(), "DROP SCHEMA redgres_stats CASCADE")
			_ = conn.Close(context.Background())
		}
		if err != nil {
			t.Errorf("cleanup counters: %v", err)
		}
	})
	if got := look(); got.State != postgresadmin.CountersHidden {
		t.Fatalf("without the right to the schema: %+v", got)
	}
	mustExec(t, l.super, "GRANT USAGE ON SCHEMA redgres_stats TO "+l.admin)
	mustExec(t, l.super, "SELECT redgres_stats.pg_stat_statements_reset()")
	for range 3 {
		mustExec(t, conn, "SELECT pg_sleep(0.1), count(*) FROM orders WHERE note = '"+secretOfAWebsite+"'")
	}
	got := look()
	if got.State != postgresadmin.CountersOn || !got.SeesAll || got.Since == nil || len(got.Queries) == 0 {
		t.Fatalf("SlowQueries = %+v", got)
	}
	first := got.Queries[0]
	if first.Database != database || first.User != owner || first.Calls != 3 || first.MeanMS < 100 || first.TotalMS < 300 || first.Rows != 3 ||
		first.SharePercent <= 50 || !strings.HasPrefix(first.Query, "SELECT pg_sleep($1), count(*) FROM orders") {
		t.Fatalf("first = %+v", first)
	}
	for _, one := range got.Queries {
		if one.User == "postgres" || one.User == l.admin || strings.Contains(one.Query, secretOfAWebsite) {
			t.Fatalf("this is not the query of a project: %+v", one)
		}
	}
}

// TestLiveActivityWithoutFreeConnections is the case in which the page is needed most: a
// website has taken every connection, and the console cannot open one any more.
func TestLiveActivityWithoutFreeConnections(t *testing.T) {
	l := openLiveAdmin(t, true)
	suffix := liveSuffix(t)
	greedy, shop := "greedy_"+suffix, "shop_"+suffix
	l.dropLater(t, []string{shop}, []string{greedy, "app_" + shop})
	if _, err := l.svc.Create(context.Background(), shop, "app_"+shop); err != nil {
		t.Fatalf("Create: %v", err)
	}
	mustExec(t, l.super, "GRANT pg_read_all_stats TO "+l.admin)
	mustExec(t, l.super, "CREATE ROLE "+greedy+" LOGIN PASSWORD 'greedy'")
	l.activity(t) // the connection of the page is open
	for full := false; !full; {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		conn, err := pgx.Connect(ctx, livePGDSN(l.host, l.port, "postgres", greedy, "greedy"))
		cancel()
		var pgErr *pgconn.PgError
		if full = errors.As(err, &pgErr) && pgErr.Code == "53300"; !full && err != nil {
			t.Fatalf("connect: %v", err)
		}
		if err == nil {
			t.Cleanup(func() { _ = conn.Close(context.Background()) })
		}
	}
	use := l.activity(t).Connections
	if use.Used < use.Max-use.Kept || len(use.Databases) == 0 || use.Databases[0].Database != "postgres" || use.Databases[0].Project {
		t.Fatalf("connections = %+v", use)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if _, err := l.svc.SlowQueries(ctx); err != nil {
		t.Fatalf("SlowQueries: %v", err)
	}
	var full postgresadmin.NoConnectionLeft
	if out, err := l.svc.LargestTables(ctx); !errors.As(err, &full) || !errors.Is(err, postgresadmin.ErrUnavailable) {
		t.Fatalf("LargestTables = %+v %v", out, err)
	}
}
