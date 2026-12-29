package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/termui"
)

// output is a file into which the command writes while the test reads it.
type output struct {
	mu   sync.Mutex
	text []byte
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.text = append(o.text, p...)
	return len(p), nil
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return string(o.text)
}

// plain takes the terminal away. What comes on standard input are answers.
func (s *testServer) plain(answers string) *output {
	out := &output{}
	s.screen = termui.New(nil, out, nil, testEnvironment)
	s.answers = answers
	return out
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
  Redis             8.8.2 in the file, 8.2.9 here, is changed to 8.12
  Room              9 GB are needed, 71 GB are free

  ! The databases need extensions whose code can do anything
    on this server.
  Extension         plpython3u is used, for blog

  Your account      admin comes along, with its password

  + Everything is back                                6m 40s

  Sign in with the name and password of your old server:
  http://203.0.113.10:8989

  Still to do       domain, access from other computers, API keys, second step,
                    alerts, copies away from this server, times of the backups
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
	s.over(order.ID, func(run *backupwork.RestoreRun) {
		run.Databases, run.Parts = outcomes(nil), notHere(backupwork.StepAccount, backupwork.FailedNotStarted, "")
	})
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
		"no file":            {err: fs.ErrNotExist, says: "There is no backup file here. Choose it in the browser, name it, or bring back a copy that another server has sent: sudo /opt/redgres/current/redgres restore FILE sudo /opt/redgres/current/redgres backup fetch"},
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
		s.owned = present != ""
		s.over(s.order().ID, func(run *backupwork.RestoreRun) {
			run.Databases, run.Parts = outcomes(nil), notHere(backupwork.StepAccount, backupwork.FailedNotStarted, "")
		})
		s.end(0)
		said(t, s.terminal.All(), "✓ Everything is back, except your old account 6m 40s", "! Your old account did not come along: its password was not typed, or did not fit.")
		if present == "" {
			said(t, s.terminal.All(), "Create your account. The link works once, for the next 30 minutes: "+testLink)
		} else {
			said(t, s.terminal.All(), "Sign in with the account bob of this server: http://203.0.113.10:8989")
		}
	}
}

// What fails after the databases takes nothing back, so somebody has to be told, and has to
// come into the console in another way.
func TestAPartThatDidNotComeAlongIsNamedWithTheWayOn(t *testing.T) {
	for name, tc := range map[string]struct {
		parts []backupwork.Outcome
		owned bool
		says  []string
		not   string
	}{
		"the account, and the one of this server stays": {notHere(backupwork.StepAccount, backupwork.FailedInternal, ""), true, []string{
			"✓ Everything is back, except your old account 6m 40s", "! Your old account did not come along: the log says why.",
			"Sign in with the account root1 of this server: http://203.0.113.10:8989 If you do not have its password, this command makes a new one: sudo /opt/redgres/current/redgres create-owner --generate --replace --sqlite-path /var/lib/redgres/redgres.db"}, "your old server"},
		"the account, and another was made": {notHere(backupwork.StepAccount, backupwork.FailedNotAllowed, "bob"), true, []string{
			"! Your old account did not come along: the account bob was made on this server meanwhile.", "Sign in with the account bob of this server: http", "create-owner"}, "root1"},
		"the account, and there is none": {notHere(backupwork.StepAccount, backupwork.FailedInternal, ""), false, []string{
			"! Your old account did not come along: the log says why.", "Create your account. The link works once, for the next 30 minutes: " + testLink}, "create-owner"},
		"the log": {notHere(backupwork.StepRecords, backupwork.FailedDamaged, ""), false, []string{
			"✓ Everything is back, except the old audit log 6m 40s", "! The old audit log did not come along: it is damaged in the file.", "Sign in with the name and password of your old server: http"}, "create-owner"},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t, 200)
			s.plan.PresentOwner = "root1"
			s.begin()
			order := s.goThrough()
			s.owned = tc.owned
			s.over(order.ID, func(run *backupwork.RestoreRun) { run.Databases, run.Parts = outcomes(nil), tc.parts })
			s.end(1)
			said(t, s.terminal.All(), tc.says...)
			_, end, _ := strings.Cut(s.terminal.All(), "Everything is back")
			if strings.Contains(end, tc.not) {
				t.Errorf("%q is in\n%s", tc.not, end)
			}
		})
	}
}

