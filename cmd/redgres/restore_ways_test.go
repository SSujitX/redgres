package main

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/termui"
)

// plain takes the terminal away. What comes on standard input are answers.
func (s *testServer) plain(answers string) *strings.Builder {
	var out strings.Builder
	s.screen = termui.New(nil, &out, nil, testEnvironment)
	s.answers = answers
	return &out
}

func said(t *testing.T, all string, parts ...string) {
	t.Helper()
	flat := strings.Join(strings.Fields(all), " ")
	for _, part := range parts {
		if !strings.Contains(flat, part) {
			t.Errorf("%q is missing in\n%s", part, all)
		}
	}
}

func TestARestoreInAScript(t *testing.T) {
	s := newTestServer(t, 80)
	out := s.plain(filePassword + "\n" + oldPassword + "\n")
	s.plan.Databases[0].Approve = []string{"plpython3u"}
	s.begin("--yes")
	order := s.ordered()
	if order.Owner == nil || !slices.Equal(order.Extensions, []string{"plpython3u"}) {
		t.Errorf("the order is %+v", order)
	}
	s.over(order.ID, func(run *backupwork.RestoreRun) { run.Databases = outcomes(nil) })
	s.owned = true
	s.end(0)
	want := `
  Redgres restore                               Ubuntu 24.04

  File              redgres-db1-2026-12-25.age, 403.3 KB

  + The password is right, and the file is complete.

  From              db1, 25 Dec 2026, 14:05 UTC
  Contains          5 databases, 14 users, Redis with 48,210 keys and 3 users
  PostgreSQL        18.7 in the file, 18.7 here
  Redis             8.8.2 in the file, 8.2.9 here, is changed to 8.8
  Room              9 GB are needed, 71 GB are free

  ! The databases need extensions whose code can do anything
    on this server.
  Extension         plpython3u is used, for blog

  Your account      admin comes along, with its password

  + Everything is back                                6m 40s

  Sign in with the name and password of your old server:
  http://203.0.113.10:8989

  Still to do       domain, access from other computers, API keys
  Full log          journalctl -u redgres-restore.service

`
	if out.String() != want {
		t.Errorf("a script gets\n%s\ninstead of\n%s", out.String(), want)
	}
}

func TestAScriptNeverGetsALinkAndNeverAnAnswerOfItsOwn(t *testing.T) {
	s := newTestServer(t, 80)
	out := s.plain(filePassword + "\n")
	s.begin("--yes")
	order := s.ordered()
	if order.Owner != nil {
		t.Error("an account comes along without its password")
	}
	s.over(order.ID, func(run *backupwork.RestoreRun) { run.Databases = outcomes(nil) })
	s.end(0)
	if strings.Contains(out.String(), "setup#") {
		t.Error("the link is in the output of a script")
	}
	said(t, out.String(), "Your account a new one, with a link at the end", "This command shows the link that creates your account: sudo /opt/redgres/current/redgres setup-link")

	for name, tc := range map[string]struct {
		answers, says string
		args          []string
	}{
		"without --yes":            {filePassword + "\n", "There is no terminal here to choose in.", nil},
		"without a password":       {"", "There is no terminal to type the password of the file in.", []string{"--yes"}},
		"with a wrong password":    {"wrong password, wrong\n" + filePassword + "\n", "This password does not open the file.", []string{"--yes"}},
		"with a wrong second line": {filePassword + "\nwrong password, wrong\n", "The second line of standard input is not the password of admin on the old server.", []string{"--yes"}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t, 80)
			out := s.plain(tc.answers)
			s.begin(tc.args...)
			s.end(1)
			said(t, out.String(), tc.says)
			s.untouched()
		})
	}
}

func TestWhatIsNoBackupIsSaidBeforeAnythingChanges(t *testing.T) {
	good, err := lockedBackup()
	if err != nil {
		t.Fatal(err)
	}
	cut := good[:len(good)/2]
	changed := slices.Clone(good)
	changed[len(changed)/2] ^= 1
	for name, tc := range map[string]struct {
		body  []byte
		err   error
		args  []string
		asks  bool
		says  string
		still bool // the terminal shows no question
	}{
		"another file":       {body: []byte(strings.Repeat("hello", 100)), says: "This is not a backup file of Redgres."},
		"an empty file":      {body: []byte{}, says: "This is not a backup file of Redgres."},
		"a cut file":         {body: cut, asks: true, says: "The file is cut off, or it was changed on its way. Send it again."},
		"a changed file":     {body: changed, asks: true, says: "The file is damaged. Send it again."},
		"no file":            {err: fs.ErrNotExist, says: "There is no backup file here. Choose it in the browser, or name it: sudo /opt/redgres/current/redgres restore FILE"},
		"a file on its way":  {err: &backupops.OnItsWay{Here: 858993459, Bytes: 1288490188}, says: "The file is still on its way: 819.2 MB of 1.2 GB are here. Run this command again when the browser says that it is complete."},
		"a file by its name": {args: []string{"nothing-there.age"}, says: "There is no file nothing-there.age."},
		"a folder":           {args: []string{t.TempDir()}, says: "is not a plain file."},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t, 80)
			s.sentError = tc.err
			if tc.body != nil {
				s.put(s.sent, tc.body)
			}
			s.begin(tc.args...)
			if tc.asks {
				s.answer("Password of the file", filePassword)
			}
			s.end(1)
			said(t, s.terminal.All(), tc.says)
			s.untouched()
		})
	}
}

