package integration

import (
	"context"
	"net/http"
	"net/http/httptest"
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
		mustExec(t, l.app, rewrite)
		after := l.page(t, table, "?sort=id").Refs
		if len(after) != 2 || strings.Split(after[1], ".")[4] != strings.Split(refs[1], ".")[4] {
			t.Fatalf("%s: no row took the place of row 2: %v %v", rewrite, refs, after)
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
	refused("connections for this role are in use")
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
