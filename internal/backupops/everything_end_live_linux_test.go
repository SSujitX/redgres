package backupops

import (
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/database"
)

// What is said at the end of a restore of everything, and what can still be added then.

func (n *newServer) noFilesLeft() {
	n.t.Helper()
	if _, err := os.Lstat(backupwork.FilesDir); !errors.Is(err, fs.ErrNotExist) {
		n.t.Errorf("the unlocked files are still there: %v", err)
	}
}

// A key with an expiry time goes by itself. The server looks empty then, and even so the
// database that waited for its extension can be added.
func TestLiveNewServerAddsADatabaseWhenTheKeysAreGone(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	n.live.do("SET session 1 EX 3600")
	one, err := io.ReadAll(n.live.dumpTo(filepath.Join(t.TempDir(), "one")))
	noError(t, err)
	n.live.do("FLUSHALL")
	onlyOdd := func() {
		n.changeInventory(func(in *backupwork.Inventory) {
			in.Databases = slices.DeleteFunc(in.Databases, func(d backupwork.Database) bool { return d.Name != oddName })
			in.RedisData.Keys = 1
		})
		n.change(redisDumpName, func([]byte) []byte { return one })
	}
	onlyOdd()
	back := hidden(t, "pageinspect")
	whole := n.run(func(o *backupwork.Order) { o.Skip = []string{oddName} })
	wantRun(t, whole, "")
	if whole.Keys != 1 || n.live.do("GET session") != "1" || outcomeOf(whole, oddName) != "extension_missing pageinspect" {
		t.Fatalf("the run says %s", asText(whole))
	}
	back()

	n.live.do("PEXPIRE session 1")
	for until := time.Now().Add(10 * time.Second); n.live.do("DBSIZE") != "0"; time.Sleep(50 * time.Millisecond) {
		if time.Now().After(until) {
			t.Fatal("the key does not expire")
		}
	}
	if p := n.plan(); p.Restored || p.Refused != "" || !slices.Equal(plannedAs(p, oddName), []string{""}) {
		t.Errorf("everything could come once more, and the plan says %s", asText(p))
	}
	if p := n.planFor(true); !p.Restored || p.Refused != "" || !slices.Equal(plannedAs(p, oddName), []string{""}) {
		t.Errorf("for the database alone the plan says %s", asText(p))
	}
	added := n.run(func(o *backupwork.Order) { o.Only, o.Owner = []string{oddName}, nil })
	wantRun(t, added, "")
	if outcomeOf(added, oddName) != " " || len(added.Databases) != 1 {
		t.Fatalf("the run says %s", asText(added))
	}
	same(t, "content", n.content(oddName), n.old.Content[oddName])
	n.movedSays(whole, added, added.Databases)
	n.noFilesLeft()

	// Somebody deletes that as well. A single database can still be added, and everything
	// can come once more.
	n.sql("postgres", `DROP DATABASE `+ident(oddName))
	n.unlock()
	onlyOdd()
	if p := n.plan(); p.Restored || p.Refused != "" {
		t.Errorf("on an empty server the plan says %s", asText(p))
	}
	added = n.run(func(o *backupwork.Order) { o.Only, o.Owner = []string{oddName}, nil })
	wantRun(t, added, "")
	if outcomeOf(added, oddName) != " " {
		t.Fatalf("the second time the run says %s", asText(added))
	}
}

// The log and the account come last, when nothing is taken back any more. The end says so
// when one of them did not come along.
func TestLiveNewServerNamesAPartThatDidNotCome(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	without := func(t *testing.T, change func(*newServer), want ...backupwork.Outcome) *newServer {
		t.Helper()
		n := *n
		n.liveHost = n.liveHost.in(t)
		n.begin()
		change(&n)
		run := n.run(nil)
		wantRun(t, run, "")
		same(t, "what did not come", asText(run.Parts), asText(want))
		if len(run.Databases) != 3 || slices.ContainsFunc(run.Databases, func(o backupwork.Outcome) bool { return o.Failed != "" }) {
			t.Errorf("the run says %s", asText(run))
		}
		n.movedSays(run, run, run.Databases)
		n.noFilesLeft()
		return &n
	}

	t.Run("the old control state cannot be read", func(t *testing.T) {
		n := without(t, func(n *newServer) { n.change(stateName, func([]byte) []byte { return []byte("no database") }) },
			backupwork.Outcome{Name: string(backupwork.StepAccount), Failed: backupwork.FailedMissing},
			backupwork.Outcome{Name: string(backupwork.StepRecords), Failed: backupwork.FailedDamaged})
		if events := eventsOf(t, liveState); len(events) != 1 {
			t.Errorf("the log is %q", events)
		}
		n.accountIs("")
	})

	t.Run("somebody made another account meanwhile", func(t *testing.T) {
		var happened func() bool
		n := without(t, func(n *newServer) {
			happened = n.when("moves", func() {
				db, err := database.Open(liveState)
				noError(t, err)
				defer db.Close()
				_, err = auth.StoreOwner(db, "somebody", cheapHash(t), false)
				noError(t, err)
			})
		}, backupwork.Outcome{Name: string(backupwork.StepAccount), Failed: backupwork.FailedNotAllowed, Detail: "somebody"})
		if !happened() {
			t.Fatal("nobody made one")
		}
		n.accountIs("somebody")
	})

	t.Run("nobody can write the account", func(t *testing.T) {
		var held *sql.DB
		was := done
		defer func() { done = was }()
		n := without(t, func(*newServer) {
			done = func() {
				was()
				if e, err := readEverything(); held != nil || err != nil || !e.open() || e.Stage >= len(wholeRestore) || wholeRestore[e.Stage].step != backupwork.StepAccount {
					return
				}
				var err error
				held, err = database.Open(liveState)
				noError(t, err)
				held.SetMaxOpenConns(1)
				_, err = held.Exec(`BEGIN IMMEDIATE`)
				noError(t, err)
			}
		}, backupwork.Outcome{Name: string(backupwork.StepAccount), Failed: backupwork.FailedInternal})
		if held == nil {
			t.Fatal("nothing was in the way")
		}
		_, err := held.Exec(`ROLLBACK`)
		noError(t, errors.Join(err, held.Close()))
		n.accountIs("")
		if events := eventsOf(t, liveState); len(events) != 1+len(n.old.Events) {
			t.Errorf("the log is %q", events)
		}
	})
}