func TestAFileThatRootNames(t *testing.T) {
	s := newTestServer(t, 80)
	s.sentError = errors.New("the folder of the browser was looked at")
	s.begin(s.sent)
	s.wait("sent.age, 403.3 KB")
	s.answer("Password of the file", filePassword)
	s.wait("Password of admin")
	s.types("\r")
	s.wait("Cancel")
	s.types("2")
	s.end(130)
	said(t, s.terminal.All(), "Your account a new one, with a link at the end", "Nothing was changed.")
	s.untouched()
}

func TestThreeWrongPasswords(t *testing.T) {
	s := newTestServer(t, 80)
	s.begin()
	for try := range passwordTries {
		if try > 0 {
			s.wait("✗ This password does not open the file.\n  Password of the file")
		}
		s.answer("Password of the file", "wrong password, wrong")
	}
	s.end(1)
	said(t, s.terminal.All(), "✗ This password does not open the file.")
	s.untouched()
}

func TestAWrongPasswordOfTheAccountMakesANewOne(t *testing.T) {
	for _, present := range []string{"", "bob"} {
		s := newTestServer(t, 80)
		s.plan.PresentOwner = present
		s.begin()
		s.answer("Password of the file", filePassword)
		for try := range passwordTries {
			if try > 0 {
				s.wait("✗ This is not the password of admin.")
			}
			s.answer("Password of admin on the old server", "wrong password, wrong")
		}
		s.wait("Cancel")
		account := "Your account a new one, with a link at the end"
		if present != "" {
			account = "Your account bob of this server stays"
		}
		said(t, s.terminal.All(), "! The password of admin did not fit. "+account)
		s.types("\r")
		if order := s.ordered(); order.Owner != nil || order.ReplaceOwner != "" {
			t.Errorf("the order is %+v", order)
		}
		s.over(s.order().ID, func(run *backupwork.RestoreRun) { run.Databases = outcomes(nil) })
		s.owned = present != ""
		s.end(0)
		if present == "" {
			said(t, s.terminal.All(), "Create your account. The link works once, for the next 30 minutes: "+testLink)
		} else {
			said(t, s.terminal.All(), "Sign in with your account: http://203.0.113.10:8989")
		}
	}
}

func TestAFileWithoutAnAccountAsksForNoPasswordOfOne(t *testing.T) {
	s := newTestServer(t, 80)
	s.plan.OldOwner = ""
	s.begin()
	s.answer("Password of the file", filePassword)
	s.wait("Cancel")
	said(t, s.terminal.All(), "Your account a new one, with a link at the end")
	s.types("2")
	s.end(130)
	s.untouched()
}

func TestAServerThatCannotTakeTheFile(t *testing.T) {
	for name, tc := range map[string]struct {
		failed, detail string
		change         func(*backupwork.Plan)
		says           string
	}{
		"databases": {backupwork.FailedNotEmpty, "3", nil, "This server is in use: it has 3 databases. Everything can be restored only on an empty server. To bring back single databases, open the file in the console under Backups."},
		"Redis":     {backupwork.FailedNotEmpty, "redis", nil, "This server is in use: its Redis holds data."},
		"a newer Redgres": {backupwork.FailedNewerRedgres, "", func(p *backupwork.Plan) { p.Redgres.File = "1.6.0" },
			"The file comes from Redgres 1.6.0, and this server has 1.5.0. Update Redgres here first, then run the same command again. curl -fsSL https://raw.githubusercontent.com/SSujitX/redgres/master/upgrade.sh | sudo bash"},
		"a newer schema": {backupwork.FailedNewerRedgres, "", nil, "The file comes from a newer Redgres, and this server has 1.5.0."},
		"a newer PostgreSQL": {backupwork.FailedMajor, "", func(p *backupwork.Plan) { p.Postgres.Here = "17.11" },
			"The file comes from PostgreSQL 18, and this server has 17. When this server is still empty, remove Redgres here and install it again with PostgreSQL 18."},
		"too little room":   {backupwork.FailedNoSpace, "", func(p *backupwork.Plan) { p.FreeBytes = 4 << 30 }, "There is not enough room: 9 GB are needed, 4 GB are free."},
		"too little memory": {backupwork.FailedMemory, "", func(p *backupwork.Plan) { p.NeedBytes, p.FreeBytes = 900<<20, 500<<20 }, "Redis may hold 500 MB on this server, and the file needs 900 MB."},
		"an old PostgreSQL": {backupwork.FailedOldServer, "", nil, "PostgreSQL on this server cannot restore safely. Update it first, then run the same command again. sudo apt-get update && sudo apt-get upgrade"},
		"a newer Redis":     {backupwork.FailedRedisOld, "9.0.1", nil, "The file comes from Redis 9.0.1, which this Redgres cannot take."},
		"a damaged backup":  {backupwork.FailedDamaged, "", nil, "The backup in this file is damaged. Take another one from the old server."},
		"no PostgreSQL":     {backupwork.FailedPostgres, "", nil, "PostgreSQL does not answer on this server."},
		"no Redis":          {backupwork.FailedRedis, "", nil, "Redis does not take the data on this server."},
		"something else":    {"something_new", "", nil, "The log says why (something_new). journalctl -u redgres-restore.service"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t, 80)
			if tc.change != nil {
				tc.change(&s.plan)
			}
			s.plan.Refused, s.plan.Detail = tc.failed, tc.detail
			s.begin()
			s.answer("Password of the file", filePassword)
			s.end(1)
			said(t, s.terminal.All(), tc.says)
			s.untouched()
		})
	}
}

