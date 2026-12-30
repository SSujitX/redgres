package backupops

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
)

// What others do while the job works, and what does not answer it.

// when lets something happen as soon as a word is in the journal. The job waits
// meanwhile. The answer ends that and says whether it came to it.
func (h *liveHost) when(word string, do func()) (happened func() bool) {
	return once(func() bool {
		raw, _ := os.ReadFile(journalFile)
		return bytes.Contains(raw, []byte(`"`+word+`":`))
	}, do)
}

// once is when for any moment.
func once(now func() bool, do func()) (happened func() bool) {
	was, yes := done, false
	done = func() {
		if was(); !yes && now() {
			yes = true
			do()
		}
	}
	return func() bool { done = was; return yes }
}

// inTheMiddle is when for the time in which pg_restore works with an option. It stands
// still meanwhile, with its session open.
func (h *liveHost) inTheMiddle(option string, do func()) (happened func() bool) {
	stop, over := make(chan struct{}), make(chan bool, 1)
	// It is there for some hundredths of a second, which is not enough to look at all programs of
	// a server.
	old := map[string]bool{}
	running := func() (paths []string) {
		all, _ := os.ReadDir("/proc")
		for _, entry := range all {
			if name := entry.Name(); name[0] >= '1' && name[0] <= '9' && !old[name] {
				paths = append(paths, "/proc/"+name)
			}
		}
		return paths
	}
	for _, path := range running() {
		old[filepath.Base(path)] = true
	}
	go func() {
		yes := false
		defer func() { over <- yes }()
		for !yes {
			select {
			case <-stop:
				return
			case <-time.After(time.Millisecond):
			}
			for _, path := range running() {
				if raw, _ := os.ReadFile(path + "/comm"); yes || string(raw) != "pg_restore\n" {
					continue
				}
				if raw, _ := os.ReadFile(path + "/cmdline"); !bytes.Contains(raw, []byte("\x00"+option+"\x00")) {
					continue
				}
				pid, err := strconv.Atoi(filepath.Base(path))
				if err != nil {
					continue
				}
				// A small database is through in a moment, so it gets no more than one at a time.
				for syscall.Kill(pid, syscall.SIGSTOP) == nil {
					yes = h.hasSession(do)
					_ = syscall.Kill(pid, syscall.SIGCONT)
					if yes {
						break
					}
					time.Sleep(time.Millisecond)
				}
			}
		}
	}()
	return func() bool { close(stop); return <-over }
}

func (h *liveHost) hasSession(do func()) bool {
	if n, err := psqlQuiet(h.postgres, "postgres", `SELECT count(*) FROM pg_stat_activity WHERE usename ~ '^redgres_restore_'`); err != nil || strings.TrimSpace(n) == "0" {
		return false
	}
	do()
	return true
}

// doWhile is do, and something happens in the middle of it.
func (h *liveHost) doWhile(req backupwork.Request, word string, do func()) backupwork.RestoreRun {
	h.t.Helper()
	happened := h.when(word, do)
	run := h.run(req)
	if !happened() {
		h.t.Fatalf("the journal never had %q", word)
	}
	return run
}

// deleted makes the shop with one table, saves it, and removes it with its role.
func (h *liveHost) deleted() (id string) {
	h.t.Helper()
	h.project("shop", "app_shop", "shop-pass")
	h.app1("shop", `CREATE TABLE t AS SELECT 7 AS i`)
	id = h.backup(true)
	h.dropShop()
	return id
}

func (h *liveHost) dropShop() {
	h.t.Helper()
	h.sql("postgres", `DROP DATABASE IF EXISTS shop WITH (FORCE); DROP ROLE IF EXISTS app_shop`)
	h.sql(vaultDatabase, `DELETE FROM public.project_credentials WHERE role_name = 'app_shop'`)
}

func (h *liveHost) role(name string) string {
	h.t.Helper()
	return h.sql("postgres", `SELECT rolcanlogin, shobj_description(oid, 'pg_authid') FROM pg_roles WHERE rolname = `+literal(name)) + "|" +
		h.sql(vaultDatabase, `SELECT count(*) FROM public.project_credentials WHERE role_name = `+literal(name))
}

