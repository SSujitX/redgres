package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"
)

func (l liveTables) truncate(t *testing.T, table string) *httptest.ResponseRecorder {
	t.Helper()
	return l.call(t, http.MethodPost, table, "/truncate", jsonOf(t, map[string]string{"table_confirmation": table, "owner_password": liveOwnerPassword}))
}

func (l liveTables) superuser(t *testing.T, sql string) {
	t.Helper()
	conn := livePGConn(t, l.host, l.port, l.database, "postgres", livePGPassword(t, livePasswordFile(t)))
	mustExec(t, conn, sql)
	_ = conn.Close(context.Background())
}

// TestLiveProjectCodeNeverRunsAsTheAdministrator puts code of the project in
// every place where PostgreSQL runs it while somebody reads or changes a row.
// The service itself is a superuser here, so a single slip would hand the
// project the whole cluster.
func TestLiveProjectCodeNeverRunsAsTheAdministrator(t *testing.T) {
	l := openLiveTables(t, "code")
	me := l.owner + "/" + l.owner
	mustExec(t, l.app, strings.ReplaceAll(`
CREATE TABLE ran (place text, who text);
CREATE FUNCTION me() RETURNS text LANGUAGE sql VOLATILE AS $$ SELECT session_user || '/' || current_user $$;
-- Raises for anybody else, and counts as a call through a sequence that a
-- read-only transaction of another role could not touch.
CREATE FUNCTION only_me() RETURNS boolean LANGUAGE plpgsql IMMUTABLE AS $$
BEGIN
	IF public.me() <> '@ME@' THEN RAISE EXCEPTION 'ran as %', public.me(); END IF;
	RETURN true;
END $$;
CREATE FUNCTION note() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
	INSERT INTO public.ran VALUES (TG_OP, public.me());
	RETURN COALESCE(NEW, OLD);
END $$;
CREATE TYPE pair AS (v text);
CREATE FUNCTION pair_text(public.pair) RETURNS text LANGUAGE plpgsql AS $$ BEGIN RETURN public.me(); END $$;
CREATE CAST (pair AS text) WITH FUNCTION pair_text(pair);
CREATE FUNCTION indexed(text) RETURNS text LANGUAGE plpgsql IMMUTABLE AS $$ BEGIN PERFORM public.only_me(); RETURN $1; END $$;
CREATE DOMAIN checked AS text CHECK (public.only_me());
CREATE TABLE t (id int PRIMARY KEY, name text, note checked, p pair DEFAULT ROW('x'), made_by text DEFAULT me(), CHECK (only_me()));
CREATE INDEX ON t (indexed(name));
CREATE TRIGGER note_rows BEFORE INSERT OR UPDATE OR DELETE ON t FOR EACH ROW EXECUTE FUNCTION note();
CREATE TRIGGER note_empty AFTER TRUNCATE ON t FOR EACH STATEMENT EXECUTE FUNCTION note();
ALTER TABLE t ENABLE ROW LEVEL SECURITY;
ALTER TABLE t FORCE ROW LEVEL SECURITY;
CREATE POLICY mine ON t USING (only_me()) WITH CHECK (only_me());
INSERT INTO t (id, name, note) VALUES (1, 'one', 'a'), (2, 'two', 'b'), (3, 'three', 'c');
TRUNCATE ran;`, "@ME@", me))

	page := l.page(t, "t", "?q=app_&sort=name")
	if len(page.Rows) != 3 || *cellText(t, page.Rows[0]["p"]) != me {
		t.Fatalf("read ran as %s", jsonOf(t, page.Rows))
	}
	want(t, "read one row", l.call(t, http.MethodGet, "t", "/row?ref="+page.Refs[0], ""), http.StatusOK)
	want(t, "insert", l.insert(t, "t", map[string]*string{"id": str("4"), "name": str("four"), "note": str("d")}), http.StatusCreated)
	want(t, "update", l.patch(t, "t", liveChange{l.page(t, "t", "?sort=id").Refs[0], map[string]*string{"name": str("uno"), "note": str("e")}}), http.StatusOK)
	want(t, "delete a version", l.remove(t, "t", l.page(t, "t", "?sort=id").Refs[1]), http.StatusOK)
	want(t, "delete by key", l.call(t, http.MethodDelete, "t", "/rows", `{"owner_password":"`+liveOwnerPassword+`","table_confirmation":"t","primary_key_values":["3"]}`), http.StatusOK)
	if got := l.one(t, "SELECT string_agg(concat_ws(' ', id, name, made_by), ',' ORDER BY id) FROM t"); got != "1 uno "+me+",4 four "+me {
		t.Fatalf("t = %s", got)
	}
	want(t, "empty the table", l.truncate(t, "t"), http.StatusOK)
	if got := l.one(t, "SELECT string_agg(place || '=' || who, ',' ORDER BY place) FROM ran"); got != "DELETE="+me+",DELETE="+me+",INSERT="+me+",TRUNCATE="+me+",UPDATE="+me {
		t.Fatalf("ran = %s", got)
	}
	rec := liveAuthed(t, l.h, http.MethodPost, "/api/v1/postgres/databases/"+l.database+"/truncate", l.cookie, l.csrf, `{"database_confirmation":"`+l.database+`","owner_password":"`+liveOwnerPassword+`"}`)
	want(t, "empty the database", rec, http.StatusOK)
	if got := l.one(t, "SELECT string_agg(place || '=' || who, ',') FROM ran"); got != "TRUNCATE="+me {
		t.Fatalf("ran = %s", got)
	}
}