func TestAServerThatCannotBeAsked(t *testing.T) {
	s := newTestServer(t, 80)
	s.planError = errors.New("the settings cannot be read")
	s.begin()
	s.answer("Password of the file", filePassword)
	s.end(1)
	said(t, s.terminal.All(), "This did not work: the settings cannot be read")
	s.untouched()
}

func TestCtrlCBeforeTheOrderLeavesNothing(t *testing.T) {
	for _, question := range []string{"Password of the file", "Password of admin", "Cancel"} {
		t.Run(question, func(t *testing.T) {
			s := newTestServer(t, 80)
			s.begin()
			for _, step := range []struct{ question, answer string }{{"Password of the file", filePassword}, {"Password of admin", oldPassword}, {"Cancel", ""}} {
				s.wait(step.question)
				if step.question == question {
					break
				}
				s.types(step.answer + "\r")
			}
			s.stop()
			s.end(130)
			said(t, s.terminal.All(), "Nothing was changed.")
			s.untouched()
		})
	}
	t.Run("a closed window", func(t *testing.T) {
		s := newTestServer(t, 80)
		s.begin()
		s.answer("Password of the file", filePassword)
		s.wait("Password of admin")
		_ = s.keys.Close()
		s.end(130)
		s.untouched()
	})
}

func TestTheRestoreGoesOnWithoutTheWindow(t *testing.T) {
	s := newTestServer(t, 80)
	s.begin()
	s.answer("Password of the file", filePassword)
	s.answer("Password of admin", oldPassword)
	s.wait("Cancel")
	s.types("\r")
	order := s.ordered()
	s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepUsers })
	s.wait("⠋ Users")
	s.stop()
	s.end(130)
	said(t, s.terminal.All(), "The restore goes on without this window. This shows it again: sudo /opt/redgres/current/redgres restore",
		"This ends it and removes what it has made: sudo /opt/redgres/current/redgres restore --stop")
	if !s.there(backupwork.OrderFile) || !s.there(backupwork.FilesDir) {
		t.Fatal("the restore cannot go on")
	}

	// The same command, in another window.
	fresh := newTestServer(t, 80)
	fresh.dir, fresh.owned = s.dir, true
	fresh.begin()
	fresh.wait("⠋ Users")
	fresh.shows(`
  Redgres restore                               Ubuntu 24.04

  From              db1, 25 Dec 2026, 14:05 UTC
  Contains          5 databases, 14 users, Redis with 48,210 keys and 3 users
  PostgreSQL        18.7 in the file, 18.7 here
  Redis             8.8.2 in the file, 8.2.9 here, is changed to 8.8
  Room              9 GB are needed, 71 GB are free

  ✓ Prepared
  ✓ Saved passwords
  ✓ Redis           48,210 keys
  ⠋ Users
    Databases
    Your account

  You can close this window. The restore goes on.     6m 40s
`)
	fresh.over(order.ID, func(run *backupwork.RestoreRun) { run.Databases = outcomes(nil) })
	fresh.end(0)

	// And once more, after its end.
	third := newTestServer(t, 80)
	third.dir, third.owned = s.dir, true
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(third.sent, old, old); err != nil {
		t.Fatal(err)
	}
	third.begin()
	third.end(0)
	said(t, third.terminal.All(), "✓ Everything is back 6m 40s", "Sign in with the name and password of your old server: http://203.0.113.10:8989")
	if third.starts.Load() > 0 {
		t.Error("something was started again")
	}
}