func TestLiveRestoreThatFailsLeavesNoRole(t *testing.T) {
	h := liveRestore(t)
	good := h.deleted()
	id := h.copyOf(good)
	h.edit(id, "shop", func(in *backupwork.Inventory, d *backupwork.Database) { d.Tables["public.t"] = 2 })
	crm := h.backup(true)

	t.Run("its application is waiting for it", func(t *testing.T) {
		h := h.in(t)
		for backup, failed := range map[string]string{id: backupwork.FailedRows, good: ""} {
			wantRun(t, h.doWhile(restoreOf(backup, "shop", backupwork.Back), "made", func() {
				if there := h.role("app_shop"); there != "f|redgres restore "+h.lastRun().ID+"|1" {
					t.Errorf("the role is %q", there)
				}
				if out, err := h.as("app_shop", "shop-pass", "postgres", "5432", `SELECT lo_create(0)`); err == nil {
					t.Errorf("it signed in before its database was there, and left %s", out)
				}
			}), failed)
			h.nothingLeft()
			want := "|0"
			if failed == "" {
				want = "t|redgres create 1|1"
				if out := h.app1("shop", `SELECT i FROM t`); out != "7" {
					t.Errorf("the application sees %q", out)
				}
			}
			if there := h.role("app_shop"); there != want {
				t.Errorf("the role is %q, want %q", there, want)
			}
			h.dropShop()
		}
	})
	t.Run("somebody made things for it", func(t *testing.T) {
		h := h.in(t)
		wantRun(t, h.doWhile(restoreOf(id, "shop", backupwork.Back), "made", func() {
			h.sql("postgres", `GRANT CONNECT ON DATABASE crm TO app_shop; SET ROLE app_shop; SELECT lo_create(4711)`)
			h.sql("crm", `CREATE SCHEMA of_shop AUTHORIZATION app_shop`)
		}), backupwork.FailedRows)
		h.nothingLeft()
		if there := h.role("app_shop") + h.sql("crm", `SELECT count(*) FROM pg_namespace WHERE nspname = 'of_shop'`); there != "|00" {
			t.Errorf("left over %q", there)
		}
	})
	t.Run("somebody gave it a database", func(t *testing.T) {
		h := h.in(t)
		wantRun(t, h.doWhile(restoreOf(id, "shop", backupwork.Back), "made", func() {
			h.sql("postgres", `CREATE DATABASE other OWNER app_shop`)
		}), backupwork.FailedRows)
		h.nothingLeft()
		if there := h.role("app_shop"); there != "t|redgres create 1|1" {
			t.Errorf("the role is %q", there)
		}
		h.app1("other", `SELECT 1`)
		h.sql("postgres", `DROP DATABASE other`)
		h.dropShop()
	})
	t.Run("the role is another one by now", func(t *testing.T) {
		h := h.in(t)
		wantRun(t, h.doWhile(restoreOf(id, "shop", backupwork.Back), "made", func() {
			h.sql("postgres", `COMMENT ON ROLE app_shop IS 'mine'`)
		}), backupwork.FailedRows)
		h.nothingLeft()
		if there := h.role("app_shop"); there != "f|mine|1" {
			t.Errorf("the role is %q", there)
		}
		h.dropShop()
	})
	t.Run("something of others depends on it", func(t *testing.T) {
		h := h.in(t)
		wantRun(t, h.doWhile(restoreOf(id, "shop", backupwork.Back), "made", func() {
			h.sql("postgres", `CREATE TABLE theirs (i int); ALTER TABLE theirs OWNER TO app_shop; CREATE VIEW mine AS SELECT * FROM theirs`)
		}), backupwork.FailedRows)
		// Others do not wait for that, and this one is not used for a project.
		wantRun(t, h.run(restoreOf(crm, "crm", backupwork.Beside)), "")
		wantRun(t, h.run(restoreOf(good, "shop", backupwork.Back)), backupwork.FailedInternal)
		if there := h.role("app_shop"); !strings.HasPrefix(there, "f|"+roleMark) {
			t.Errorf("the role is %q", there)
		}
		h.sql("postgres", `DROP VIEW mine`)
		wantRun(t, h.do(restoreOf(good, "shop", backupwork.Back)), "")
		if there := h.role("app_shop"); there != "t|redgres create 1|1" {
			t.Errorf("the role is %q", there)
		}
	})
}