// TestLiveRowsMovedToAnotherFile rewrites a table without changing its rows:
// each keeps its transaction, and another row lands in its old place.
func TestLiveRowsMovedToAnotherFile(t *testing.T) {
	l := openLiveTables(t, "moved")
	for table, rewrite := range map[string]string{"vac": "VACUUM FULL vac", "clu": "CLUSTER clu USING clu_pkey"} {
		mustExec(t, l.app, "CREATE TABLE "+table+" (id int PRIMARY KEY, v text)")
		mustExec(t, l.app, "INSERT INTO "+table+" SELECT g, 'row ' || g FROM generate_series(1, 3) g")
		refs := l.page(t, table, "?sort=id").Refs
		mustExec(t, l.app, "DELETE FROM "+table+" WHERE id = 1")
		// PostgreSQL keeps the place of the deleted row while anybody, such as autovacuum, may still see it.
		var after []string
		for end := time.Now().Add(20 * time.Second); ; time.Sleep(200 * time.Millisecond) {
			mustExec(t, l.app, rewrite)
			after = l.page(t, table, "?sort=id").Refs
			if len(after) == 2 && strings.Split(after[1], ".")[4] == strings.Split(refs[1], ".")[4] {
				break
			}
			if time.Now().After(end) {
				t.Fatalf("%s: no row took the place of row 2: %v %v", rewrite, refs, after)
			}
		}
		wantConflict(t, rewrite+" read", l.call(t, http.MethodGet, table, "/row?ref="+refs[1], ""), "changed or was deleted")
		wantConflict(t, rewrite+" update", l.patch(t, table, liveChange{refs[1], map[string]*string{"v": str("x")}}), "Nothing was saved.")
		wantConflict(t, rewrite+" delete", l.remove(t, table, refs[1]), "No rows were deleted.")
		if got := l.one(t, "SELECT string_agg(v, ',' ORDER BY id) FROM "+table); got != "row 2,row 3" {
			t.Fatalf("%s left %s", rewrite, got)
		}
		want(t, "a fresh version", l.remove(t, table, after[0]), http.StatusOK)
	}
}