// The old server could not save Redis or the records of Redgres. Root knows it before the
// first question, so it is no failure at the end.
func TestAFileWithoutRedisOrTheRecords(t *testing.T) {
	s := newTestServer(t, 200)
	s.plan.OldOwner, s.plan.RedisKeys, s.plan.RedisUsers = "", 0, 0
	s.plan.Without = []backup.Gap{{Part: backup.PartRedis, Reason: backup.FailureRedisUnavailable}, {Part: backup.PartRecords, Reason: backup.FailureSQLiteBackup}, {Part: "later"}}
	s.plan.Databases[0].Untried = true
	s.begin()
	s.answer("Password of the file", filePassword) // and none of an account, because there is none
	s.wait("Cancel")
	s.types("\r")
	order := s.ordered()
	said(t, s.terminal.All(), ", no Redis",
		"! Redis is not in this file: it did not run or did not answer. The Redis on this server stays empty.",
		"! The records of Redgres are not in this file: they could not be read. Your old account and the old audit log cannot come back.",
		"! The old server did not have enough room to test "+s.plan.Databases[0].Name+".")
	if strings.Contains(s.terminal.All(), "in the file,  here") {
		t.Errorf("an empty version:\n%s", s.terminal.All())
	}
	s.over(order.ID, func(run *backupwork.RestoreRun) {
		run.Databases = outcomes(nil)
		for _, step := range []backupwork.Step{backupwork.StepAccount, backupwork.StepRedis, backupwork.StepRecords} {
			run.Parts = append(run.Parts, notHere(step, backupwork.FailedMissing, "")...)
		}
	})
	s.end(0)
	said(t, s.terminal.All(), "✓ Everything is back, except your old account, 6m 40s Redis and the old audit log",
		"! Redis did not come along: the old server could not save it in this backup.", "! The old audit log did not come along: the old server could not save it in this backup.")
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
		"databases": {backupwork.FailedNotEmpty, "3", nil, "This server is in use: it has 3 databases. Everything can be restored only on an empty server. To bring back single databases, upload the file in the console under Backup and restore."},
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
		"a Redis of their own": {backupwork.FailedUnsupported, "/etc/redgres/redis-compose.yml", nil,
			"The file needs a newer Redis, and Redgres cannot change the one here: /etc/redgres/redis-compose.yml is not as the installer made it. When this server is still empty, remove Redgres here and install it again."},
		"another setting":  {backupwork.FailedUnsupported, "", nil, "The log says why (not_supported)."},
		"a damaged backup": {backupwork.FailedDamaged, "", nil, "The backup in this file is damaged. Take another one from the old server."},
		"no PostgreSQL":    {backupwork.FailedPostgres, "", nil, "PostgreSQL does not answer on this server."},
		"no Redis":         {backupwork.FailedRedis, "", nil, "Redis does not take the data on this server."},
		"no Docker Hub":    {backupwork.FailedRedis, "download", nil, "The file needs a newer Redis, and it could not be downloaded from Docker Hub. Try it again later."},
		"something else":   {"something_new", "", nil, "The log says why (something_new). journalctl -u redgres-restore.service"},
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
  Redis             8.8.2 in the file, 8.2.9 here, is changed to 8.12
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
		skip      []string
		want      string
	}{
		"stopped in the middle":       {all[:2], nil, removing},
		"none came back":              {outcomes(none), nil, removing},
		"too fast to be seen":         {all, nil, "+ Prepared, + Saved passwords, + Redis 48,210 keys, + Users 14, + Databases 5, > Records"},
		"root left all databases out": {outcomes(left), nil, "+ Prepared, + Saved passwords, + Redis 48,210 keys, + Users 14, + Databases 0 of 5, > Records"},
		"none of them could come":     {outcomes(none), []string{"blog", "crm", "geo", "shop", "storefront"}, "+ Prepared, + Saved passwords, + Redis 48,210 keys, + Users 14, + Databases 0 of 5, > Records"},
	} {
		p, databases = progress{shown: shownRestore{Plan: wholePlan(), Skip: tc.skip}}, tc.databases
		states(backupwork.StepDatabases, 1, 5)
		if got := states(backupwork.StepCleaning, 0, 0); got != tc.want {
			t.Errorf("%s: cleaning shows\n%s, not\n%s", name, got, tc.want)
		}
	}
}

