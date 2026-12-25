package backupops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/secrets"
)

// What gets in the way of a restore of everything, and what was on the server before it.

// oddName is a database of the old server that needs an extension.
const oddName = `Café "x"`

func outcomeOf(run backupwork.RestoreRun, database string) string {
	for _, one := range run.Databases {
		if one.Name == database {
			return one.Failed + " " + one.Detail
		}
	}
	return "none"
}

func plannedAs(p backupwork.Plan, database string) (failed []string) {
	for _, one := range p.Databases {
		if one.Name == database {
			failed = append(failed, one.Failed)
		}
	}
	return failed
}

// postgresAway kills PostgreSQL, and starts it again after some time.
func (h *liveHost) postgresAway(long time.Duration) {
	h.t.Helper()
	pid, _, _ := strings.Cut(string(readFile(h.t, filepath.Join(h.sql("postgres", `SHOW data_directory`), "postmaster.pid"))), "\n")
	command := strings.Split(strings.TrimRight(string(readFile(h.t, "/proc/"+pid+"/cmdline")), "\x00"), "\x00")
	id, err := strconv.Atoi(pid)
	noError(h.t, err)
	noError(h.t, syscall.Kill(id, syscall.SIGQUIT))
	started := make(chan error, 1)
	time.AfterFunc(long, func() {
		cmd := exec.Command("/usr/sbin/runuser", append([]string{"-u", postgresOSUser, "--"}, command...)...)
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
		started <- cmd.Start()
	})
	h.t.Cleanup(func() { noError(h.t, <-started) })
}

// quick makes the waits of the job short.
func quick(t *testing.T, boot time.Duration) {
	was, pause := bootWait, stuckPause
	bootWait, stuckPause = boot, 20*time.Millisecond
	t.Cleanup(func() { bootWait, stuckPause = was, pause })
}

func TestLiveNewServerOutlastsAnOutageOfPostgreSQL(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	quick(t, 2*time.Second)
	for _, tc := range []struct {
		word   string // in the journal, when PostgreSQL goes away
		away   time.Duration
		failed string
	}{
		{"made", 5 * time.Second, ""},
		{"moves", 5 * time.Second, ""},
		{"moves", 25 * time.Second, backupwork.FailedPostgres}, // too long to go on, and to take it back at once
	} {
		t.Run(fmt.Sprintf("%s, %v", tc.word, tc.away), func(t *testing.T) {
			n := *n
			n.liveHost = n.liveHost.in(t)
			n.begin()
			order := n.order(nil)
			happened := n.when(tc.word, func() { n.postgresAway(tc.away) })
			noError(t, n.job().keepServing(t.Context()))
			if !happened() {
				t.Fatalf("the journal never had %q", tc.word)
			}
			run := n.ended(order)
			if tc.failed == "" {
				n.everythingBack(run, order)
				return
			}
			wantRun(t, run, tc.failed)
			n.emptyAgain("after a long outage")
		})
	}
}

// linesTo gives each line of a log to a function.
type linesTo func(line string)

func (f linesTo) Write(p []byte) (int, error) { f(string(p)); return len(p), nil }

func TestLiveNewServerOutlastsAFullDisk(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	quick(t, bootWait)
	noError(t, syscall.Mount("tmpfs", backupwork.EverythingDir, "tmpfs", 0, "size=4m,mode=700"))
	t.Cleanup(func() { noError(t, syscall.Unmount(backupwork.EverythingDir, syscall.MNT_DETACH)) })
	n.unlock()
	order := n.order(nil)
	full := filepath.Join(backupwork.EverythingDir, "full")
	fill := func() {
		file, err := os.Create(full)
		noError(t, err)
		if _, err := io.Copy(file, io.LimitReader(zeros{}, 8<<20)); !errors.Is(err, syscall.ENOSPC) {
			t.Errorf("the disk is not full: %v", err)
		}
		_ = file.Close()
	}
	was, steps := done, 0
	defer func() { done = was }()
	done = func() {
		was()
		if steps++; steps == 30 {
			fill()
		}
	}
	tries := 0
	j, err := n.liveHost.job(slog.New(slog.NewTextHandler(linesTo(func(line string) {
		if t.Log(strings.TrimSpace(line)); strings.Contains(line, "tries again") {
			if tries++; tries == 2*jobTries {
				_ = os.Remove(full)
			}
		}
	}), nil)))
	noError(t, err)
	noError(t, j.keepServing(t.Context()))
	if tries < 2*jobTries {
		t.Errorf("it tried again %d times only, so this shows nothing", tries)
	}
	n.everythingBack(n.ended(order), order)
}