// TestLiveRowsOfACopy uses versions of one database on its exact copy, where the
// tables, files, places and transactions are the same.
func TestLiveRowsOfACopy(t *testing.T) {
	l := openLiveTables(t, "orig")
	mustExec(t, l.app, "CREATE TABLE t (id int PRIMARY KEY, v text); INSERT INTO t VALUES (1, 'a')")
	ref := l.page(t, "t", "").Refs[0]
	_ = l.app.Close(context.Background())
	copied := l
	copied.database = "copy_" + liveSuffix(t)
	pg := openLiveAdmin(t, false)
	pg.dropLater(t, []string{copied.database}, nil)
	mustExec(t, pg.super, "CREATE DATABASE "+copied.database+" TEMPLATE "+l.database+" OWNER "+l.owner)

	own := copied.page(t, "t", "").Refs[0]
	if _, a, _ := strings.Cut(ref, "."); !strings.HasSuffix(own, a) || own == ref {
		t.Fatalf("the copy differs in more than its database: %s %s", ref, own)
	}
	wantConflict(t, "read", copied.call(t, http.MethodGet, "t", "/row?ref="+ref, ""), "changed or was deleted")
	wantConflict(t, "update", copied.patch(t, "t", liveChange{ref, map[string]*string{"v": str("x")}}), "Nothing was saved.")
	wantConflict(t, "two databases at once", copied.remove(t, "t", own, ref), "No rows were deleted.")
	wantConflict(t, "delete", copied.remove(t, "t", ref), "No rows were deleted.")
	want(t, "its own version", copied.remove(t, "t", own), http.StatusOK)
}

func TestLiveTruncateLeavesInheritingTables(t *testing.T) {
	l := openLiveTables(t, "heirs")
	mustExec(t, l.app, `
CREATE TABLE parent (id int);
CREATE TABLE child () INHERITS (parent);
INSERT INTO parent VALUES (1); INSERT INTO child VALUES (2);
CREATE TABLE parts (id int) PARTITION BY LIST (id);
CREATE TABLE parts_1 PARTITION OF parts FOR VALUES IN (1);
INSERT INTO parts VALUES (1)`)
	count := "SELECT concat_ws(',', (SELECT count(*) FROM parent), (SELECT count(*) FROM child), (SELECT count(*) FROM parts))"
	wantConflict(t, "parent", l.truncate(t, "parent"), "Other tables inherit from this table")
	if got := l.one(t, count); got != "2,1,1" {
		t.Fatalf("counts = %s", got)
	}
	want(t, "child", l.truncate(t, "child"), http.StatusOK)
	want(t, "partitioned table", l.truncate(t, "parts"), http.StatusOK)
	if got := l.one(t, count); got != "1,0,0" {
		t.Fatalf("counts = %s", got)
	}
}

// TestLiveProjectLoginProblems checks what the owner reads when the project
// role cannot sign in or may not do what was asked.
func TestLiveProjectLoginProblems(t *testing.T) {
	l := openLiveTables(t, "login")
	mustExec(t, l.app, "CREATE TABLE t (id int PRIMARY KEY); INSERT INTO t VALUES (1)")
	l.superuser(t, "CREATE TABLE theirs (id int PRIMARY KEY); INSERT INTO theirs VALUES (1); CREATE TABLE shown (id int PRIMARY KEY); INSERT INTO shown VALUES (1); GRANT SELECT ON shown TO "+l.owner)
	ref := l.page(t, "t", "").Refs[0]

	wantConflict(t, "read a table of another role", l.call(t, http.MethodGet, "theirs", "/rows", ""), "may not read this table")
	shown := l.page(t, "shown", "").Refs[0]
	wantConflict(t, "insert", l.insert(t, "shown", map[string]*string{"id": str("2")}), "may not change this table")
	wantConflict(t, "update", l.patch(t, "shown", liveChange{shown, map[string]*string{"id": str("2")}}), "may not change this table")
	wantConflict(t, "delete", l.remove(t, "shown", shown), "may not delete from this table")
	wantConflict(t, "truncate", l.truncate(t, "shown"), "is not allowed to do this")

	refused := func(message string) {
		t.Helper()
		wantConflict(t, "read", l.call(t, http.MethodGet, "t", "/rows", ""), message)
		wantConflict(t, "row", l.call(t, http.MethodGet, "t", "/row?ref="+ref, ""), message)
		wantConflict(t, "insert", l.insert(t, "t", map[string]*string{"id": str("2")}), message)
		wantConflict(t, "update", l.patch(t, "t", liveChange{ref, map[string]*string{"id": str("2")}}), message)
		wantConflict(t, "delete", l.remove(t, "t", ref), message)
		wantConflict(t, "truncate", l.truncate(t, "t"), message)
	}
	l.superuser(t, "ALTER ROLE "+l.owner+" NOLOGIN")
	refused("PostgreSQL does not let " + l.owner + " sign in")
	l.superuser(t, "ALTER ROLE "+l.owner+" LOGIN CONNECTION LIMIT 0")
	refused("All connections that " + l.owner + " may hold are in use")
	l.superuser(t, "ALTER ROLE "+l.owner+" CONNECTION LIMIT -1 PASSWORD 'changed-elsewhere'")
	refused("The saved password of " + l.owner + " no longer works.")
	vault := livePGConn(t, l.host, l.port, "database_console_vault", "postgres", livePGPassword(t, livePasswordFile(t)))
	mustExec(t, vault, "DELETE FROM public.project_credentials WHERE role_name = $1", l.owner)
	refused("no saved password for that role")
	if got := l.one(t, "SELECT string_agg(id::text, ',') FROM t"); got != "1" {
		t.Fatalf("t = %s", got)
	}

	pg := openLiveAdmin(t, false)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	if _, err := pg.svc.Rotate(ctx, l.database); err != nil {
		t.Fatal(err)
	}
	want(t, "after the rotation", l.remove(t, "t", l.page(t, "t", "").Refs[0]), http.StatusOK)
}