func TestTheStepsInTheOrderOfTheJob(t *testing.T) {
	p := progress{shown: shownRestore{Plan: wholePlan()}}
	var databases []backupwork.Outcome
	states := func(step backupwork.Step, done, total int) string {
		run := &backupwork.RestoreRun{Step: step, Done: done, Total: total, Databases: databases}
		p.see(run)
		var out []string
		for _, row := range p.rows(run) {
			text := []string{"", "> ", "+ "}[row.State] + row.Name
			if row.Note != "" {
				text += " " + row.Note
			}
			out = append(out, text)
		}
		return strings.Join(out, ", ")
	}
	for _, one := range []struct {
		step        backupwork.Step
		done, total int
		want        string
	}{
		{backupwork.StepWaiting, 0, 0, "> Preparing, Saved passwords, Redis, Users, Databases, Records"},
		{backupwork.StepChecking, 0, 0, "> Preparing, Saved passwords, Redis, Users, Databases, Records"},
		{backupwork.StepRedis, 0, 0, "+ Prepared, Saved passwords, > Redis, Users, Databases, Records"},
		{backupwork.StepPasswords, 0, 0, "+ Prepared, > Saved passwords, Redis, Users, Databases, Records"},
		{backupwork.StepRedis, 0, 0, "+ Prepared, + Saved passwords, > Redis, Users, Databases, Records"},
		{backupwork.StepUsers, 50, 210, "+ Prepared, + Saved passwords, + Redis 48,210 keys, > Users 51 of 210, Databases, Records"},
		{backupwork.StepDatabases, 5, 5, "+ Prepared, + Saved passwords, + Redis 48,210 keys, + Users 14, > Databases 5 of 5, Records"},
		{backupwork.StepRecords, 0, 0, "+ Prepared, + Saved passwords, + Redis 48,210 keys, + Users 14, + Databases 0, > Records"},
		{backupwork.StepCleaning, 0, 0, "+ Prepared, + Saved passwords, + Redis 48,210 keys, + Users 14, + Databases 0, > Records"},
	} {
		if got := states(one.step, one.done, one.total); got != one.want {
			t.Errorf("%s shows\n%s, not\n%s", one.step, got, one.want)
		}
	}
	all := outcomes(nil)
	none, left := map[string]string{}, map[string]string{}
	for _, one := range all {
		none[one.Name], left[one.Name] = backupwork.FailedExtension, backupwork.FailedNotStarted
	}
	const removing = "> Removing what was made"
	for name, tc := range map[string]struct {
		databases []backupwork.Outcome
		want      string
	}{
		"stopped in the middle":       {all[:2], removing},
		"none came back":              {outcomes(none), removing},
		"too fast to be seen":         {all, "+ Prepared, + Saved passwords, + Redis 48,210 keys, + Users 14, + Databases 5, > Records"},
		"root left all databases out": {outcomes(left), "+ Prepared, + Saved passwords, + Redis 48,210 keys, + Users 14, + Databases 0 of 5, > Records"},
	} {
		p, databases = progress{shown: shownRestore{Plan: wholePlan()}}, tc.databases
		states(backupwork.StepDatabases, 1, 5)
		if got := states(backupwork.StepCleaning, 0, 0); got != tc.want {
			t.Errorf("%s: cleaning shows\n%s, not\n%s", name, got, tc.want)
		}
	}
}