func TestARestoreThatStopsSaysWhyAndHowToGoOn(t *testing.T) {
	order := func(t *testing.T, args ...string) (*testServer, backupwork.Order) {
		s := newTestServer(t, 80)
		s.begin(args...)
		return s, s.goThrough()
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
			run.Failed, run.Databases = backupwork.FailedRows, noneOf("extension_missing postgis")
		}, []string{"✗ No database came back, so the restore stopped 6m 40s ! blog, crm, shop and storefront: the tables did not have the rows of the backup. ! geo: it needs the extension postgis. Install it sudo apt-get install postgresql-18-postgis-3", empty}},
		// Databases were back, and then something else ended it.
		"no PostgreSQL": {func(run *backupwork.RestoreRun) {
			run.Failed, run.Databases = backupwork.FailedPostgres, []backupwork.Outcome{{Name: "geo", Failed: backupwork.FailedExtension, Detail: "postgis"}, {Name: "shop", Failed: backupwork.FailedNotStarted}}
		}, []string{"✗ The restore stopped 6m 40s PostgreSQL does not answer on this server. ! geo could not come back: it needs the extension postgis. Install it sudo apt-get install postgresql-18-postgis-3 What it had made", empty}},
		"no PostgreSQL for a database, and then for all": {func(run *backupwork.RestoreRun) {
			run.Failed, run.Databases = backupwork.FailedPostgres, []backupwork.Outcome{{Name: "geo", Failed: backupwork.FailedPostgres}}
		}, []string{"✗ The restore stopped 6m 40s PostgreSQL does not answer on this server.", empty}},
	} {
		t.Run(name, func(t *testing.T) {
			s, o := order(t)
			s.over(o.ID, tc.change)
			s.end(1)
			said(t, s.terminal.All(), append(tc.says, "Full log journalctl -u redgres-restore.service")...)
		})
	}

	// The first name of the list decides why it ended, but not whether another try helps.
	for failed, says := range map[string]string{
		"extension_missing postgis": empty + " Full log",
		backupwork.FailedOldStrings: "What it had made was removed, and this server is empty again. The same command can bring back the rest without these databases: sudo /opt/redgres/current/redgres restore Full log",
	} {
		t.Run("old strings, and "+failed, func(t *testing.T) {
			s, o := order(t)
			s.over(o.ID, func(run *backupwork.RestoreRun) {
				run.Failed, run.Databases = backupwork.FailedOldStrings, noneOf(failed)
				for i := range run.Databases {
					if run.Databases[i].Failed == backupwork.FailedRows {
						run.Databases[i].Failed = backupwork.FailedOldStrings
					}
				}
			})
			s.end(1)
			said(t, s.terminal.All(), "they have the old setting standard_conforming_strings = off", says)
		})
	}

	t.Run("and the same command", func(t *testing.T) {
		s, o := order(t)
		s.over(o.ID, func(run *backupwork.RestoreRun) {
			run.Failed, run.Databases = backupwork.FailedRows, []backupwork.Outcome{{Name: "geo", Failed: backupwork.FailedNotStarted}, {Name: "shop", Failed: backupwork.FailedRows}}
		})
		s.end(1)
		again := newTestServer(t, 80)
		again.dir = s.dir
		again.before()
		again.begin()
		again.answer("Password of admin", "")
		again.wait("Cancel")
		// Root had left geo out, so nobody knows whether that one fails.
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

	t.Run("and every database failed", func(t *testing.T) {
		s, o := order(t)
		s.over(o.ID, func(run *backupwork.RestoreRun) {
			run.Failed, run.Databases = backupwork.FailedRows, noneOf(backupwork.FailedRows)
		})
		s.end(1)
		again := newTestServer(t, 80)
		again.dir = s.dir
		again.before()
		again.begin()
		again.answer("Password of admin", "")
		again.wait("Cancel")
		said(t, again.terminal.All(), "! These failed the last time: blog, crm, geo, shop and storefront. Restore › Restore now Restore without blog, crm, geo and 2 more they failed the last time")
		again.stop()
		again.end(130)
	})

	// What cannot help is not offered.
	for name, tc := range map[string]struct {
		failed, detail, says string
		file                 bool // root named it
	}{
		"an account of this server": {backupwork.FailedNotAllowed, "bob", "The account bob was made on this server meanwhile. Nothing was changed. The same command shows that account and asks: sudo /opt/redgres/current/redgres restore Full log", false},
		"no opened files":           {backupwork.FailedMissing, "", "The opened files are not here any more. What it had made was removed, and this server is empty again. This opens the file once more: sudo /opt/redgres/current/redgres restore Full log", false},
		"no opened files of root":   {backupwork.FailedMissing, "", "This opens the file once more: sudo /opt/redgres/current/redgres restore {file} Full log", true},
		"a damaged backup":          {backupwork.FailedDamaged, "", "Take another one from the old server. What it had made was removed, and this server is empty again. Full log", false},
	} {
		t.Run(name, func(t *testing.T) {
			var args []string
			s := newTestServer(t, 400)
			if tc.file {
				args = []string{s.sent}
			}
			s.begin(args...)
			s.over(s.goThrough().ID, func(run *backupwork.RestoreRun) { run.Failed, run.Detail = tc.failed, tc.detail })
			s.end(1)
			said(t, s.terminal.All(), strings.Replace(tc.says, "{file}", shellName(s.sent, s.screen.Shows), 1))
		})
	}
}

func TestACommandAboutAnotherFileDoesNotShowTheOneThatRuns(t *testing.T) {
	s := newTestServer(t, 80)
	s.begin(s.sent)
	order := s.goThrough()
	s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepUsers })
	body, err := lockedBackup()
	if err != nil {
		t.Fatal(err)
	}
	changed := slices.Clone(body)
	changed[len(changed)-1] ^= 1
	other, same := filepath.Join(s.dir, "other.age"), filepath.Join(s.dir, "same.age")
	s.put(other, append([]byte("another head"), changed...))
	s.put(same, body)
	for _, args := range [][]string{{other}, {"--yes", filepath.Join(s.dir, "none.age"), "--only=nothere"}, {same, "--only=shop"}, {"--only=shop"}} {
		second := newTestServer(t, 80)
		second.dir = s.dir
		out := second.terminal.All
		if slices.Contains(args, "--yes") {
			out = second.plain("").String
		}
		second.begin(args...)
		second.end(1)
		said(t, out(), "A restore is running here already, from db1, 25 Dec 2026, 14:05 UTC. This one did not begin. This shows the one that is running: sudo /opt/redgres/current/redgres restore",
			"This ends it and removes what it has made: sudo /opt/redgres/current/redgres restore --stop")
	}
	// The command that began it, once more.
	for _, args := range [][]string{{same}, nil} {
		second := newTestServer(t, 80)
		second.dir = s.dir
		second.begin(args...)
		second.wait("⠋ Users")
		second.stop()
		second.end(130)
	}
	s.stop()
	s.end(130)
}

func TestADatabaseThatTheOldServerCouldNotSaveIsNamedBeforeTheOrder(t *testing.T) {
	s := newTestServer(t, 80)
	s.plan.Databases = append(s.plan.Databases, backupwork.PlannedDatabase{Name: "wiki", Failed: backupwork.FailedMissing})
	s.begin()
	order := s.goThrough()
	said(t, s.terminal.All(), "Contains 5 databases, ", "! wiki cannot come back here: the old server could not save it in this backup. All others are restored.")
	if !slices.Equal(order.Skip, []string{"wiki"}) {
		t.Errorf("the order is %+v", order)
	}
	s.over(order.ID, func(run *backupwork.RestoreRun) {
		run.Databases = append(outcomes(nil), backupwork.Outcome{Name: "wiki", Failed: backupwork.FailedMissing})
	})
	s.end(0)
	said(t, s.terminal.All(), "Everything is back, except wiki ", "! wiki did not come back: the old server could not save it in this backup.")
	if strings.Contains(s.terminal.All(), "--only") {
		t.Error("a command is offered that cannot bring it")
	}
}