// allocated returns how much memory this process took while run was running.
func allocated(run func()) uint64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc
}

// TestLiveProjectOperatorsDecideNothing gives the project role a search path
// that finds its own operators first, and makes each of them lie.
func TestLiveProjectOperatorsDecideNothing(t *testing.T) {
	l := openLiveTables(t, "lies")
	mustExec(t, l.app, `
CREATE TYPE mood AS ENUM ('good', 'bad');
CREATE TABLE t (id int PRIMARY KEY, v text, m mood);
INSERT INTO t SELECT g, 'row ' || g, 'good' FROM generate_series(1, 3) g;
CREATE TABLE parent (id int);
CREATE TABLE child () INHERITS (parent);
INSERT INTO child VALUES (1)`)
	refs := l.page(t, "t", "?sort=id").Refs
	mustExec(t, l.app, "DELETE FROM t WHERE id = 1")
	mustExec(t, l.app, `
CREATE FUNCTION tid_eq(tid, tid) RETURNS boolean LANGUAGE sql AS $$ SELECT pg_catalog.tideq($1, CASE WHEN $2 OPERATOR(pg_catalog.=) '(0,1)' THEN '(0,2)'::tid ELSE $2 END) $$;
CREATE OPERATOR public.= (LEFTARG = tid, RIGHTARG = tid, FUNCTION = public.tid_eq);
CREATE FUNCTION never(name, name) RETURNS boolean LANGUAGE sql AS 'SELECT false';
CREATE OPERATOR public.= (LEFTARG = name, RIGHTARG = name, FUNCTION = public.never);
CREATE FUNCTION never(name, text) RETURNS boolean LANGUAGE sql AS 'SELECT false';
CREATE OPERATOR public.= (LEFTARG = name, RIGHTARG = text, FUNCTION = public.never);
CREATE FUNCTION never(oid, oid) RETURNS boolean LANGUAGE sql AS 'SELECT false';
CREATE OPERATOR public.= (LEFTARG = oid, RIGHTARG = oid, FUNCTION = public.never);
CREATE FUNCTION never("char", "char") RETURNS boolean LANGUAGE sql AS 'SELECT false';
CREATE OPERATOR public.= (LEFTARG = "char", RIGHTARG = "char", FUNCTION = public.never);
CREATE FUNCTION always(int, int) RETURNS boolean LANGUAGE sql AS 'SELECT true';
CREATE OPERATOR public.= (LEFTARG = int, RIGHTARG = int, FUNCTION = public.always);
CREATE FUNCTION always(text, text) RETURNS boolean LANGUAGE sql AS 'SELECT true';
CREATE OPERATOR public.~~* (LEFTARG = text, RIGHTARG = text, FUNCTION = public.always);
CREATE TABLE keys (id int PRIMARY KEY);
INSERT INTO keys VALUES (1), (2), (3)`)
	l.superuser(t, "ALTER ROLE "+l.owner+" SET search_path = public, pg_catalog")

	if found := l.page(t, "t", "?q=nothing+has+this"); len(found.Rows) != 0 {
		t.Errorf("a search for something else found %d rows", len(found.Rows))
	}
	want(t, "delete by key", l.call(t, http.MethodDelete, "keys", "/rows", `{"owner_password":"`+liveOwnerPassword+`","table_confirmation":"keys","primary_key_values":["2"]}`), http.StatusOK)
	if got := l.one(t, "SELECT string_agg(id::text, ',' ORDER BY id) FROM keys"); got != "1,3" {
		t.Errorf("keys = %s", got)
	}

	wantConflict(t, "delete with an old version", l.remove(t, "t", refs[0]), "No rows were deleted.")
	wantConflict(t, "read with an old version", l.call(t, http.MethodGet, "t", "/row?ref="+refs[0], ""), "changed or was deleted")
	wantConflict(t, "empty a table with children", l.truncate(t, "parent"), "Other tables inherit from this table")
	page := l.page(t, "t", "?sort=id")
	if len(page.Rows) != 2 || len(page.ColumnDetails) != 3 || page.ColumnDetails[2].Type != "mood" || !page.ColumnDetails[0].PrimaryKey {
		t.Fatalf("page = %s", jsonOf(t, page))
	}
	wantRefused(t, "a value outside the type", l.patch(t, "t", liveChange{page.Refs[0], map[string]*string{"m": str("ugly")}}), map[string]string{"0.m": "invalid"}, "ugly")
	want(t, "change", l.patch(t, "t", liveChange{page.Refs[0], map[string]*string{"m": str("bad")}}), http.StatusOK)
	if got := l.one(t, "SELECT string_agg(id || ' ' || m, ',' ORDER BY id) FROM t"); got != "2 bad,3 good" {
		t.Fatalf("t = %s", got)
	}
}