func TestARestoreThatStopsSaysWhyAndHowToGoOn(t *testing.T) {
	order := func(t *testing.T) (*testServer, backupwork.Order) {
		s := newTestServer(t, 80)
		s.begin()
		s.answer("Password of the file", filePassword)
		s.answer("Password of admin", oldPassword)
		s.wait("Cancel")
		s.types("\r")
		return s, s.ordered()
	}
	empty := "What it had made was removed, and this server is empty again. The same command starts it once more: sudo /opt/redgres/current/redgres restore"
	for name, tc := range map[string]struct {
		change func(*backupwork.RestoreRun)
		says   []string
	}{
		"no room": {func(run *backupwork.RestoreRun) {
			run.Failed, run.NeedBytes, run.FreeBytes = backupwork.FailedNoSpace, 9<<30, 1<<30
		}, []string{"✗ The restore stopped 6m 40s There is not enough room: 9 GB are needed, 1 GB is free.", empty}},
		"cut off":       {func(run *backupwork.RestoreRun) { run.Failed = backupwork.FailedInterrupted }, []string{"It was cut off, for example by a restart of the server.", empty}},
		"no longer new": {func(run *backupwork.RestoreRun) { run.Failed, run.Detail = backupwork.FailedNotEmpty, "1" }, []string{"it has 1 database.", "Nothing was changed."}},
		"no database": {func(run *backupwork.RestoreRun) {
			run.Failed, run.Databases = backupwork.FailedRows, []backupwork.Outcome{{Name: "geo", Failed: backupwork.FailedExtension, Detail: "postgis"}, {Name: "shop", Failed: backupwork.FailedRows}}
		}, []string{"✗ No database came back, so the restore stopped 6m 40s ! geo: it needs the extension postgis. Install it sudo apt-get install postgresql-18-postgis-3 ! shop: the tables did not have the rows of the backup.", empty}},
	} {
		t.Run(name, func(t *testing.T) {
			s, o := order(t)
			s.over(o.ID, tc.change)
			s.end(1)
			said(t, s.terminal.All(), append(tc.says, "Full log journalctl -u redgres-restore.service")...)
		})
	}

	t.Run("and the same command", func(t *testing.T) {
		s, o := order(t)
		s.over(o.ID, func(run *backupwork.RestoreRun) {
			run.Failed, run.Databases = backupwork.FailedRows, []backupwork.Outcome{{Name: "shop", Failed: backupwork.FailedRows}}
		})
		s.end(1)
		again := newTestServer(t, 80)
		again.dir = s.dir
		old := time.Now().Add(-time.Hour)
		if err := os.Chtimes(again.sent, old, old); err != nil {
			t.Fatal(err)
		}
		again.begin()
		again.answer("Password of admin", "")
		again.wait("Cancel")
		said(t, again.terminal.All(), "The last restore stopped, and nothing of it is left on this server.", "› Restore now Restore without shop it failed the last time Cancel nothing is changed")
		if strings.Contains(again.terminal.All(), "Password of the file") {
			t.Error("the password of the file is asked for again")
		}
		again.types("2")
		if next := again.ordered(); !slices.Equal(next.Skip, []string{"shop"}) || next.ID == o.ID {
			t.Errorf("the order is %+v", next)
		}
		again.stop()
		again.end(130)
	})
}

func TestSingleDatabasesAreAddedLater(t *testing.T) {
	begin := func(t *testing.T, change func(*testServer), args ...string) *testServer {
		s := newTestServer(t, 80)
		s.begin()
		s.answer("Password of the file", filePassword)
		s.answer("Password of admin", oldPassword)
		s.wait("Cancel")
		s.types("\r")
		s.over(s.ordered().ID, func(run *backupwork.RestoreRun) {
			run.Databases = outcomes(map[string]string{"geo": "extension_missing postgis"})
		})
		s.end(1) // geo was not known to stay away
		later := newTestServer(t, 80)
		later.dir, later.plan.Restored = s.dir, true
		for i, d := range later.plan.Databases {
			if d.Name != "geo" {
				later.plan.Databases[i].Failed = backupwork.FailedName
			}
		}
		if change != nil {
			change(later)
		}
		later.begin(args...)
		return later
	}
	t.Run("one", func(t *testing.T) {
		s := begin(t, nil, "--only", "geo")
		s.wait("Cancel")
		s.shows(`
  Redgres restore                               Ubuntu 24.04

  From              db1, 25 Dec 2026, 14:05 UTC

  Database          geo, 120 MB
  Room              9 GB are needed, 71 GB are free

  Restore
  › Restore now
    Cancel        nothing is changed
`)
		s.types("\r")
		order := s.ordered()
		if !slices.Equal(order.Only, []string{"geo"}) || order.Owner != nil || order.Skip != nil {
			t.Errorf("the order is %+v", order)
		}
		s.over(order.ID, func(run *backupwork.RestoreRun) { run.Databases = []backupwork.Outcome{{Name: "geo"}} })
		s.end(0)
		said(t, s.terminal.All(), "✓ geo is back 6m 40s Full log")
		if strings.Contains(s.terminal.All(), "Sign in") {
			t.Error("a database that is added says how to sign in")
		}
	})
	t.Run("one that still cannot come", func(t *testing.T) {
		s := begin(t, func(s *testServer) {
			s.plan = without(s.plan, "geo", backupwork.FailedExtension, "postgis")
		}, "--only=geo")
		s.end(1)
		said(t, s.terminal.All(), "! geo cannot come back yet: it needs the extension postgis. Install it sudo apt-get install postgresql-18-postgis-3 Then add it sudo /opt/redgres/current/redgres restore --only=geo")
		if s.starts.Load() > 0 || !s.there(backupwork.FilesDir) {
			t.Error("the files are gone, or something was ordered")
		}
	})
	t.Run("one that is here", func(t *testing.T) {
		s := begin(t, nil, "--only=shop")
		s.end(1)
		said(t, s.terminal.All(), "! shop cannot come back here: a database with this name is here already.")
	})
	t.Run("one that is not in the file", func(t *testing.T) {
		s := begin(t, nil, "--only=nothing")
		s.end(1)
		said(t, s.terminal.All(), "The file has no database nothing.")
	})
	t.Run("without the files", func(t *testing.T) {
		s := begin(t, func(s *testServer) {
			if err := os.RemoveAll(s.in(backupwork.FilesDir)); err != nil {
				t.Fatal(err)
			}
		}, "--only=geo")
		s.end(1)
		said(t, s.terminal.All(), "The opened files are not here any more. Name the file once more: sudo /opt/redgres/current/redgres restore FILE --only=geo")
	})
	fromFile := func(t *testing.T, cols int, geo string) *testServer {
		s := newTestServer(t, cols)
		s.plan.Restored = true
		for i := range s.plan.Databases {
			s.plan.Databases[i].Failed = backupwork.FailedName
		}
		s.plan = without(s.plan, "geo", geo, "postgis")
		return s
	}
	// What this command opened goes at its end, so the way on has to name the file.
	t.Run("from the file once more, and it still cannot come", func(t *testing.T) {
		s := fromFile(t, 400, backupwork.FailedExtension)
		s.begin(s.sent)
		s.answer("Password of the file", filePassword)
		s.end(1)
		said(t, s.terminal.All(), "! geo cannot come back yet: it needs the extension postgis.", "Then add it sudo /opt/redgres/current/redgres restore "+shellName(s.sent, s.screen.Shows)+" --only=geo")
		if s.there(backupwork.FilesDir) {
			t.Error("the opened files stay")
		}
	})
	t.Run("from the browser once more, and it still cannot come", func(t *testing.T) {
		s := fromFile(t, 80, backupwork.FailedExtension)
		s.begin()
		s.answer("Password of the file", filePassword)
		s.end(1)
		if text := s.terminal.All(); !strings.Contains(text, "Then add it       sudo /opt/redgres/current/redgres restore\n") {
			t.Error(text)
		}
	})
	t.Run("from the file once more", func(t *testing.T) {
		s := fromFile(t, 80, "")
		s.begin(s.sent)
		s.answer("Password of the file", filePassword)
		s.wait("Cancel")
		said(t, s.terminal.All(), "This file was restored here already. This adds what is missing.", "Database geo, 120 MB")
		s.types("\r")
		if order := s.ordered(); !slices.Equal(order.Only, []string{"geo"}) {
			t.Errorf("the order is %+v", order)
		}
		s.stop()
		s.end(130)
	})
}