// That is no failure, but the old server has something that is nowhere else.
func TestADatabaseThatOnlyTheOldServerHasIsNamed(t *testing.T) {
	for name, tc := range map[string]struct {
		more []backupwork.Outcome
		says []string
	}{
		"alone": {[]backupwork.Outcome{{Name: "legacy", Failed: backupwork.FailedOutside}}, []string{"✓ Everything in the file is back 6m 40s",
			"! legacy did not come back: it was made without Redgres or could not be described, so it is only on the old server and not in the file."}},
		"two, and one that could not be saved": {[]backupwork.Outcome{{Name: "wiki", Failed: backupwork.FailedMissing}, {Name: "legacy", Failed: backupwork.FailedOutside}, {Name: "metrics", Failed: backupwork.FailedOutside}}, []string{
			"✓ Everything is back, except wiki, legacy and 6m 40s metrics", "! wiki did not come back: the old server could not save it in this backup.",
			"! legacy and metrics did not come back: they were made without Redgres or could not be described, so they are only on the old server and not in the file."}},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t, 200)
			var names []string
			for _, one := range tc.more {
				names = append(names, one.Name)
				s.plan.Databases = append(s.plan.Databases, backupwork.PlannedDatabase{Name: one.Name, Failed: one.Failed})
			}
			s.begin()
			order := s.goThrough()
			said(t, s.terminal.All(), "Contains 5 databases, ", "cannot come back here: ", " so ", " only on the old server and not in the file. All others are restored.")
			if !slices.Equal(order.Skip, names) {
				t.Errorf("the order is %+v", order)
			}
			s.over(order.ID, func(run *backupwork.RestoreRun) { run.Databases = append(outcomes(nil), tc.more...) })
			s.end(0)
			said(t, s.terminal.All(), tc.says...)
			for _, no := range []string{"--only", "The opened files stay"} {
				if strings.Contains(s.terminal.All(), no) {
					t.Errorf("%q is offered, and nothing in the file can help", no)
				}
			}
		})
	}
}

func TestTheNameOfEachDatabaseThatStaysAwayIsSaid(t *testing.T) {
	s := newTestServer(t, 80)
	s.plan.Databases = nil
	var names []string
	for i := range 23 {
		d := backupwork.PlannedDatabase{Name: fmt.Sprintf("customer_with_a_long_name_%02d", i)}
		if i > 0 {
			d.Failed, d.Detail = backupwork.FailedUnsupported, "de_DE.utf8"
			names = append(names, d.Name)
		}
		s.plan.Databases = append(s.plan.Databases, d)
	}
	s.begin()
	order := s.goThrough()
	text := strings.Join(names[:20], ", ") + " and 2 more "
	said(t, s.terminal.All(), "! "+text+"cannot come back yet: this server does not have the language de_DE.utf8. You can add them later. All others are restored.")
	s.over(order.ID, func(run *backupwork.RestoreRun) {
		for _, d := range s.plan.Databases {
			run.Databases = append(run.Databases, backupwork.Outcome{Name: d.Name, Failed: d.Failed, Detail: d.Detail})
		}
	})
	s.end(0)
	said(t, s.terminal.All(), "! "+text+"did not come back: this server does not have the language de_DE.utf8.")
}

func TestARoomThatIsTooSmall(t *testing.T) {
	before := roomEvery
	roomEvery = 100 << 10
	t.Cleanup(func() { roomEvery = before })
	for name, tc := range map[string]struct {
		room func() int64
		says string
	}{
		"before it is unlocked": {func() int64 { return diskReserve }, "There is not enough room: 1 GB is needed, 1 GB is free."},
		"while it is unlocked": {func() func() int64 {
			looks := 0
			return func() int64 {
				if looks++; looks > 1 {
					return diskReserve - 1
				}
				return 71 << 30
			}
		}(), "There is not enough room on the disk."},
	} {
		t.Run(name, func(t *testing.T) {
			s := newTestServer(t, 80)
			s.room = tc.room
			s.begin()
			s.answer("Password of the file", filePassword)
			s.end(1)
			said(t, s.terminal.All(), tc.says)
			s.untouched()
		})
	}
}

func TestACommandWithoutATerminalSaysThatItWaitsAndEnds(t *testing.T) {
	for _, question := range []string{"password of the file", "password of admin on the old server"} {
		s := newTestServer(t, 80)
		out := s.plain("")
		in, answers := io.Pipe()
		s.input = in
		s.begin("--yes")
		if question != "password of the file" {
			if _, err := io.WriteString(answers, filePassword+"\n"); err != nil {
				t.Fatal(err)
			}
		}
		for end := time.Now().Add(20 * time.Second); !strings.Contains(strings.Join(strings.Fields(out.String()), " "), "Waiting on standard input for the "+question+"."); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatalf("it waits for the %s without a word:\n%s", question, out)
			}
		}
		s.stop()
		s.end(130)
		said(t, out.String(), "Nothing was changed.")
		s.untouched()
		_ = answers.Close()
	}
}