type zeros struct{}

func (zeros) Read(p []byte) (int, error) { clear(p); return len(p), nil }

// The last start did everything, and was killed before it wrote that down. Now somebody
// else works, and root wants an end.
func TestLiveNewServerOnlyWritesDownWhatIsDone(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	order := n.order(nil)
	e := &everything{Order: order, Stage: len(wholeRestore), Run: backupwork.RestoreRun{StartedAt: time.Now().UTC(), Databases: []backupwork.Outcome{{Name: "crm"}},
		Request: backupwork.Request{ID: order.ID, At: order.At, Action: backupwork.Restore, Backup: order.Backup, What: backupwork.WhatEverything}}}
	noError(t, e.save())
	noError(t, os.WriteFile(backupwork.StopOrderFile, []byte(order.ID+"\n"), 0o600))
	noError(t, os.MkdirAll(filepath.Dir(careLock), 0o700))
	held, err := os.Create(careLock)
	noError(t, err)
	defer held.Close()
	noError(t, lockFile(held))
	noError(t, n.job().serve(t.Context()))
	run := n.ended(order)
	wantRun(t, run, "")
	n.movedSays(run, run, run.Databases)
}

func TestLiveNewServerIsLookedAtWhileItWorks(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	order := n.order(nil)
	ctx, stop := context.WithCancel(t.Context())
	looked := make(chan int)
	go func() {
		plans := 0
		for ctx.Err() == nil {
			j, err := planner(n.cfg)
			if err != nil {
				t.Error(err)
				break
			}
			j.redis.container = n.redis
			if p, err := j.plan(ctx, false); err == nil {
				p.close()
				plans++
			}
		}
		looked <- plans
	}()
	err := n.job().serve(t.Context())
	stop()
	if plans := <-looked; plans < 3 {
		t.Errorf("there were %d plans only, so this shows nothing", plans)
	}
	noError(t, err)
	n.everythingBack(n.ended(order), order)
	if left := n.live.docker(nil, "ps", "--all", "--quiet", "--filter=name="+n.redis+"-"); left != "" {
		t.Errorf("a container is left: %s", left)
	}
}

// When nothing could come back, the server is as empty as before, and even so its first
// database can be added.
func TestLiveNewServerAddsItsFirstDatabaseLater(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	empty, err := io.ReadAll(n.live.dumpTo(filepath.Join(t.TempDir(), "empty")))
	noError(t, err)
	onlyOdd := func() {
		n.changeInventory(func(in *backupwork.Inventory) {
			in.Databases = slices.DeleteFunc(in.Databases, func(d backupwork.Database) bool { return d.Name != oddName })
			in.RedisData.Keys = 0
		})
		n.change(redisDumpName, func([]byte) []byte { return empty })
	}
	onlyOdd()
	back := hidden(t, "pageinspect")
	run := n.run(func(o *backupwork.Order) { o.Skip = []string{oddName} })
	wantRun(t, run, "")
	if len(run.Databases) != 1 || outcomeOf(run, oddName) != "extension_missing pageinspect" || run.Keys != 0 {
		t.Fatalf("the run says %s", asText(run))
	}
	back()
	if p := n.plan(); !p.Restored || p.Refused != "" || !slices.Equal(plannedAs(p, oddName), []string{""}) {
		t.Fatalf("the plan says %s", asText(p))
	}
	wantRun(t, n.run(nil), backupwork.FailedNotEmpty)
	run = n.run(func(o *backupwork.Order) { o.Only, o.Owner = []string{oddName}, nil })
	wantRun(t, run, "")
	if outcomeOf(run, oddName) != " " {
		t.Fatalf("the run says %s", asText(run))
	}
	same(t, "content", n.content(oddName), n.old.Content[oddName])

	// Somebody empties the server. Then it can take everything once more.
	n.unlock()
	onlyOdd()
	if p := n.plan(); !p.Restored || !slices.Equal(plannedAs(p, oddName), []string{backupwork.FailedName}) {
		t.Fatalf("with the database the plan says %s", asText(p))
	}
	n.sql("postgres", `DROP DATABASE `+ident(oddName))
	if p := n.plan(); p.Restored || p.Refused != "" || !slices.Equal(plannedAs(p, oddName), []string{""}) {
		t.Fatalf("without it the plan says %s", asText(p))
	}
	run = n.run(func(o *backupwork.Order) { o.ReplaceOwner = oldOwnerName })
	wantRun(t, run, "")
	if outcomeOf(run, oddName) != " " {
		t.Fatalf("the run says %s", asText(run))
	}
	events := eventsOf(t, liveState)
	if first := len(events) - len(n.old.Events); first < 0 || !slices.Equal(events[first:], n.old.Events) || slices.ContainsFunc(events[:first], func(e string) bool { return slices.Contains(n.old.Events, e) }) {
		t.Errorf("the log of the old server is not here once, but as %q", events)
	}
}