func TestAnExtensionWithAllRightsNeedsAYes(t *testing.T) {
	s := newTestServer(t, 80)
	s.plan.Databases[0].Approve = []string{"plpython3u"}
	s.plan.Databases[1].Approve = []string{"plpython3u", "dblink"}
	s.begin()
	s.answer("Password of the file", filePassword)
	s.wait(`
  ! The databases need extensions whose code can do anything
    on this server. Use only those that you know:

    plpython3u, for blog and crm
    dblink, for crm

  Extensions
  › Use all of them
    Ask for each one`)
	s.types("2")
	s.wait("  plpython3u\n  › Use it\n    Leave it out   and blog and crm too")
	s.types("\r")
	s.wait("for blog and crm\n\n  ! crm needs the extension dblink.")
	s.wait("  dblink\n  › Use it\n    Leave it out   and crm too")
	s.types("2")
	s.answer("Password of admin", "")
	s.wait("Cancel")
	said(t, s.terminal.All(), "Extension plpython3u is used, for blog and crm Left out crm, because of dblink")
	s.types("\r")
	if order := s.ordered(); !slices.Equal(order.Extensions, []string{"plpython3u"}) || !slices.Equal(order.Skip, []string{"crm"}) {
		t.Errorf("the order is %+v", order)
	}
	s.stop()
	s.end(130)
}

func TestSeveralExtensionsAreOneQuestion(t *testing.T) {
	s := newTestServer(t, 80)
	s.plan.Databases[0].Approve = []string{"plpython3u"}
	s.plan.Databases[1].Approve = []string{"dblink"}
	s.begin()
	s.answer("Password of the file", filePassword)
	s.wait("› Use all of them")
	s.types("\r")
	s.answer("Password of admin", "")
	s.wait("Cancel")
	said(t, s.terminal.All(), "Extension plpython3u is used, for blog Extension dblink is used, for crm Your account")
	s.types("\r")
	if order := s.ordered(); !slices.Equal(order.Extensions, []string{"plpython3u", "dblink"}) || len(order.Skip) > 0 {
		t.Errorf("the order is %+v", order)
	}
	s.stop()
	s.end(130)
}

func TestAJobThatIsGoneIsStartedAgain(t *testing.T) {
	s := newTestServer(t, 80)
	s.begin()
	s.answer("Password of the file", filePassword)
	s.answer("Password of admin", "")
	s.wait("Cancel")
	s.dead.Store(true)
	s.types("\r")
	s.end(1)
	if got := s.starts.Load(); got != mostStarts+1 {
		t.Errorf("the job was started %d times", got)
	}
	said(t, s.terminal.All(), "✗ The restore does not go on by itself. The log says why: journalctl -u redgres-restore.service The same command tries it again: sudo /opt/redgres/current/redgres restore")
	if !s.there(backupwork.OrderFile) {
		t.Error("the order is gone")
	}
}