// Found on AlmaLinux 9: the command named pgvector, and only after its package was there
// PostGIS, whose package did not install without the repository CRB.
func TestAllMissingExtensionsAreNamedAtOnceWithOneCommand(t *testing.T) {
	missing := map[string][]string{"trip": {"vector", "postgis_topology", "My Own", "postgis", "pg_cron"}, "crm": {"vector"}, "geo": {"vector", "postgis"}, "shop": {"postgis", "vector"}, "wiki": {"My Own", "postgis"}, "blog": {"My Own"}}
	begin := func(t *testing.T, cols int, system string, names ...string) *testServer {
		s := newTestServer(t, cols)
		s.plan.Postgres.Here = "19.0"
		s.install = func(ctx context.Context, extensions []string, major string) (string, []string, []string) {
			return installExtensions(ctx, hostsystem.RHEL, system, extensions, major)
		}
		s.plan.Databases = []backupwork.PlannedDatabase{{Name: "storefront"}}
		for _, name := range names {
			s.plan.Databases = append(s.plan.Databases, backupwork.PlannedDatabase{Name: name, Failed: backupwork.FailedExtension, Detail: missing[name][0], MissingExtensions: missing[name]})
		}
		return s
	}
	over := func(s *testServer, order backupwork.Order) {
		s.over(order.ID, func(run *backupwork.RestoreRun) {
			for _, d := range s.plan.Databases {
				run.Databases = append(run.Databases, backupwork.Outcome{Name: d.Name, Failed: d.Failed, Detail: d.Detail, MissingExtensions: d.MissingExtensions})
			}
		})
	}
	block := func(s *testServer) string {
		text := s.terminal.All()
		from := strings.LastIndex(text, "  ! ")
		if at := strings.Index(text, " did not come back:"); at >= 0 {
			from = strings.LastIndex(text[:at], "\n") + 1
		}
		text = text[from:]
		return text[:strings.Index(text, "\n\n")+1]
	}

	t.Run("one database", func(t *testing.T) {
		s := begin(t, 80, "9", "geo")
		s.begin()
		order := s.goThrough()
		said(t, s.terminal.All(), "! geo cannot come back yet: it needs the extensions vector and postgis. You can add it later. All others are restored.")
		over(s, order)
		s.end(0)
		if got, want := block(s), `  ! geo did not come back: it needs the extensions vector
    and postgis.
  Install them      sudo dnf --enablerepo=crb install pgvector_19 postgis37_19
  Then add it       sudo /opt/redgres/current/redgres restore --only=geo
`; got != want {
			t.Errorf("it shows\n%s\ninstead of\n%s", got, want)
		}
	})
	// AlmaLinux 10 has CRB turned on.
	t.Run("on AlmaLinux 10", func(t *testing.T) {
		s := begin(t, 80, "10", "geo")
		s.begin()
		over(s, s.goThrough())
		s.end(0)
		said(t, s.terminal.All(), "Install them sudo dnf install pgvector_19 postgis37_19 Then add it")
	})
	// Each has its own reason and its own command, and those that need the same stand together.
	t.Run("several databases", func(t *testing.T) {
		s := begin(t, 120, "9", "blog", "crm", "geo", "shop", "wiki")
		s.begin()
		order := s.goThrough()
		said(t, s.terminal.All(), "! blog cannot come back yet: it needs the extension My Own. You can add it later.",
			"! crm cannot come back yet: it needs the extension vector. You can add it later.",
			"! geo and shop cannot come back yet: they need the extensions vector and postgis. You can add them later.",
			"! wiki cannot come back yet: it needs the extensions My Own and postgis. You can add it later. All others are restored.")
		over(s, order)
		s.end(0)
		if got, want := block(s), `  ! blog did not come back: it needs the extension My Own.
  By hand           My Own. Redgres knows no package for it.
  Then add it       sudo /opt/redgres/current/redgres restore --only=blog
  ! crm did not come back: it needs the extension vector.
  Install it        sudo dnf install pgvector_19
  Then add it       sudo /opt/redgres/current/redgres restore --only=crm
  ! geo and shop did not come back: they need the extensions
    vector and postgis.
  Install them      sudo dnf --enablerepo=crb install pgvector_19 postgis37_19
  Then add them     sudo /opt/redgres/current/redgres restore --only=geo --only=shop
  ! wiki did not come back: it needs the extensions My Own
    and postgis.
  Install it        sudo dnf --enablerepo=crb install postgis37_19
  By hand           My Own. Redgres knows no package for it.
  Then add it       sudo /opt/redgres/current/redgres restore --only=wiki
`; got != want {
			t.Errorf("it shows\n%s\ninstead of\n%s", got, want)
		}
	})
	// Lists that do not answer say nothing about a package: it can be there all the same.
	t.Run("without an answer of the package lists", func(t *testing.T) {
		s := begin(t, 120, "9", "crm", "trip")
		s.install = func(_ context.Context, extensions []string, major string) (string, []string, []string) {
			ctx, cancel := context.WithCancel(t.Context())
			cancel()
			return installExtensions(ctx, hostsystem.RHEL, "9", extensions, major)
		}
		s.begin()
		over(s, s.goThrough())
		s.end(0)
		if got, want := block(s), `  ! crm did not come back: it needs the extension vector.
  Install it        sudo dnf install pgvector_19
  Then add it       sudo /opt/redgres/current/redgres restore --only=crm
  ! trip did not come back: it needs the extensions vector,
    postgis_topology, My Own, postgis and pg_cron.
  Install them      sudo dnf --enablerepo=crb install pgvector_19 postgis37_19
  By hand           My Own. Redgres knows no package for it.
  Not known yet     postgis_topology and pg_cron. The package lists of this server did not answer. The next restore
                    looks again if they are still missing.
  Then add it       sudo /opt/redgres/current/redgres restore --only=trip
`; got != want {
			t.Errorf("it shows\n%s\ninstead of\n%s", got, want)
		}
	})
	t.Run("when nothing came back", func(t *testing.T) {
		s := begin(t, 120, "9", "geo")
		s.plan.Databases = s.plan.Databases[1:]
		s.begin()
		s.over(s.goThrough().ID, func(run *backupwork.RestoreRun) {
			run.Failed, run.Detail, run.MissingExtensions = backupwork.FailedExtension, "vector", missing["geo"]
			run.Databases = []backupwork.Outcome{{Name: "geo", Failed: backupwork.FailedExtension, Detail: "vector", MissingExtensions: missing["geo"]}}
		})
		s.end(1)
		said(t, s.terminal.All(), "✗ No database came back, so the restore stopped 6m 40s ! geo: it needs the extensions vector and postgis. Install them sudo dnf --enablerepo=crb install pgvector_19 postgis37_19 What it had made")
	})
	t.Run("very many", func(t *testing.T) {
		var names []string
		for i := range 30 {
			names = append(names, fmt.Sprintf("Own %02d", i))
		}
		missing["many"] = names
		s := begin(t, 120, "9", "many")
		s.begin()
		s.answer("Password of the file", filePassword)
		s.answer("Password of admin", oldPassword)
		s.wait("Cancel")
		said(t, s.terminal.All(), "it needs the extensions "+strings.Join(names[:29], ", ")+" and Own 29. You can add it later.")
		s.stop()
		s.end(130)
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
		if !s.single {
			t.Error("the server is asked whether it can take everything")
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
	t.Run("one that still needs two extensions", func(t *testing.T) {
		s := begin(t, func(s *testServer) {
			s.plan = without(s.plan, "geo", backupwork.FailedExtension, "vector")
			i := slices.IndexFunc(s.plan.Databases, func(d backupwork.PlannedDatabase) bool { return d.Name == "geo" })
			s.plan.Databases[i].MissingExtensions = []string{"vector", "postgis"}
			s.install = func(ctx context.Context, extensions []string, major string) (string, []string, []string) {
				return installExtensions(ctx, hostsystem.RHEL, "9", extensions, major)
			}
		}, "--only=geo")
		s.end(1)
		said(t, s.terminal.All(), "! geo cannot come back yet: it needs the extensions vector and postgis. Install them sudo dnf --enablerepo=crb install pgvector_18 postgis37_18 Then add it sudo /opt/redgres/current/redgres restore --only=geo")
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
	t.Run("before the file was restored", func(t *testing.T) {
		s := newTestServer(t, 400)
		s.begin(s.sent, "--only=shop")
		s.answer("Password of the file", filePassword)
		s.end(1)
		said(t, s.terminal.All(), "PostgreSQL on this server was not restored from this file, and single databases are only added after that. This restores all of it: sudo /opt/redgres/current/redgres restore "+shellName(s.sent, s.screen.Shows))
		s.untouched()
	})
	// Without a name the command would only show the end of the last one again.
	t.Run("on another PostgreSQL than the one it was restored on", func(t *testing.T) {
		s := begin(t, func(s *testServer) { s.plan.Restored = false }, "--only=geo")
		s.end(1)
		said(t, s.terminal.All(), "This restores all of it: sudo /opt/redgres/current/redgres restore FILE")
	})
	t.Run("one that only the old server has", func(t *testing.T) {
		s := fromFile(t, 200, backupwork.FailedOutside)
		s.begin(s.sent)
		s.answer("Password of the file", filePassword)
		s.end(1)
		said(t, s.terminal.All(), "! geo cannot come back here: it was made without Redgres or could not be described, so it is only on the old server and not in the file.", "✗ Everything in this file is on this server already.")
	})
	t.Run("one that failed", func(t *testing.T) {
		s := begin(t, nil, "--only=geo")
		s.wait("Cancel")
		s.types("\r")
		s.over(s.ordered().ID, func(run *backupwork.RestoreRun) { run.Failed = backupwork.FailedPostgres })
		s.end(1)
		said(t, s.terminal.All(), "PostgreSQL does not answer on this server. What it had made was removed. The same command tries it again: sudo /opt/redgres/current/redgres restore --only=geo")
		again := newTestServer(t, 80)
		again.dir, again.plan = s.dir, s.plan
		again.before()
		again.begin()
		again.wait("Cancel")
		said(t, again.terminal.All(), "Adding geo did not work the last time. This file was restored here already. This adds what is missing. From")
		if strings.Contains(again.terminal.All(), "nothing of it is left") || !again.single {
			t.Error("a server with everything on it is called empty")
		}
		again.stop()
		again.end(130)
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
  › Ask for each one
    Use all of them`)
	s.types("\r")
	s.wait("! blog and crm need the extension plpython3u. Its code can\n    do anything on this server. Use it only when you know\n    it.")
	s.wait("  plpython3u\n  › Leave it out   and blog and crm too\n    Use it")
	s.types("2")
	s.wait("! crm needs the extension dblink. Its code can do anything\n    on this server. It comes with PostgreSQL.")
	s.wait("  dblink\n  › Use it\n    Leave it out   and crm too")
	s.types("2")
	s.answer("Password of admin", "")
	s.wait("Cancel")
	said(t, s.terminal.All(), "Extension plpython3u is used, for blog Left out crm, because of dblink")
	s.types("\r")
	if order := s.ordered(); !slices.Equal(order.Extensions, []string{"plpython3u"}) || !slices.Equal(order.Skip, []string{"crm"}) {
		t.Errorf("the order is %+v", order)
	}
	s.stop()
	s.end(130)
}

func TestADatabaseThatStaysAwayNeedsNoOtherAnswer(t *testing.T) {
	s := newTestServer(t, 80)
	s.plan.Databases[0].Approve = []string{"pg_cron"}
	s.plan.Databases[3].Approve = []string{"plpython3u", "dblink", "pg_cron"}
	s.begin()
	s.answer("Password of the file", filePassword)
	s.wait("› Ask for each one")
	s.types("\r")
	s.wait("  pg_cron\n  › Leave it out")
	s.types("2")
	s.wait("  plpython3u\n  › Leave it out")
	s.types("\r")
	s.answer("Password of admin", "")
	s.wait("Cancel")
	said(t, s.terminal.All(), "Extension pg_cron is used, for blog Left out shop, because of plpython3u Your account")
	s.types("\r")
	if order := s.ordered(); !slices.Equal(order.Extensions, []string{"pg_cron"}) || !slices.Equal(order.Skip, []string{"shop"}) {
		t.Errorf("the order is %+v", order)
	}
	s.stop()
	s.end(130)
}

func TestSeveralExtensionsAreOneQuestion(t *testing.T) {
	s := newTestServer(t, 80)
	s.plan.Databases[0].Approve = []string{"pageinspect"}
	s.plan.Databases[1].Approve = []string{"dblink"}
	s.begin()
	s.answer("Password of the file", filePassword)
	s.wait("They come with PostgreSQL:")
	s.wait("› Use all of them")
	s.types("\r")
	s.answer("Password of admin", "")
	s.wait("Cancel")
	said(t, s.terminal.All(), "Extension pageinspect is used, for blog Extension dblink is used, for crm Your account")
	s.types("\r")
	if order := s.ordered(); !slices.Equal(order.Extensions, []string{"pageinspect", "dblink"}) || len(order.Skip) > 0 {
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

func TestOtherWorkThatTheRestoreWaitsForIsNamed(t *testing.T) {
	s := newTestServer(t, 80)
	s.otherWork.Store(true)
	s.begin()
	s.answer("Password of the file", filePassword)
	s.answer("Password of admin", "")
	s.wait("Cancel")
	s.types("\r")
	s.wait("Other work")
	said(t, s.terminal.All(), "Other work on this server has to end first, such as an installation or an update. Then the restore begins by itself.")
	// It can be an update, and that must not be cut off.
	if strings.Contains(s.terminal.All(), "Ctrl+C") {
		t.Error("somebody is told to end the other work")
	}
	s.is(s.order().ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepUsers })
	s.wait("⠋ Users")
	for end := time.Now().Add(5 * time.Second); strings.Contains(s.terminal.All(), "Other work"); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatal("the note about other work stays")
		}
	}
	s.stop()
	s.end(130)
}

// tellSoon does not wait a minute until the command says what the restore waits for.
func tellSoon(t *testing.T, after time.Duration) {
	before := blockedAfter
	blockedAfter = after
	t.Cleanup(func() { blockedAfter = before })
}

func TestAFullDiskIsNamedForAsLongAsItIsFull(t *testing.T) {
	tellSoon(t, 30*time.Millisecond)
	const steps = `
  ✓ Prepared
  ✓ Saved passwords
  ✓ Redis           48,210 keys
  ⠋ Users           3 of 14
    Databases
    Your account

`
	const narrow = steps + `  ! The disk of this server is full. The restore goes on
    by itself when there is room.

  Make room first. Then this ends it and removes what it
  has made:
  sudo /opt/redgres/current/redgres restore --stop

  You can close this window.                        6m 40s
`
	const wide = steps + `  ! The disk of this server is full. The restore goes on by
    itself when there is room.

  Make room first. Then this ends it and removes what it has
  made:
  sudo /opt/redgres/current/redgres restore --stop

  You can close this window.                          6m 40s
`
	for cols, want := range map[int]string{60: narrow, 80: wide, 120: wide} {
		s := newTestServer(t, cols)
		s.begin()
		order := s.goThrough()
		s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step, run.Done, run.Total = backupwork.StepUsers, 2, 14 })
		s.wait("The restore goes on.")
		s.full.Store(true)
		s.wait("The disk of this server is full.")
		if got := s.steady(); !strings.HasSuffix(got, want) {
			t.Errorf("at %d columns the screen shows\n%s\ninstead of\n%s", cols, got, want)
		}
		s.full.Store(false)
		for end := time.Now().Add(20 * time.Second); strings.Contains(s.terminal.All(), "is full"); time.Sleep(time.Millisecond) {
			if time.Now().After(end) {
				t.Fatal("the note about the disk stays")
			}
		}
		s.full.Store(true)
		s.wait("The disk of this server is full.")
		s.stop()
		s.end(130)
		said(t, s.terminal.All(), "! The disk of this server is full. The restore goes on by itself when there is room. "+
			"Make room first. Then this shows it again: sudo /opt/redgres/current/redgres restore This ends it and removes what it has made: sudo /opt/redgres/current/redgres restore --stop")
		s.secretFree()
	}
}

func TestAFullDiskInOtherWindows(t *testing.T) {
	tellSoon(t, 30*time.Millisecond)
	s := newTestServer(t, 80)
	s.full.Store(true)
	out := s.plain(filePassword + "\n" + oldPassword + "\n")
	s.begin("--yes")
	order := s.ordered()
	s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepUsers })
	for end := time.Now().Add(20 * time.Second); !strings.Contains(out.String(), "--stop"); time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			t.Fatalf("the disk is not named:\n%s", out)
		}
	}
	other := newTestServer(t, 80)
	other.dir = s.dir
	other.full.Store(true)
	other.begin("--stop")
	other.wait("The disk of this server is full.")
	said(t, other.terminal.All(), "! The disk of this server is full. When there is room, the restore ends by itself, and what it has made is removed. You can close this window.")
	if strings.Contains(other.terminal.All(), "goes on") {
		t.Errorf("a restore that ends does not go on:\n%s", other.terminal.All())
	}
	s.over(order.ID, func(run *backupwork.RestoreRun) { run.Failed = backupwork.FailedStopped })
	other.end(0)
	s.end(1)
	said(t, out.String(), "! The disk of this server is full. The restore goes on by itself when there is room. "+
		"Make room first. Then this ends it and removes what it has made: sudo /opt/redgres/current/redgres restore --stop")
	if got := strings.Count(out.String(), "is full"); got != 1 {
		t.Errorf("a log says it %d times:\n%s", got, out)
	}
}

func TestAFullDiskIsNotNamedWhileTheRestoreMoves(t *testing.T) {
	tellSoon(t, time.Second)
	s := newTestServer(t, 80)
	s.full.Store(true)
	s.begin()
	order := s.goThrough()
	s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepUsers })
	s.wait("The disk of this server is full.")
	s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepDatabases })
	s.wait("You can close this window. The restore goes on.")
	if all := s.terminal.All(); strings.Contains(all, "is full") {
		t.Errorf("the screen shows\n%s", all)
	}
	// It is taken back, and then nothing of it goes on.
	s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepCleaning })
	s.wait("Removing what was made")
	s.wait("The disk of this server is full.")
	said(t, s.terminal.All(), "! The disk of this server is full. When there is room, the restore ends by itself, and what it has made is removed. You can close this window.")
	if strings.Contains(s.terminal.All(), "goes on") {
		t.Errorf("a restore that ends does not go on:\n%s", s.terminal.All())
	}
	s.stop()
	s.end(130)
}

func TestADiskThatIsFullForAMomentIsNotNamed(t *testing.T) {
	s := newTestServer(t, 80)
	s.full.Store(true)
	s.begin()
	order := s.goThrough()
	s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step = backupwork.StepUsers })
	s.wait("⠋ Users")
	time.Sleep(200 * time.Millisecond)
	if all := s.terminal.All(); strings.Contains(all, "is full") || !strings.Contains(all, "The restore goes on.") {
		t.Errorf("the screen shows\n%s", all)
	}
	s.stop()
	s.end(130)
}

func TestWrongSettingsAreNamedWhileTheRestoreWaitsForThem(t *testing.T) {
	tellSoon(t, 30*time.Millisecond)
	const steps = `
  ✓ Prepared
  ✓ Saved passwords
  ✓ Redis           48,210 keys
  ⠋ Users           3 of 14
    Databases
    Your account

`
	const narrow = steps + `  ! The restore cannot go on because of the settings in
    /etc/redgres/redgres.env. It goes on by itself when
    they are right.

  The log says what is wrong:
  journalctl -u redgres-restore.service

  You can close this window.                        6m 40s
`
	const wide = steps + `  ! The restore cannot go on because of the settings in
    /etc/redgres/redgres.env. It goes on by itself when they
    are right.

  The log says what is wrong:
  journalctl -u redgres-restore.service

  You can close this window.                          6m 40s
`
	for cols, want := range map[int]string{60: narrow, 80: wide, 120: wide} {
		s := newTestServer(t, cols)
		s.begin()
		order := s.goThrough()
		s.is(order.ID, func(run *backupwork.RestoreRun) { run.Step, run.Done, run.Total = backupwork.StepUsers, 2, 14 })
		s.wait("The restore goes on.")
		s.misset.Store(true)
		s.wait("because of the settings")
		if got := s.steady(); !strings.HasSuffix(got, want) {
			t.Errorf("at %d columns the screen shows\n%s\ninstead of\n%s", cols, got, want)
		}
		s.stop()
		s.end(130)
		said(t, s.terminal.All(), "! The restore cannot go on because of the settings in /etc/redgres/redgres.env. It goes on by itself when they are right. The log says what is wrong: journalctl -u redgres-restore.service "+
			"This shows the restore again: sudo /opt/redgres/current/redgres restore This ends it and removes what it has made: sudo /opt/redgres/current/redgres restore --stop")

		other := newTestServer(t, cols)
		other.dir = s.dir
		other.misset.Store(true)
		other.begin("--stop")
		other.wait("because of the settings")
		said(t, other.terminal.All(), "! The restore cannot end because of the settings in /etc/redgres/redgres.env. When they are right, it ends by itself, and what it has made is removed. "+
			"The log says what is wrong: journalctl -u redgres-restore.service You can close this window.")
		if strings.Contains(other.terminal.All(), "goes on") {
			t.Errorf("a restore that ends does not go on:\n%s", other.terminal.All())
		}
		other.misset.Store(false)
		other.wait("The restore ends and removes what it has made.")
		other.stop()
		other.end(130)
	}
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
	other.wait("The restore ends and removes what it has made.")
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
		run.Databases = outcomes(map[string]string{"blog": "dump_refused SHELL TYPE box in app", "crm": "dump_refused SHELL TYPE box in app"})
		run.Databases[3].NewPassword = true
		run.LeftOut = []backupwork.Left{{Kind: "EVENT TRIGGER", Name: "watch", Database: "shop"}, {Kind: "REDIS USER", Name: "backup"}, {Kind: "DEFAULT ACL", Name: "TABLES for ops", Database: "shop"}}
		run.LeftCount, run.Parts = 3, notHere(backupwork.StepAccount, backupwork.FailedNotStarted, "")
	})
	s.end(1)
	said(t, s.terminal.All(), "✓ Everything is back, except your old account, 3 6m 40s things, blog and 1 more",
		"The console opens through SSH only. Run this on your own computer and leave it open: ssh -L 8790:127.0.0.1:8790 root@203.0.113.10",
		"! shop has a new password. The console shows it, and your application needs it. ! 3 things were not restored: event trigger watch in shop, Redis user backup and default rights on tables for ops in shop.",
		"! blog and crm did not come back: they hold something that a project cannot have, shell type box in app.")
	if strings.Contains(s.terminal.All(), "--only") {
		t.Error("a second try is offered where it cannot help")
	}
}

func TestNotEverythingIsBackWhenOneThingWasLeftOut(t *testing.T) {
	s := newTestServer(t, 80)
	s.begin()
	s.over(s.goThrough().ID, func(run *backupwork.RestoreRun) {
		run.Databases = append(outcomes(nil), backupwork.Outcome{Name: "legacy", Failed: backupwork.FailedOutside})
		run.LeftOut, run.LeftCount = []backupwork.Left{{Kind: "EVENT TRIGGER", Name: "watch", Database: "shop"}}, 1
	})
	s.end(1)
	said(t, s.terminal.All(), "✓ Everything is back, except one thing and legacy 6m 40s", "! One thing was not restored: event trigger watch in shop.")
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