func TestLiveNewServerNamesWhatTheOldOneCouldNotSave(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	others := func() {
		n.changeInventory(func(in *backupwork.Inventory) {
			for _, name := range []string{"wiki", "wiki", "crm", ""} {
				in.Missing = append(in.Missing, backupwork.Forgotten{Name: name, Reason: backup.ReasonDumpFailed})
			}
			for _, name := range []string{"by_hand", "by_hand", "wiki", "crm", ""} {
				in.Outside = append(in.Outside, backupwork.Outside{Kind: "database", Name: name}, backupwork.Outside{Kind: "role", Name: "a_role"})
			}
		})
	}
	others()
	p := n.plan()
	if p.Refused != "" || len(p.Databases) != 5 || !slices.Equal(plannedAs(p, "wiki"), []string{backupwork.FailedMissing}) ||
		!slices.Equal(plannedAs(p, "by_hand"), []string{backupwork.FailedOutside}) || !slices.Equal(plannedAs(p, "crm"), []string{""}) {
		t.Fatalf("the plan says %s", asText(p))
	}
	order := n.order(nil)
	noError(t, n.job().serve(t.Context()))
	run := n.ended(order)
	wantRun(t, run, "")
	if len(run.Databases) != 5 || outcomeOf(run, "wiki") != "backup_missing " || outcomeOf(run, "by_hand") != "outside " || outcomeOf(run, "crm") != " " {
		t.Fatalf("the run says %s", asText(run))
	}
	n.movedSays(run, run, run.Databases)
	n.stateHas(order, 3)
	n.noFilesLeft() // they have neither of the two
	n.unlock()
	others()
	if p := n.plan(); !p.Restored || !slices.Equal(plannedAs(p, "wiki"), []string{backupwork.FailedMissing}) || !slices.Equal(plannedAs(p, "by_hand"), []string{backupwork.FailedOutside}) {
		t.Fatalf("later the plan says %s", asText(p))
	}
	again := n.run(func(o *backupwork.Order) { o.Only, o.Owner = []string{"wiki", "by_hand"}, nil })
	if outcomeOf(again, "wiki") != "backup_missing " || outcomeOf(again, "by_hand") != "outside " {
		t.Fatalf("alone the run says %s", asText(again))
	}
}

// No file can make the record so large that the next start of the job cannot read it.
func TestLiveNewServerTakesNoEndlessListOfDatabases(t *testing.T) {
	n := liveNewServer(t, "small", imageOfNew())
	missing := func(count int) {
		n.unlock()
		n.changeInventory(func(in *backupwork.Inventory) {
			for i := range count {
				// Each < takes six bytes in the record.
				in.Missing = append(in.Missing, backupwork.Forgotten{Name: fmt.Sprintf("%s%05d", strings.Repeat("<", backupwork.MaxName-5), i)})
			}
		})
	}
	missing(backupwork.MaxFiles + 1)
	n.refuses("too many without a dump", backupwork.FailedDamaged, "")
	n.emptyAgain("after the refusal")
	missing(backupwork.MaxFiles)
	run := n.run(nil)
	wantRun(t, run, "")
	if len(run.Databases) != 3+backupwork.MaxFiles {
		t.Errorf("the run has %d databases", len(run.Databases))
	}
	info, err := os.Stat(filepath.Join(backupwork.EverythingDir, noteName))
	noError(t, err)
	t.Logf("the record has %d bytes", info.Size())
	if e, err := readEverything(); err != nil || !e.Whole {
		t.Errorf("the record cannot be read: %v", err)
	}
}