// lacking makes the unlocked files those of a backup without a part (ADR-034).
func (n *newServer) lacking(part, reason string, names ...string) {
	n.t.Helper()
	n.changeInventory(func(in *backupwork.Inventory) {
		in.Without = append(in.Without, backup.Gap{Part: part, Reason: reason})
	})
	path := filepath.Join(backupwork.FilesDir, backupwork.ContentsName)
	var c backupwork.Contents
	noError(n.t, json.Unmarshal(readFile(n.t, path), &c))
	c.Files = slices.DeleteFunc(c.Files, func(f backupwork.File) bool { return slices.Contains(names, f.Name) })
	raw, err := json.Marshal(c)
	noError(n.t, errors.Join(err, os.WriteFile(path, raw, 0o600)))
	for _, name := range names {
		noError(n.t, os.Remove(filepath.Join(backupwork.FilesDir, name)))
	}
}

// Redis did not run on the old server, or its records could not be read. The databases come
// back all the same, and what is here of the lacking part stays.
func TestLiveNewServerGoesOnWithoutAPart(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	redis := func(n *newServer) {
		n.lacking(backup.PartRedis, backup.FailureRedisUnavailable, redisDumpName, redisUsersName)
	}
	records := func(n *newServer) { n.lacking(backup.PartRecords, backup.FailureSQLiteBackup, stateName) }
	noRedis := backupwork.Outcome{Name: string(backupwork.StepRedis), Failed: backupwork.FailedMissing}
	noAccount := backupwork.Outcome{Name: string(backupwork.StepAccount), Failed: backupwork.FailedMissing}
	noLog := backupwork.Outcome{Name: string(backupwork.StepRecords), Failed: backupwork.FailedMissing}
	for _, tc := range []struct {
		name     string
		lacks    []func(*newServer)
		parts    []backupwork.Outcome
		redis    string // its keys and users afterwards
		account  string
		withLogs bool
	}{
		{"without Redis", []func(*newServer){redis}, []backupwork.Outcome{noRedis}, "0default", oldOwnerName, true},
		{"without the records", []func(*newServer){records}, []backupwork.Outcome{noAccount, noLog}, "", "", false},
		{"without both", []func(*newServer){redis, records}, []backupwork.Outcome{noAccount, noRedis, noLog}, "0default", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			n := *n
			n.liveHost = n.liveHost.in(t)
			n.begin()
			for _, lack := range tc.lacks {
				lack(&n)
			}
			if p := n.plan(); p.Refused != "" || len(p.Without) != len(tc.lacks) || len(p.Databases) != 3 {
				t.Fatalf("the plan says %s", asText(p))
			}
			run := n.run(nil)
			wantRun(t, run, "")
			same(t, "what did not come", asText(run.Parts), asText(tc.parts))
			for _, name := range []string{"crm", "crm_archive", `Café "x"`} {
				same(t, "content of "+name, n.content(name), n.old.Content[name])
			}
			if tc.redis == "" {
				same(t, "Redis", n.live.digest(), n.old.Digest)
			} else {
				same(t, "Redis", n.live.do("DBSIZE")+n.live.do("ACL USERS"), tc.redis)
			}
			n.accountIs(tc.account)
			if events := eventsOf(t, liveState); (len(events) > len(n.old.Events)) != tc.withLogs {
				t.Errorf("the log is %q", events)
			}
			n.movedSays(run, run, run.Databases)
			n.noFilesLeft()
		})
	}

	// A part that is gone without a word is damage.
	n.begin()
	n.lacking(backup.PartRecords, "made up", redisDumpName, redisUsersName)
	n.refuses("Redis is gone", backupwork.FailedDamaged, "")
}

// accountIs checks the name of the account of this server, which is empty without one.
func (n *newServer) accountIs(name string) {
	n.t.Helper()
	db, err := database.Open(liveState)
	noError(n.t, err)
	defer db.Close()
	owner, err := auth.GetOwner(db)
	if name == "" && errors.Is(err, sql.ErrNoRows) {
		return
	}
	noError(n.t, err)
	if owner.Username != name {
		n.t.Errorf("the account is %q instead of %q", owner.Username, name)
	}
}