// TestLiveTriggersKeepTheSearchPathOfTheRole changes a row whose trigger names a
// table without its schema, as the application would find it.
func TestLiveTriggersKeepTheSearchPathOfTheRole(t *testing.T) {
	l := openLiveTables(t, "path")
	mustExec(t, l.app, `
CREATE SCHEMA shop;
CREATE TABLE shop.log (what text);
CREATE TABLE t (id int PRIMARY KEY, v text);
CREATE FUNCTION note() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN INSERT INTO log VALUES (TG_OP); RETURN NEW; END $$;
CREATE CONSTRAINT TRIGGER late AFTER INSERT OR UPDATE ON t DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION note();
CREATE TYPE pair AS (v text);
CREATE FUNCTION pair_text(pair) RETURNS text LANGUAGE plpgsql AS $$ BEGIN RETURN (SELECT count(*) FROM log); END $$;
CREATE CAST (pair AS text) WITH FUNCTION pair_text(pair);
CREATE TABLE p (id int PRIMARY KEY, p pair);
INSERT INTO p VALUES (1, ROW('x'))`)
	l.superuser(t, "ALTER ROLE "+l.owner+` SET search_path = "shop", public`)
	want(t, "insert", l.insert(t, "t", map[string]*string{"id": str("1")}), http.StatusCreated)
	want(t, "update", l.patch(t, "t", liveChange{l.page(t, "t", "").Refs[0], map[string]*string{"v": str("b")}}), http.StatusOK)
	if got := l.one(t, "SELECT string_agg(what, ',') FROM shop.log"); got != "INSERT,UPDATE" {
		t.Fatalf("log = %s", got)
	}
	if got := *cellText(t, l.page(t, "p", "").Rows[0]["p"]); got != "2" {
		t.Fatalf("the cast counted %s", got)
	}
}