// savedHere opens each saved password with the key that the console has.
func (n *newServer) savedHere() map[string]string {
	n.t.Helper()
	key := vaultKeyOf(readFile(n.t, vaultKeyFile))
	saved := map[string]string{}
	for line := range strings.Lines(n.sql(vaultDatabase, `SELECT encrypted_password || ' ' || role_name FROM public.project_credentials`)) {
		token, name, _ := strings.Cut(strings.TrimSpace(line), " ")
		password, err := secrets.Decrypt(key, token)
		if err != nil {
			n.t.Errorf("the saved password of %s cannot be read: %v", name, err)
		}
		saved[name] = string(password)
	}
	return saved
}

// A login of this server is not that of the old one, although it has the same name.
func TestLiveNewServerKeepsTheLoginsThatWereHere(t *testing.T) {
	const oddRole = `app 'odd'`
	n := liveNewServer(t, "small", imageOfNew())
	before := func() (cluster string) {
		n.begin()
		n.vaultKey = vaultKeyOf([]byte(newVaultKey))
		n.login("mine", "of-mine")
		// The file has one too, with groups and in a group.
		n.login("app_crm", "of-here")
		// This table is made when there is none, and then it stays.
		n.sql(vaultDatabase, `SET ROLE redgres_admin; `+postgresadmin.CreateRedisPasswordsSQL)
		return n.cluster()
	}
	here := map[string]string{"mine": "of-mine", "app_crm": "of-here"}
	signsIn := func(role, password, database string) {
		t.Helper()
		for _, port := range []string{"5432", "6432"} {
			if got, err := n.as(role, password, database, port, `SELECT current_user`); err != nil || got != role {
				t.Errorf("%s in %s over %s: %q %v", role, database, port, got, err)
			}
		}
	}

	before()
	run := n.run(nil)
	wantRun(t, run, "")
	want := maps.Clone(here)
	want[oddRole] = n.old.Logins[oddName][oddRole]
	if got := n.savedHere(); !maps.Equal(got, want) || string(readFile(t, vaultKeyFile)) == newVaultKey {
		t.Errorf("the saved passwords are %q instead of %q", got, want)
	}
	signsIn("app_crm", "of-here", "crm")
	signsIn(oddRole, want[oddRole], oddName)
	for _, one := range run.Databases {
		if one.Failed != "" || one.NewPassword != (one.Name != oddName) {
			t.Errorf("%s came back as %+v", one.Name, one)
		}
	}
	if !slices.Contains(run.LeftOut, backupwork.Left{Kind: "MEMBERSHIP", Name: "app_crm"}) {
		t.Errorf("left out: %v", run.LeftOut)
	}
	if got := n.sql("postgres", `SELECT string_agg(member::regrole || ' in ' || roleid::regrole, ', ' ORDER BY 1) FROM pg_auth_members WHERE member <> 'redgres_admin'::regrole AND roleid >= 16384`); got != `"app 'odd'" in shop_readonly` {
		t.Errorf("the groups are %s", got)
	}

	// Root ends it when half of the databases are here.
	cluster := before()
	order := n.order(nil)
	happened := n.when("moves", func() { noError(t, os.WriteFile(backupwork.StopOrderFile, []byte(order.ID+"\n"), 0o600)) })
	noError(t, n.job().serve(t.Context()))
	if !happened() {
		t.Fatal("it was not ended in the middle")
	}
	wantRun(t, n.ended(order), backupwork.FailedStopped)
	same(t, "what is on the server", n.cluster(), cluster)
	if got := n.savedHere(); !maps.Equal(got, here) || string(readFile(t, vaultKeyFile)) != newVaultKey {
		t.Errorf("after the end the saved passwords are %q instead of %q", got, here)
	}
}