func TestAJobThatDoesNotStartLeavesNothing(t *testing.T) {
	s := newTestServer(t, 80)
	s.startErr = errors.New("Unit redgres-restore.service is masked")
	s.begin()
	s.answer("Password of the file", filePassword)
	s.answer("Password of admin", "")
	s.wait("Cancel")
	s.types("\r")
	s.end(1)
	said(t, s.terminal.All(), "The restore could not be started: Unit redgres-restore.service is masked. Nothing was changed. journalctl -u redgres-restore.service")
	if s.there(backupwork.OrderFile) || s.there(backupwork.FilesDir) {
		t.Error("something stays behind")
	}
}

func TestAnInstallationThatWaitsIsNamed(t *testing.T) {
	s := newTestServer(t, 80)
	s.installer.Store(true)
	s.begin()
	s.answer("Password of the file", filePassword)
	s.answer("Password of admin", "")
	s.wait("Cancel")
	s.types("\r")
	s.wait("The installation still waits")
	said(t, s.terminal.All(), "The installation still waits for your account in another window. Press Ctrl+C there, and the restore begins.")
	s.is(s.order().ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepUsers })
	s.wait("⠋ Users")
	for end := time.Now().Add(5 * time.Second); strings.Contains(s.terminal.All(), "still waits"); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the note about the installation stays")
		}
	}
	s.stop()
	s.end(130)
}

func TestARestoreIsStoppedByItsCommand(t *testing.T) {
	s := newTestServer(t, 80)
	s.begin("--stop")
	s.end(1)
	said(t, s.terminal.All(), "No restore is running here.")

	s = newTestServer(t, 80)
	s.begin()
	s.answer("Password of the file", filePassword)
	s.answer("Password of admin", "")
	s.wait("Cancel")
	s.types("\r")
	order := s.ordered()
	s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepUsers })
	other := newTestServer(t, 80)
	other.dir = s.dir
	other.begin("--stop")
	other.wait("The restore ends, and what it has made is removed.")
	if id, err := os.ReadFile(other.in(backupwork.StopOrderFile)); err != nil || strings.TrimSpace(string(id)) != order.ID {
		t.Errorf("the job is told %q, %v", id, err)
	}
	s.over(order.ID, func(run *backupwork.RestoreRun) { run.Failed = backupwork.FailedStopped })
	other.end(0)
	s.end(1)
	said(t, other.terminal.All(), "✗ The restore was stopped 6m 40s What it had made was removed, and this server is empty again.")
}

func TestWhatCameBackInAnotherWayIsNamed(t *testing.T) {
	s := newTestServer(t, 80)
	s.way = setupWay{origin: "http://127.0.0.1:8790", local: "http://127.0.0.1:8790", forward: "ssh -L 8790:127.0.0.1:8790 root@203.0.113.10", forwardOnly: true}
	s.begin()
	s.answer("Password of the file", filePassword)
	s.answer("Password of admin", "")
	s.wait("Cancel")
	s.types("\r")
	s.over(s.ordered().ID, func(run *backupwork.RestoreRun) {
		run.Databases = outcomes(map[string]string{"blog": "dump_refused EVENT TRIGGER", "crm": "dump_refused EVENT TRIGGER"})
		run.Databases[3].NewPassword = true
		run.LeftOut = []backupwork.Left{{Kind: "EVENT TRIGGER", Name: "watch", Database: "shop"}, {Kind: "REDIS USER", Name: "backup"}, {Kind: "DEFAULT ACL", Name: "TABLES for ops", Database: "shop"}}
		run.LeftCount = 3
	})
	s.end(1)
	said(t, s.terminal.All(), "✓ Everything is back, except blog and crm",
		"The console opens through SSH only. Run this on your own computer and leave it open: ssh -L 8790:127.0.0.1:8790 root@203.0.113.10",
		"! shop has a new password. The console shows it, and your application needs it. ! 3 things need full rights and were not restored: event trigger watch in shop, Redis user backup and default rights on TABLES for ops in shop.",
		"! blog and crm did not come back: they hold something that a project cannot have, EVENT TRIGGER.")
	if strings.Contains(s.terminal.All(), "--only") {
		t.Error("a second try is offered where it cannot help")
	}
}

func TestNothingCanBeRestoredWithoutTheJob(t *testing.T) {
	s := newTestServer(t, 80)
	c := restoreCommand{screen: s.screen, server: restoreServer{ready: func() error { return &refused{text: "Nothing can be restored here."} }}}
	if got := c.run(context.Background()); got != 1 {
		t.Errorf("the command ends with %d", got)
	}
	said(t, s.terminal.All(), "✗ Nothing can be restored here.")
}