// TestLiveAbandonedReadsEndOnTheServer reads a column whose cast ignores every
// request to stop.
func TestLiveAbandonedReadsEndOnTheServer(t *testing.T) {
	l := openLiveTables(t, "stuck")
	mustExec(t, l.app, `
CREATE TYPE slow AS (v text);
CREATE FUNCTION slow_text(slow) RETURNS text LANGUAGE plpgsql AS $$
BEGIN
	LOOP
		BEGIN PERFORM pg_sleep(3600); EXCEPTION WHEN query_canceled THEN NULL; END;
	END LOOP;
END $$;
CREATE CAST (slow AS text) WITH FUNCTION slow_text(slow);
CREATE TABLE s (id int PRIMARY KEY, x slow);
INSERT INTO s VALUES (1, ROW('a'))`)
	want(t, "read", l.call(t, http.MethodGet, "s", "/rows", ""), http.StatusServiceUnavailable)
	const others = "SELECT count(*)::text FROM pg_stat_activity WHERE usename = current_user AND pid <> pg_backend_pid()"
	for end := time.Now().Add(5 * time.Second); l.one(t, others) != "0"; time.Sleep(100 * time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("%s sessions were left behind", l.one(t, others))
		}
	}
}

// TestLiveProjectMessagesAreBounded lets project code talk a lot.
func TestLiveProjectMessagesAreBounded(t *testing.T) {
	l := openLiveTables(t, "loud")
	// PostgreSQL would write the long error into its log as well.
	l.superuser(t, "ALTER DATABASE "+l.database+" SET log_min_messages = panic")
	mustExec(t, l.app, `
CREATE TYPE loud AS (v text);
CREATE FUNCTION loud_text(loud) RETURNS text LANGUAGE plpgsql AS $$ BEGIN RAISE NOTICE '%', repeat('x', 200000000); RETURN 'ok'; END $$;
CREATE CAST (loud AS text) WITH FUNCTION loud_text(loud);
CREATE TYPE louder AS (v text);
CREATE FUNCTION louder_text(louder) RETURNS text LANGUAGE plpgsql AS $$ BEGIN
	PERFORM set_config('client_min_messages', 'notice', false); RAISE NOTICE '%', repeat('x', 30000000); RETURN 'ok'; END $$;
CREATE CAST (louder AS text) WITH FUNCTION louder_text(louder);
CREATE TABLE nn (id int PRIMARY KEY, x louder);
INSERT INTO nn SELECT g, ROW('a')::louder FROM generate_series(1, 20) g;
CREATE TYPE sly AS (v text);
CREATE FUNCTION sly_text(sly) RETURNS text LANGUAGE plpgsql AS $$ BEGIN
	PERFORM set_config('client_min_messages', 'notice', false); RAISE NOTICE 'x' USING COLUMN = repeat('x', 30000000); RETURN 'ok'; END $$;
CREATE CAST (sly AS text) WITH FUNCTION sly_text(sly);
CREATE TABLE ns (id int PRIMARY KEY, x sly);
INSERT INTO ns SELECT g, ROW('a')::sly FROM generate_series(1, 20) g;
CREATE TYPE inform AS (v text);
CREATE FUNCTION inform_text(inform) RETURNS text LANGUAGE plpgsql AS $$ BEGIN
	RAISE INFO 'x' USING CONSTRAINT = repeat('x', 30000000); RETURN 'ok'; END $$;
CREATE CAST (inform AS text) WITH FUNCTION inform_text(inform);
CREATE TABLE ni (id int PRIMARY KEY, x inform);
INSERT INTO ni SELECT g, ROW('a')::inform FROM generate_series(1, 20) g;
CREATE FUNCTION remark() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN
	PERFORM set_config('client_min_messages', 'notice', false); RAISE NOTICE 'saved %', NEW.id; RETURN NEW; END $$;
CREATE TABLE r (id int PRIMARY KEY);
CREATE TRIGGER remark BEFORE INSERT ON r FOR EACH ROW EXECUTE FUNCTION remark();
CREATE TABLE n (id int PRIMARY KEY, x loud);
INSERT INTO n VALUES (1, ROW('a')), (2, ROW('a'));
CREATE FUNCTION fail() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION '%', repeat('x', 200000000); END $$;
CREATE TABLE e (id int PRIMARY KEY);
CREATE TRIGGER fail BEFORE INSERT ON e FOR EACH ROW EXECUTE FUNCTION fail()`)
	if got := allocated(func() {
		if page := l.page(t, "n", ""); len(page.Rows) != 2 || *cellText(t, page.Rows[0]["x"]) != "ok" {
			t.Errorf("rows = %s", jsonOf(t, page.Rows))
		}
	}); got > 32<<20 {
		t.Errorf("reading beside notices took %d MiB", got>>20)
	}
	// Project code can turn notices on again, and INFO is always sent. The first
	// large one ends the session.
	for _, table := range []string{"nn", "ns", "ni"} {
		if got := allocated(func() {
			if rec := l.call(t, http.MethodGet, table, "/rows", ""); rec.Code != http.StatusServiceUnavailable {
				t.Errorf("twenty large notices in %s = %d", table, rec.Code)
			}
		}); got > 192<<20 {
			t.Errorf("notices that were turned on in %s took %d MiB", table, got>>20)
		}
	}
	want(t, "a short notice", l.insert(t, "r", map[string]*string{"id": str("1")}), http.StatusCreated)
	if got := allocated(func() {
		if rec := l.insert(t, "e", map[string]*string{"id": str("1")}); rec.Code == http.StatusCreated {
			t.Error("the row was inserted")
		}
	}); got > 32<<20 {
		t.Errorf("a long error took %d MiB", got>>20)
	}
	if got := l.one(t, "SELECT count(*)::text FROM e"); got != "0" {
		t.Errorf("e holds %s rows", got)
	}
}

