package integration

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

func noRoom(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "53200"
}

// takeRoom runs a statement for ever more locks until not one more fits. of has the
// place of the first number and of how many.
func takeRoom(t *testing.T, conn *pgx.Conn, of string, step int) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	for next := 1; step > 0; next += step {
		if _, err := conn.Exec(ctx, fmt.Sprintf(of, next, step)); noRoom(err) {
			if conn.PgConn().TxStatus() == 'E' {
				mustExec(t, conn, "ROLLBACK TO SAVEPOINT part")
			}
			step /= 10
		} else if err != nil {
			t.Fatalf("take locks: %v", err)
		}
	}
}

// TestLiveOneWebsiteTakesTheRoomForLocks: PostgreSQL has one table for the locks of all
// databases and no limit for one role. When a website has filled it, nobody can sign in,
// and the list of the databases cannot be read. The alert still has to name the website,
// and the page Activity has to end its connections.
func TestLiveOneWebsiteTakesTheRoomForLocks(t *testing.T) {
	l := openLiveAdmin(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	mustExec(t, l.super, "GRANT pg_read_all_stats TO "+l.admin)
	shop, owner := "shop_"+liveSuffix(t), "app_shop_"+liveSuffix(t)
	l.dropLater(t, []string{shop}, []string{owner})
	created, err := l.svc.Create(ctx, shop, owner)
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	open := func(t *testing.T) *pgx.Conn { return livePGConn(t, l.host, l.port, shop, owner, created.Password) }
	use := func(t *testing.T, l livePG) postgresadmin.LockUse {
		t.Helper()
		start := time.Now()
		out, err := l.svc.LockUse(ctx)
		if err != nil || time.Since(start) > 3*time.Second {
			t.Fatalf("LockUse = %+v %v after %s", out, err, time.Since(start))
		}
		return out
	}
	// console is one that looked once, while there was room. Each part of the test has its
	// own, so that no other part has shown PostgreSQL the way before.
	console := func(t *testing.T) livePG {
		t.Helper()
		one := l
		one.svc = l.openAgain(t)
		if got := use(t, one); got.Percent > 20 {
			t.Fatalf("before: %+v", got)
		}
		return one
	}
	full := func(t *testing.T, l livePG) {
		t.Helper()
		if _, err := pgx.Connect(ctx, livePGDSN(l.host, l.port, shop, owner, created.Password)); !noRoom(err) {
			t.Fatalf("somebody can still sign in: %v", err)
		}
		if got := use(t, l); got.Percent < 90 || got.Database != shop || got.User != owner {
			t.Fatalf("LockUse = %+v", got)
		}
	}
	holds := func(t *testing.T, l livePG, conn *pgx.Conn) postgresadmin.ActivitySession {
		t.Helper()
		all := l.activity(t)
		one, seen := sessionOf(all, conn)
		if !seen || all.Locks.Percent < 90 || one.Locks < 100 || one.Who != postgresadmin.SessionProject || !one.MayEnd || one.Database != shop || one.User != owner {
			t.Fatalf("%d%% taken, holder = %+v of %+v", all.Locks.Percent, one, all.Sessions)
		}
		return one
	}
	end := func(t *testing.T, l livePG, one postgresadmin.ActivitySession) {
		t.Helper()
		if ended, err := l.svc.EndConnection(ctx, sessionID(t, one)); err != nil || !ended.Stopped || ended.Database != shop || ended.User != owner {
			t.Fatalf("end = %+v %v", ended, err)
		}
	}
	// Each connection has numbers of its own, so none waits for another one.
	const advisory = "SELECT count(pg_advisory_lock(pg_backend_pid(), g)) FROM generate_series(%[1]d, %[1]d + %[2]d - 1) g"

	t.Run("an idle connection", func(t *testing.T) {
		console := console(t)
		quiet, conn := open(t), open(t)
		mustExec(t, quiet, fmt.Sprintf(advisory, 1, 200))
		if one, seen := sessionOf(console.activity(t), quiet); seen {
			t.Fatalf("there is room for all: %+v", one)
		}
		takeRoom(t, conn, advisory, 1000)
		full(t, console)
		end(t, console, holds(t, console, conn))
		if _, err := console.svc.List(ctx); err != nil {
			t.Fatalf("the list of the databases, after it: %v", err)
		}
	})

	// With locks that shut everybody out of a table, PostgreSQL also has no short way left
	// for the small ones, and cannot even read or plan a statement that it does not know.
	t.Run("thousands of new tables", func(t *testing.T) {
		console := console(t)
		conn := open(t)
		mustExec(t, conn, "BEGIN")
		takeRoom(t, conn, "SAVEPOINT part; DO $$ BEGIN FOR i IN %[1]d..%[1]d + %[2]d - 1 LOOP EXECUTE format('CREATE TABLE part_%%s_%[2]d (id int)', i); END LOOP; END $$", 100)
		takeRoom(t, open(t), advisory, 1000)
		if _, err := console.svc.List(ctx); !errors.Is(err, postgresadmin.ErrUnavailable) {
			t.Fatalf("the list of the databases: %v", err)
		}
		full(t, console)
		end(t, console, holds(t, console, conn))
		// PostgreSQL first removes the tables, and gives the locks back then.
		for deadline := time.Now().Add(10 * time.Second); use(t, console).Percent > 75; time.Sleep(200 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("still full: %+v", console.activity(t))
			}
		}
	})

	// It takes every place that gets free, in one query after the other.
	t.Run("a program that goes on taking", func(t *testing.T) {
		console := console(t)
		first, second := open(t), open(t)
		takeRoom(t, first, advisory, 1000)
		var done []<-chan error
		for i, conn := range []*pgx.Conn{first, second} {
			done = append(done, inBackground(conn, fmt.Sprintf(`DO $$ DECLARE k bigint := %d00000000; BEGIN LOOP BEGIN k := k + 1; PERFORM pg_advisory_lock(k); EXCEPTION WHEN out_of_memory THEN END; END LOOP; END $$`, i+1)))
		}
		time.Sleep(300 * time.Millisecond)
		if got := use(t, console); got.Percent < 90 || got.User != owner {
			t.Fatalf("LockUse = %+v", got)
		}
		end(t, console, holds(t, console, first))
		cutOff(t, "the first", first, done[0])
		time.Sleep(time.Second)
		end(t, console, holds(t, console, second))
		cutOff(t, "the second", second, done[1])
		if got := use(t, console); got.Percent > 20 {
			t.Fatalf("after it: %+v", got)
		}
	})

	// One query after the other, each in a transaction of its own: what the owner saw is
	// the connection that holds the locks.
	t.Run("a busy program", func(t *testing.T) {
		console := console(t)
		conn := open(t)
		takeRoom(t, conn, advisory, 1000)
		done := busy(conn, "SELECT 1")
		one := holds(t, console, conn)
		time.Sleep(200 * time.Millisecond)
		if _, err := console.svc.CancelQuery(ctx, sessionID(t, one)); !errors.Is(err, postgresadmin.ErrConflict) {
			t.Fatalf("cancel a query that is over: %v", err)
		}
		end(t, console, one)
		cutOff(t, "the busy program", conn, done)
	})

	// The console made it after its last look, and the room is full before the next one.
	t.Run("a new website", func(t *testing.T) {
		console := console(t)
		blog, writer := "blog_"+liveSuffix(t), "app_blog_"+liveSuffix(t)
		l.dropLater(t, []string{blog}, []string{writer})
		made, err := console.svc.Create(ctx, blog, writer)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		conn := livePGConn(t, l.host, l.port, blog, writer, made.Password)
		takeRoom(t, conn, advisory, 1000)
		if got := use(t, console); got.Percent < 90 || got.Database != blog || got.User != writer {
			t.Fatalf("LockUse = %+v", got)
		}
		all := console.activity(t)
		one, seen := sessionOf(all, conn)
		if !seen || one.Database != blog || one.User != writer || !one.MayEnd {
			t.Fatalf("holder = %+v of %+v", one, all)
		}
		if ended, err := console.svc.EndConnection(ctx, sessionID(t, one)); err != nil || !ended.Stopped {
			t.Fatalf("end = %+v %v", ended, err)
		}
	})

	// Somebody else made it, so the console does not know its names. It says so, and lets it be.
	t.Run("a database that has no name yet", func(t *testing.T) {
		console := console(t)
		blog := "blog_" + liveSuffix(t)
		l.dropLater(t, []string{blog}, nil)
		mustExec(t, l.super, "CREATE DATABASE "+blog+" OWNER "+owner)
		conn := livePGConn(t, l.host, l.port, blog, owner, created.Password)
		takeRoom(t, conn, advisory, 1000)
		if got := use(t, console); got.Percent < 90 || got.Database != "" || got.User != owner {
			t.Fatalf("LockUse = %+v", got)
		}
		all := console.activity(t)
		if one, seen := sessionOf(all, conn); !seen || one.Database != "?" || one.User != owner || one.Who != postgresadmin.SessionOther || one.MayEnd {
			t.Fatalf("holder = %+v of %+v", one, all)
		}
		for _, base := range all.Connections.Databases {
			if base.Database == "" || base.Database == "?" && base.Project {
				t.Fatalf("connections = %+v", all.Connections)
			}
		}
		mustExec(t, l.super, fmt.Sprintf("SELECT pg_terminate_backend(%d, 10000)", conn.PgConn().PID()))
	})

	// It belongs to no connection, so nobody can be named, least of all the console.
	// PostgreSQL does not allow it from the start.
	var prepared int
	if err := l.super.QueryRow(ctx, "SELECT current_setting('max_prepared_transactions')::int").Scan(&prepared); err != nil {
		t.Fatal(err)
	}
	if prepared > 0 {
		t.Run("a prepared transaction", func(t *testing.T) {
			conn := open(t)
			mustExec(t, conn, "BEGIN")
			mustExec(t, conn, "SELECT count(pg_advisory_xact_lock(g)) FROM generate_series(1, 1000) g")
			// It outlives its connection, so it must not stay behind whatever happens.
			mustExec(t, conn, "PREPARE TRANSACTION '"+shop+"'")
			got := func() postgresadmin.LockUse {
				defer mustExec(t, conn, "ROLLBACK PREPARED '"+shop+"'")
				return use(t, l)
			}()
			if got.Percent == 0 || got.Database != "" || got.User != "" {
				t.Fatalf("LockUse = %+v", got)
			}
		})
	}

	// Each has only a few more than PostgreSQL makes room for with a connection.
	t.Run("many connections", func(t *testing.T) {
		console := console(t)
		mustExec(t, l.super, "ALTER ROLE "+owner+" CONNECTION LIMIT -1")
		var share, most int
		if err := l.super.QueryRow(ctx, "SELECT current_setting('max_locks_per_transaction')::int, current_setting('max_connections')::int").Scan(&share, &most); err != nil {
			t.Fatal(err)
		}
		opened := 0
		all := console.activity(t)
		for ; all.Locks.Percent < 50; all = console.activity(t) {
			if opened++; opened > most*3/4 {
				t.Fatalf("%d connections take %d%%", opened, all.Locks.Percent)
			}
			mustExec(t, open(t), fmt.Sprintf(advisory, 1, share+5))
		}
		if len(all.Sessions) != opened {
			t.Fatalf("%d of %d connections are there: %+v", len(all.Sessions), opened, all.Sessions)
		}
		end(t, console, all.Sessions[0])
	})

	// The console starts while there is no room. It cannot sign in, and the alert says why.
	t.Run("no connection", func(t *testing.T) {
		conn := open(t)
		takeRoom(t, conn, advisory, 1000)
		late := l.openAgain(t)
		got, err := late.LockUse(ctx)
		if err != nil || got != (postgresadmin.LockUse{Percent: 100}) {
			t.Fatalf("LockUse = %+v %v", got, err)
		}
		if _, err := late.Activity(ctx); !errors.As(err, new(postgresadmin.NoRoomForLocks)) {
			t.Fatalf("Activity: %v", err)
		}
		var why postgresadmin.Unavailable
		if err := late.Ping(ctx); !errors.As(err, &why) || why.Reason != postgresadmin.ReasonLocksFull {
			t.Fatalf("Ping: %v", err)
		}
		// Once there is room it finds its way back by itself.
		if err := conn.Close(ctx); err != nil {
			t.Fatal(err)
		}
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(500 * time.Millisecond) {
			if got, err = late.LockUse(ctx); err == nil && got.Percent < 20 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("LockUse, with room again = %+v %v", got, err)
			}
		}
	})
}