func TestLiveRestoreWhileThingsChange(t *testing.T) {
	h := liveRestore(t)
	h.project("shop", "app_shop", "shop-pass")
	h.app1("shop", `CREATE TABLE t AS SELECT 'backup' AS v; GRANT CONNECT ON DATABASE shop TO shop_readonly`)
	id := h.backup(true)
	h.app1("shop", `UPDATE t SET v = 'live'`)
	replace := func() backupwork.Request { return restoreOf(id, "shop", backupwork.Replace) }
	last := func() string { k := h.kept(); return k[len(k)-1].ID }
	// The copy is good and stays, and the application notices nothing.
	beside := func(t *testing.T) {
		t.Helper()
		h.nothingLeft()
		run := h.lastRun()
		if k := h.kept(); len(k) != 1 || k[0].State != backupwork.Copy || k[0].Name != run.Name || h.sql(run.Name, `SELECT v FROM t`) != "backup" {
			t.Errorf("kept %+v after %+v", k, run)
		}
		if v := h.sql("shop", `SELECT v FROM t`); v != "live" {
			t.Errorf("the application sees %q", v)
		}
		wantRun(t, h.do(request(backupwork.Forget, func(r *backupwork.Request) { r.Kept = last() })), "")
	}

	t.Run("a prepared transaction", func(t *testing.T) {
		h := h.in(t)
		run := h.doWhile(replace(), "moves", func() { h.app1("shop", `BEGIN; CREATE TABLE half (i int); PREPARE TRANSACTION 'half'`) })
		wantRun(t, run, backupwork.FailedPrepared)
		if run.Detail != "shop" {
			t.Errorf("it names %q", run.Detail)
		}
		h.app1("shop", `ROLLBACK PREPARED 'half'`)
		beside(t)
	})
	t.Run("another owner", func(t *testing.T) {
		h := h.in(t)
		wantRun(t, h.doWhile(replace(), "made", func() { h.sql("postgres", `ALTER DATABASE shop OWNER TO app_crm`) }), backupwork.FailedInUse)
		h.sql("postgres", `ALTER DATABASE shop OWNER TO app_shop`)
		beside(t)
	})
	t.Run("another name", func(t *testing.T) {
		h := h.in(t)
		wantRun(t, h.doWhile(replace(), "made", func() {
			h.sql("postgres", `ALTER DATABASE shop RENAME TO shop_mine; CREATE DATABASE shop OWNER app_shop`)
		}), backupwork.FailedInUse)
		h.sql("postgres", `DROP DATABASE shop; ALTER DATABASE shop_mine RENAME TO shop`)
		beside(t)
	})
	t.Run("a role with a right on it goes", func(t *testing.T) {
		h := h.in(t)
		wantRun(t, h.doWhile(replace(), "moves", func() { h.sql("postgres", `DROP OWNED BY shop_readonly; DROP ROLE shop_readonly`) }), backupwork.FailedInUse)
		h.sql("postgres", `CREATE ROLE shop_readonly LOGIN; GRANT shop_readonly TO redgres_admin; GRANT CONNECT ON DATABASE shop TO shop_readonly`)
		beside(t)
	})
	t.Run("a right is taken away", func(t *testing.T) {
		h := h.in(t)
		var properties string
		wantRun(t, h.doWhile(replace(), "made", func() {
			h.app1("shop", `REVOKE CONNECT ON DATABASE shop FROM shop_readonly; GRANT CONNECT ON DATABASE shop TO shop_reporting; ALTER DATABASE shop SET work_mem = '99MB'; COMMENT ON DATABASE shop IS 'new';
				ALTER DATABASE shop IS_TEMPLATE true; ALTER DATABASE shop CONNECTION LIMIT 33`)
			properties = h.properties("shop")
		}), "")
		h.nothingLeft()
		same(t, "properties", h.properties("shop"), properties)
		if v := h.sql("shop", `SELECT v FROM t`); v != "backup" {
			t.Errorf("the application sees %q", v)
		}
	})
	t.Run("a role that had a right on the one from before is gone", func(t *testing.T) {
		h := h.in(t)
		h.sql("postgres", `DROP OWNED BY shop_reporting; DROP ROLE shop_reporting`)
		run := h.do(request(backupwork.Exchange, func(r *backupwork.Request) { r.Kept = last() }))
		wantRun(t, run, "")
		if want := []backupwork.Left{{Kind: "ACL", Name: "DATABASE for shop_reporting"}}; !slices.Equal(run.LeftOut, want) || run.LeftCount != 1 {
			t.Errorf("left out %v", run.LeftOut)
		}
		if v := h.app1("shop", `SELECT v FROM t`); v != "live" {
			t.Errorf("the application sees %q", v)
		}
	})
}

// loginRetry asks as the job does, but does not count as one of its steps.
func (h *liveHost) loginRetry() string {
	h.t.Helper()
	was := done
	done = func() {}
	defer func() { done = was }()
	return strings.Join(h.console("SHOW CONFIG", "key", "server_login_retry", "value"), " ")
}