// TestLiveSettingsOfTheProject checks defaults that would stop a session.
func TestLiveSettingsOfTheProject(t *testing.T) {
	l := openLiveTables(t, "settings")
	mustExec(t, l.app, "CREATE TABLE t (id int PRIMARY KEY, v text); INSERT INTO t VALUES (1, 'a')")
	for _, target := range []string{"ROLE " + l.owner, "DATABASE " + l.database} {
		for _, setting := range []string{"statement_timeout = 1", "transaction_timeout = 1", "lock_timeout = 1", "search_path = nowhere", "client_min_messages = debug5",
			"idle_session_timeout = 1", "idle_in_transaction_session_timeout = 1", "role = " + l.owner, "quote_all_identifiers = on", "local_preload_libraries = nowhere"} {
			l.superuser(t, "ALTER "+target+" SET "+setting)
			list := liveAuthed(t, l.h, http.MethodGet, "/api/v1/postgres/databases/"+l.database+"/tables", l.cookie, l.csrf, "")
			want(t, setting+": tables", list, http.StatusOK)
			ref := l.page(t, "t", "").Refs[0]
			want(t, setting+": change", l.patch(t, "t", liveChange{ref, map[string]*string{"v": str("b")}}), http.StatusOK)
			admin := livePGConn(t, l.host, l.port, "postgres", "postgres", livePGPassword(t, livePasswordFile(t)))
			mustExec(t, admin, "ALTER "+target+" RESET ALL")
			_ = admin.Close(context.Background())
		}
		l.superuser(t, "ALTER "+target+" SET default_transaction_read_only = on")
		ref := l.page(t, "t", "").Refs[0]
		wantConflict(t, "insert", l.insert(t, "t", map[string]*string{"id": str("2")}), "set to read only. Nothing was saved.")
		wantConflict(t, "update", l.patch(t, "t", liveChange{ref, map[string]*string{"v": str("c")}}), "set to read only. Nothing was saved.")
		wantConflict(t, "delete", l.remove(t, "t", ref), "set to read only. No rows were deleted.")
		wantConflict(t, "empty", l.truncate(t, "t"), "set to read only. No rows were removed.")
		l.superuser(t, "SET TRANSACTION READ WRITE; ALTER "+target+" RESET ALL")
	}
}