func TestTheOptionsOfRestore(t *testing.T) {
	for _, tc := range []struct {
		args []string
		want restoreOptions
	}{
		{nil, restoreOptions{}},
		{[]string{"a.age", "--yes"}, restoreOptions{file: "a.age", yes: true}},
		{[]string{"--yes", "a.age"}, restoreOptions{file: "a.age", yes: true}},
		{[]string{"--only", "geo", "--only=-x", "--only=geo"}, restoreOptions{only: []string{"geo", "-x"}}},
		{[]string{"--stop"}, restoreOptions{stop: true}},
	} {
		got, err := parseRestore(tc.args)
		if err != nil || got.file != tc.want.file || got.yes != tc.want.yes || got.stop != tc.want.stop || !slices.Equal(got.only, tc.want.only) {
			t.Errorf("%q is read as %+v, %v", tc.args, got, err)
		}
	}
	for _, args := range [][]string{{"a", "b"}, {""}, {"--only="}, {"--only"}, {"--stop", "--yes"}, {"--stop", "a"}, {"--other"}, {"-h"}, {"--only=" + strings.Repeat("a", 64)}} {
		if got, err := parseRestore(args); err == nil || err.Error() != restoreUsage {
			t.Errorf("%q is read as %+v, %v", args, got, err)
		}
	}
}

func TestANameInACommandIsOneWord(t *testing.T) {
	screen := func(locale string) *termui.Screen {
		env := map[string]string{"LANG": locale}
		return termui.New(nil, &bytes.Buffer{}, func() (int, int) { return 80, 24 }, func(name string) string { return env[name] })
	}
	for _, tc := range []struct{ name, letters, plain string }{
		{"shop", "shop", "shop"}, {"my shop", "'my shop'", "'my shop'"}, {"it's", `'it'\''s'`, `'it'\''s'`}, {"$(reboot)", "'$(reboot)'", "'$(reboot)'"}, {"-x", "'-x'", "'-x'"},
		{"a\nb\\c'd", `$'a\x0ab\x5cc\x27d'`, `$'a\x0ab\x5cc\x27d'`}, {"a\x1b[2Jb", `$'a\x1b[2Jb'`, `$'a\x1b[2Jb'`}, {"a\u202eb", `$'a\xe2\x80\xaeb'`, `$'a\xe2\x80\xaeb'`},
		{"größe", "'größe'", `$'gr\xc3\xb6\xc3\x9fe'`}, {"店", "'店'", `$'\xe5\xba\x97'`},
	} {
		if got := shellName(tc.name, screen("C.UTF-8").Shows); got != tc.letters {
			t.Errorf("%q becomes %s, not %s", tc.name, got, tc.letters)
		}
		if got := shellName(tc.name, screen("C").Shows); got != tc.plain {
			t.Errorf("where only ASCII is shown %q becomes %s, not %s", tc.name, got, tc.plain)
		}
	}
}

func TestTheWordsForNumbers(t *testing.T) {
	for _, tc := range []struct{ got, want string }{
		{sizeText(0), "0 B"}, {sizeText(1 << 30), "1 GB"}, {sizeText(1288490188), "1.2 GB"}, {sizeText(-5), "0 B"},
		{roomText(9<<30, 1<<30), "9 GB are needed, 1 GB is free"},
		{countText(1, "database"), "1 database"}, {countText(0, "user"), "0 users"}, {countText(1234567, "key"), "1,234,567 keys"}, {numberText(999), "999"}, {numberText(1000), "1,000"},
		{timeText(59 * time.Second), "59s"}, {timeText(400 * time.Second), "6m 40s"}, {timeText(3900 * time.Second), "1h 05m"}, {timeText(-time.Hour), "0s"},
		{listText([]string{"a"}), "a"}, {listText([]string{"a", "b"}), "a and b"}, {listText([]string{"a", "b", "c"}), "a, b and c"}, {listText([]string{"a", "b", "c", "d", "e"}), "a, b, c and 2 more"},
	} {
		if tc.got != tc.want {
			t.Errorf("%q instead of %q", tc.got, tc.want)
		}
	}
}

func TestTheOrderIsForRootAlone(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no such rights")
	}
	s := newTestServer(t, 80)
	s.begin()
	s.answer("Password of the file", filePassword)
	s.answer("Password of admin", oldPassword)
	s.wait("Cancel")
	s.types("\r")
	s.ordered()
	for name, want := range map[string]fs.FileMode{"": 0o700 | fs.ModeDir, "order.json": 0o600, "shown.json": 0o600, "files": 0o700 | fs.ModeDir, "files/contents.json": 0o600, "files/redis.rdb": 0o600} {
		info, err := os.Stat(filepath.Join(s.folder(), name))
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode() != want {
			t.Errorf("%q has the rights %s", name, info.Mode())
		}
	}
	hash, _ := oldHash()
	kept, err := os.ReadFile(filepath.Join(s.folder(), "shown.json"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(kept), hash) {
		t.Error("the hash of the password is kept for the next window")
	}
	s.stop()
	s.end(130)
}