// paused lets something happen while PgBouncer holds the applications of the shop back.
// PgBouncer does not list a paused database that nobody uses, so this goes by the
// setting that the job changes right before the pause.
func (h *liveHost) paused(do func()) (happened func() bool) {
	was, next, yes := done, false, false
	done = func() {
		was()
		switch {
		case yes:
		case next:
			yes = true
			do()
		default:
			next = h.loginRetry() == "0"
		}
	}
	return func() bool { done = was; return yes }
}

func TestLiveRestoreNeverLeavesApplicationsWaiting(t *testing.T) {
	h := liveRestore(t)
	h.project("shop", "app_shop", "shop-pass")
	h.app1("shop", `CREATE TABLE t AS SELECT 'x' AS v`)
	id := h.backup(true)
	answered := func(wait time.Duration) bool {
		ctx, cancel := context.WithTimeout(context.Background(), wait)
		defer cancel()
		cmd := exec.CommandContext(ctx, "/usr/bin/psql", "-X", "-A", "-t", "-c", "SELECT v FROM t", "host=127.0.0.1 port=6432 user=app_shop dbname=shop sslmode=require")
		cmd.Env = append(os.Environ(), "PGPASSWORD=shop-pass")
		out, err := cmd.Output()
		return err == nil && string(out) == "x\n"
	}
	pooled := func(t *testing.T) {
		t.Helper()
		if !answered(10 * time.Second) {
			t.Error("the application gets no answer")
		}
	}
	signal := func(t *testing.T, args ...string) {
		t.Helper()
		if out, err := exec.Command(args[0], args[1:]...).CombinedOutput(); err != nil {
			t.Errorf("%v: %v %s", args, err, out)
		}
	}
	pooled(t)

	t.Run("a sign-in that fails meanwhile", func(t *testing.T) {
		h := h.in(t)
		usual := h.loginRetry()
		happened := h.paused(func() {
			if now := h.loginRetry(); now != "0" {
				t.Errorf("after one, PgBouncer lets everybody wait %q seconds", now)
			}
		})
		wantRun(t, h.do(restoreOf(id, "shop", backupwork.Replace)), "")
		if now := h.loginRetry(); !happened() || now != usual || now == "0" {
			t.Errorf("server_login_retry was %q and is %q", usual, now)
		}
		pooled(t)
	})
	t.Run("PostgreSQL does not answer", func(t *testing.T) {
		h := h.in(t)
		defer func(was time.Duration) { changeTime = was }(changeTime)
		changeTime = 4 * time.Second
		happened := h.paused(func() {
			pids := strings.Fields(h.sql("postgres", `SELECT pid FROM pg_stat_activity WHERE application_name = `+literal(sessionName)))
			signal(t, append([]string{"/bin/kill", "-STOP"}, pids...)...)
			time.AfterFunc(changeTime+2*time.Second, func() { signal(t, append([]string{"/bin/kill", "-CONT"}, pids...)...) })
		})
		run := h.run(restoreOf(id, "shop", backupwork.Replace))
		if !happened() || run.Failed == "" {
			t.Fatalf("the run says %+v", run)
		}
		h.nothingLeft()
		pooled(t)
	})
	t.Run("PgBouncer does not answer", func(t *testing.T) {
		h := h.in(t)
		defer func(was time.Duration) { openTime = was }(openTime)
		openTime = 2 * time.Second
		happened := h.paused(func() { signal(t, "/usr/bin/pkill", "-STOP", "-x", "pgbouncer") })
		req := restoreOf(id, "shop", backupwork.Replace)
		h.ask(req)
		j, err := h.job(slog.New(slog.NewTextHandler(testWriter{t}, nil)))
		if err != nil {
			t.Fatal(err)
		}
		err = j.serve(context.Background())
		signal(t, "/usr/bin/pkill", "-CONT", "-x", "pgbouncer")
		if !happened() || err == nil {
			t.Fatalf("the job says %v", err)
		}
		ended := func() {
			t.Helper()
			if run := h.lastRun(); run.ID != req.ID || run.EndedAt == nil || run.Failed != "" {
				t.Errorf("the run says %+v", run)
			}
		}
		ended()
		if answered(2 * time.Second) {
			t.Error("nobody had to wait, so this shows nothing")
		}
		if err := j.serve(context.Background()); err != nil {
			t.Fatal(err)
		}
		ended()
		h.nothingLeft()
		pooled(t)
	})
}
