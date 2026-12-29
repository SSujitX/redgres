package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"filippo.io/age"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/backupfile"
	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/termui"
	"github.com/SSujitX/redgres/internal/termui/termtest"
)

const (
	filePassword = "correct horse battery"
	oldPassword  = "the password of the old server"
	sentBackup   = "0123456789abcdef0123456789abcdef"
	testLink     = "http://203.0.113.10:8989/setup#abcdefghijklmnopqrstuvwxyzabcdefghijklmnopq"
)

var madeAt = time.Date(2026, 12, 25, 14, 5, 0, 0, time.UTC)

// lockedBackup is a file as the console makes it, but its password costs no time.
var lockedBackup = sync.OnceValues(func() ([]byte, error) {
	contents := backupwork.Contents{Kind: backupwork.ContentsKind, Version: 1, Backup: sentBackup, MadeAt: madeAt, Tested: "passed"}
	bodies := map[string][]byte{}
	for i, name := range []string{"postgres-0001.dump", "redis.rdb"} {
		body := bytes.Repeat([]byte{byte('a' + i)}, 200<<10)
		sum := sha256.Sum256(body)
		contents.Files = append(contents.Files, backupwork.File{Name: name, Bytes: int64(len(body)), SHA256: hex.EncodeToString(sum[:])})
		bodies[name] = body
	}
	var locked, plain, quick bytes.Buffer
	if err := backupfile.Write(context.Background(), &locked, filePassword, backupfile.Source{Contents: contents, Open: func(name string) (io.ReadCloser, error) {
		return io.NopCloser(bytes.NewReader(bodies[name])), nil
	}}); err != nil {
		return nil, err
	}
	identity, _ := age.NewScryptIdentity(filePassword)
	recipient, _ := age.NewScryptRecipient(filePassword)
	recipient.SetWorkFactor(10)
	opened, err := age.Decrypt(&locked, identity)
	if err == nil {
		_, err = io.Copy(&plain, opened)
	}
	w, encryptErr := age.Encrypt(&quick, recipient)
	if err = errors.Join(err, encryptErr); err != nil {
		return nil, err
	}
	_, err = w.Write(plain.Bytes())
	err = errors.Join(err, w.Close())
	return quick.Bytes(), err
})

var oldHash = sync.OnceValues(func() (string, error) {
	return auth.HashWithParams(oldPassword, auth.Params{Memory: 64, Time: 1, Parallelism: 1, SaltLen: 16, KeyLen: 32})
})

// testServer stands for a new server and for its restore job.
type testServer struct {
	*testing.T
	dir       string
	terminal  *termtest.Terminal
	screen    *termui.Screen
	keys      io.WriteCloser
	answers   string
	input     io.Reader // instead of answers
	questions int       // that were answered

	plan      backupwork.Plan
	planError error
	single    bool   // the last plan was for single databases
	sent      string // path of what the browser sent
	sentError error
	way       setupWay
	owned     bool
	packages  string
	// install takes the place of the fake one, which knows a package only for postgis.
	install   func(ctx context.Context, extensions []string, major string) (string, []string, []string)
	starts    atomic.Int32
	startErr  error
	dead      atomic.Bool
	otherWork atomic.Bool
	full      atomic.Bool
	misset    atomic.Bool
	room      func() int64
	stop      context.CancelFunc
	ended     chan int
}

func wholePlan() backupwork.Plan {
	p := backupwork.Plan{Backup: sentBackup, MadeAt: madeAt, Host: "db1", Tested: "passed", Users: 14, RedisKeys: 48210, RedisUsers: 3,
		Redgres: backupwork.Versions{File: "1.5.0", Here: "1.5.0"}, Postgres: backupwork.Versions{File: "18.7", Here: "18.7"}, Redis: backupwork.Versions{File: "8.8.2", Here: "8.2.9"},
		RedisChanges: true, OldOwner: "admin", NeedBytes: 9 << 30, FreeBytes: 71 << 30}
	for _, name := range []string{"blog", "crm", "geo", "shop", "storefront"} {
		p.Databases = append(p.Databases, backupwork.PlannedDatabase{Name: name, Bytes: 120 << 20})
	}
	return p
}

func without(p backupwork.Plan, name, failed, detail string) backupwork.Plan {
	p.Databases = slices.Clone(p.Databases)
	for i := range p.Databases {
		if p.Databases[i].Name == name {
			p.Databases[i].Failed, p.Databases[i].Detail = failed, detail
		}
	}
	return p
}

// Once for all tests, because some run several commands at the same time.
func init() { followPause = 2 * time.Millisecond }

func newTestServer(t *testing.T, cols int) *testServer {
	t.Helper()
	s := &testServer{T: t, dir: t.TempDir(), room: func() int64 { return 71 << 30 }, terminal: termtest.New(cols, 60), plan: wholePlan(), ended: make(chan int, 1), packages: "postgresql-18-postgis-3",
		way: setupWay{origin: "http://203.0.113.10:8989", local: "http://127.0.0.1:8790", forward: "ssh -L 8790:127.0.0.1:8790 root@203.0.113.10"}}
	body, err := lockedBackup()
	if err != nil {
		t.Fatal(err)
	}
	s.sent = filepath.Join(s.dir, "sent.age")
	s.put(s.sent, body)
	typed, keys := io.Pipe()
	s.keys = keys
	t.Cleanup(func() { _ = keys.Close() })
	s.screen = termui.New(typed, s.terminal, s.terminal.Size, testEnvironment)
	return s
}

func testEnvironment(name string) string {
	return map[string]string{"TERM": "xterm-256color", "LANG": "en_US.UTF-8"}[name]
}

func (s *testServer) put(path string, body []byte) {
	s.Helper()
	if err := os.WriteFile(path, body, 0o600); err != nil {
		s.Fatal(err)
	}
}

func (s *testServer) folder() string { return filepath.Join(s.dir, "state", "private", "everything") }
func (s *testServer) record() string { return filepath.Join(s.dir, "state", "restore.json") }
func (s *testServer) in(name string) string {
	return filepath.Join(s.folder(), filepath.Base(name))
}

func (s *testServer) there(name string) bool {
	_, err := os.Lstat(s.in(name))
	return err == nil
}

// begin runs `redgres restore` with these arguments.
func (s *testServer) begin(args ...string) {
	s.Helper()
	options, err := parseRestore(args)
	if err != nil {
		s.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(s.folder()), 0o700); err != nil {
		s.Fatal(err)
	}
	ctx, stop := context.WithCancel(s.Context())
	s.stop = stop
	input := s.input
	if input == nil {
		input = strings.NewReader(s.answers)
	}
	c := restoreCommand{restoreOptions: options, screen: s.screen, answers: bufio.NewReader(input), server: restoreServer{
		title: "Ubuntu 24.04", ready: func() error { return nil }, folder: s.folder(), record: s.record(), update: "sudo apt-get update && sudo apt-get upgrade",
		incoming: func() (*backupops.LockedFile, error) {
			if s.sentError != nil {
				return nil, s.sentError
			}
			file, err := backupops.OpenLockedFile(s.sent)
			if file != nil {
				file.Name, file.Older = "redgres-db1-2026-12-25.age", 0
			}
			return file, err
		},
		plan: func(_ context.Context, single bool) (*backupwork.Plan, error) {
			s.single = single
			return &s.plan, s.planError
		},
		oldOwner: func(context.Context) (*backupwork.Owner, error) {
			hash, err := oldHash()
			return &backupwork.Owner{Name: s.plan.OldOwner, Hash: hash}, err
		},
		start:     func(context.Context) error { s.starts.Add(1); return s.startErr },
		works:     func(context.Context) bool { return s.startErr == nil && !s.dead.Load() },
		otherWork: s.otherWork.Load,
		full:      s.full.Load,
		misset:    s.misset.Load,
		room:      func(*backupops.EverythingFolder) (int64, error) { return s.room(), nil },
		install: func(ctx context.Context, extensions []string, major string) (string, []string, []string) {
			if s.install != nil {
				return s.install(ctx, extensions, major)
			}
			if !slices.Equal(extensions, []string{"postgis"}) || major != "18" || s.packages == "" {
				return "", extensions, nil
			}
			return "apt-get install " + s.packages, nil, nil
		},
		place: func() (string, setupWay, error) { return "/var/lib/redgres/redgres.db", s.way, nil },
		owned: func(context.Context) (bool, error) { return s.owned, nil },
		link:  func(context.Context) (string, error) { return testLink, nil },
	}}
	go func() { s.ended <- c.run(ctx) }()
}

func (s *testServer) end(code int) {
	s.Helper()
	select {
	case got := <-s.ended:
		if got != code {
			s.Errorf("the command ends with %d instead of %d. The screen shows\n%s", got, code, s.terminal.All())
		}
	case <-time.After(20 * time.Second):
		s.Fatalf("the command does not end. The screen shows\n%s", s.terminal.All())
	}
}

func (s *testServer) wait(text string) {
	s.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if strings.Contains(s.terminal.All(), text) {
			return
		}
	}
	s.Fatalf("%q does not come. The screen shows\n%s", text, s.terminal.All())
}

func (s *testServer) shows(want string) {
	s.Helper()
	if got := s.steady(); got != want {
		s.Errorf("the screen shows\n%s\ninstead of\n%s", got, want)
	}
}

func (s *testServer) types(text string) {
	s.Helper()
	if _, err := io.WriteString(s.keys, text); err != nil {
		s.Fatal(err)
	}
}

// answer types a password when it is asked for. The same question can come again.
func (s *testServer) answer(question, password string) {
	s.Helper()
	s.questions++
	for end := time.Now().Add(20 * time.Second); strings.Count(s.terminal.Raw(), "not shown)") < s.questions; time.Sleep(time.Millisecond) {
		if time.Now().After(end) {
			s.Fatalf("question %d does not come. The screen shows\n%s", s.questions, s.terminal.All())
		}
	}
	s.wait(question)
	s.types(password + "\r")
}

func (s *testServer) order() backupwork.Order {
	s.Helper()
	file, err := os.Open(s.in(backupwork.OrderFile))
	if err != nil {
		s.Fatal(err)
	}
	defer file.Close()
	order, err := backupwork.ReadOrder(file)
	if err != nil {
		s.Fatal(err)
	}
	return *order
}

// ordered waits for the order.
func (s *testServer) ordered() backupwork.Order {
	s.Helper()
	for end := time.Now().Add(20 * time.Second); time.Now().Before(end); time.Sleep(2 * time.Millisecond) {
		if s.starts.Load() > 0 {
			return s.order()
		}
	}
	s.Fatalf("nothing is ordered. The screen shows\n%s", s.terminal.All())
	return backupwork.Order{}
}

// is writes the record as the job does.
func (s *testServer) is(id string, change func(*backupwork.RestoreRun)) {
	s.Helper()
	run := backupwork.RestoreRun{Request: backupwork.Request{ID: id, At: madeAt, Action: backupwork.Restore, Backup: sentBackup, What: backupwork.WhatEverything},
		StartedAt: time.Now().Add(-400 * time.Second).UTC()}
	change(&run)
	body, err := json.Marshal(run)
	if err != nil {
		s.Fatal(err)
	}
	next := s.record() + ".next"
	s.put(next, body)
	for range 200 { // Windows refuses it while somebody reads
		if err = os.Rename(next, s.record()); err == nil {
			return
		}
		time.Sleep(time.Millisecond)
	}
	s.Fatal(err)
}

// over ends the restore after 6 minutes and 40 seconds.
func (s *testServer) over(id string, change func(*backupwork.RestoreRun)) time.Time {
	s.Helper()
	var end time.Time
	s.is(id, func(run *backupwork.RestoreRun) {
		end = run.StartedAt.Add(400 * time.Second)
		run.EndedAt = &end
		change(run)
	})
	if err := os.Remove(s.in(backupwork.OrderFile)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		s.Fatal(err)
	}
	return end
}

func outcomes(failed map[string]string) (all []backupwork.Outcome) {
	for _, d := range wholePlan().Databases {
		why, detail, _ := strings.Cut(failed[d.Name], " ")
		all = append(all, backupwork.Outcome{Name: d.Name, Failed: why, Detail: detail})
	}
	return all
}

// notHere is a part of the old server that did not come along.
func notHere(part backupwork.Step, failed, detail string) []backupwork.Outcome {
	return []backupwork.Outcome{{Name: string(part), Failed: failed, Detail: detail}}
}

// noneOf are the outcomes when no database came back and geo has a reason of its own.
func noneOf(geo string) []backupwork.Outcome {
	failed := map[string]string{}
	for _, d := range wholePlan().Databases {
		failed[d.Name] = backupwork.FailedRows
	}
	failed["geo"] = geo
	return outcomes(failed)
}

// before makes the file of the browser an hour older, so that it is not a new one.
func (s *testServer) before() {
	s.Helper()
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(s.sent, old, old); err != nil {
		s.Fatal(err)
	}
}

// goThrough answers all questions: the file is opened, the account comes along.
func (s *testServer) goThrough() backupwork.Order {
	s.Helper()
	s.answer("Password of the file", filePassword)
	s.answer("Password of admin", oldPassword)
	s.wait("Cancel")
	s.types("\r")
	return s.ordered()
}

// untouched checks that nothing was ordered and nothing stays behind.
func (s *testServer) untouched() {
	s.Helper()
	if s.there(backupwork.OrderFile) || s.starts.Load() > 0 {
		s.Error("something was ordered")
	}
	if s.there(backupwork.FilesDir) {
		s.Error("opened files stay behind")
	}
	s.secretFree()
}

func (s *testServer) secretFree() {
	s.Helper()
	hash, _ := oldHash()
	for _, secret := range []string{filePassword, oldPassword, hash, "$argon2"} {
		if strings.Contains(s.terminal.Raw(), secret) {
			s.Errorf("%q is on the terminal", secret)
		}
	}
	if broken := s.terminal.Broken(); len(broken) > 0 {
		cols, _ := s.terminal.Size()
		for _, line := range broken {
			// A command or an address is never broken by hand.
			if !strings.Contains(line, "sudo ") && !strings.Contains(line, "http") && !strings.Contains(line, "ssh -L") {
				s.Errorf("%q does not fit into %d columns", line, cols)
			}
		}
	}
}

var (
	turning = regexp.MustCompile(`[⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏]`)
	running = regexp.MustCompile(`6m 4\ds`)
)

// steady takes out of a screen what differs from one moment to the next.
func (s *testServer) steady() string {
	return running.ReplaceAllString(turning.ReplaceAllString(s.terminal.All(), "⠋"), "6m 40s")
}

func TestEverythingComesBackInOneScreen(t *testing.T) {
	type pictures struct{ summary, work, end string }
	wide := pictures{summary: `
  Redgres restore                               Ubuntu 24.04

  File              redgres-db1-2026-12-25.age, 403.3 KB

  ✓ The password is right, and the file is complete.

  From              db1, 25 Dec 2026, 14:05 UTC
  Contains          5 databases, 14 users, Redis with 48,210 keys and 3 users
  PostgreSQL        18.7 in the file, 18.7 here
  Redis             8.8.2 in the file, 8.2.9 here, is changed to 8.12
  Room              9 GB are needed, 71 GB are free

  ! geo cannot come back yet: it needs the extension
    postgis. You can add it later. All others are restored.

  Your account      admin comes along, with its password
  ! It takes the place of the account bob of this server.

`, work: `  ✓ Prepared
  ✓ Saved passwords
  ✓ Redis           48,210 keys
  ✓ Users           14
  ⠋ Databases       5 of 5, storefront
    Your account

  You can close this window. The restore goes on.     6m 40s
`, end: `  ✓ Everything is back, except geo                    6m 40s

  Sign in with the name and password of your old server:
  http://203.0.113.10:8989

  ! geo did not come back: it needs the extension postgis.
  Install it        sudo apt-get install postgresql-18-postgis-3
  Then add it       sudo /opt/redgres/current/redgres restore --only=geo

  The opened files stay here until {until}.

  Still to do       domain, access from other computers, API keys, second step,
                    alerts, copies away from this server, times of the backups
  Full log          journalctl -u redgres-restore.service
`}
	narrow := pictures{summary: `
  Redgres restore                             Ubuntu 24.04

  File              redgres-db1-2026-12-25.age, 403.3 KB

  ✓ The password is right, and the file is complete.

  From              db1, 25 Dec 2026, 14:05 UTC
  Contains          5 databases, 14 users, Redis with
                    48,210 keys and 3 users
  PostgreSQL        18.7 in the file, 18.7 here
  Redis             8.8.2 in the file, 8.2.9 here, is
                    changed to 8.12
  Room              9 GB are needed, 71 GB are free

  ! geo cannot come back yet: it needs the extension
    postgis. You can add it later. All others are
    restored.

  Your account      admin comes along, with its password
  ! It takes the place of the account bob of this server.

`, work: strings.Replace(wide.work, "goes on.     6m", "goes on.   6m", 1), end: `  ✓ Everything is back, except geo                  6m 40s

  Sign in with the name and password of your old server:
  http://203.0.113.10:8989

  ! geo did not come back: it needs the extension postgis.
  Install it
  sudo apt-get install postgresql-18-postgis-3
  Then add it
  sudo /opt/redgres/current/redgres restore --only=geo

  The opened files stay here until {until}.

  Still to do       domain, access from other computers,
                    API keys, second step,
                    alerts, copies away from this server,
                    times of the backups
  Full log          journalctl -u redgres-restore.service
`}
	for cols, want := range map[int]pictures{60: narrow, 80: wide, 120: wide} {
		t.Run(fmt.Sprint(cols), func(t *testing.T) {
			s := newTestServer(t, cols)
			s.plan = without(s.plan, "geo", backupwork.FailedExtension, "postgis")
			s.plan.PresentOwner = "bob"
			s.begin()
			s.answer("Password of the file", filePassword)
			s.answer("Password of admin on the old server", oldPassword)
			s.wait("Cancel")
			s.shows(want.summary + "  Restore\n  › Restore now\n    Cancel        nothing is changed\n")
			if s.there(backupwork.OrderFile) {
				t.Error("something is ordered before the answer")
			}
			s.types("\r")
			order := s.ordered()
			hash, _ := oldHash()
			if order.Owner == nil || *order.Owner != (backupwork.Owner{Name: "admin", Hash: hash}) || order.ReplaceOwner != "bob" || order.Backup != sentBackup ||
				!slices.Equal(order.Skip, []string{"geo"}) || order.Only != nil || order.Extensions != nil || time.Since(order.At) > time.Minute {
				t.Errorf("the order is %+v", order)
			}
			for _, name := range []string{"contents.json", "postgres-0001.dump", "redis.rdb"} {
				if _, err := os.Stat(filepath.Join(s.in(backupwork.FilesDir), name)); err != nil {
					t.Error(err)
				}
			}
			s.is(order.ID, func(run *backupwork.RestoreRun) {
				run.Step, run.Done, run.Total, run.Name, run.Keys = backupwork.StepDatabases, 4, 5, "storefront", 48210
			})
			s.wait("storefront")
			s.shows(want.summary + want.work)
			s.owned = true
			end := s.over(order.ID, func(run *backupwork.RestoreRun) {
				run.Databases = outcomes(map[string]string{"geo": "extension_missing postgis"})
			})
			s.end(0)
			until := dayText(end.Add(24 * time.Hour))
			s.shows(want.summary + strings.Replace(want.end, "{until}", until, 1))
			s.secretFree()
		})
	}
}

// The same as in web/src/features/backups/backupText.test.ts.
func TestWhatDidNotComeBackHasTheWordsOfTheConsole(t *testing.T) {
	for _, one := range [][3]string{
		{"EVENT TRIGGER", "audit_ddl", "event trigger audit_ddl"},
		{"FUNCTION", "distance(box, box) in app", "function distance(box, box) in app"},
		{"CAST", "CAST (text AS app.money)", "cast (text AS app.money)"},
		{"COMMENT", "EVENT TRIGGER audit_ddl", "comment on event trigger audit_ddl"},
		{"COMMENT", "TABLE ORDERS in app", "comment on table ORDERS in app"},
		{"TABLE DATA", "spatial_ref_sys", "rows of spatial_ref_sys"},
		{"SEQUENCE SET", "jobid_seq in cron", "last number of jobid_seq in cron"},
		{"SETTING", "log_statement", "setting log_statement"},
		{"SETTING", "of reporting", "settings of reporting"},
		{"ACL", "TABLE orders", "rights on table orders"},
		{"ACL", "DATABASE for reporting", "rights on the database for reporting"},
		{"DEFAULT ACL", "DEFAULT PRIVILEGES FOR TABLES in app", "default rights on tables in app"},
		{"DEFAULT ACL", "DEFAULT PRIVILEGES FOR TABLES", "default rights on tables"},
		{"DEFAULT ACL", "SEQUENCES for reporting", "default rights on sequences for reporting"},
		{"DEFAULT ACL", "TABLES in", "default rights on tables"},
		{"POLICY", "tenants only_own", "policy tenants only_own"},
		{"MEMBERSHIP", "reporting", "membership in reporting"},
		{"ROLE", "root", "user root"},
		{"REDIS USER", "ops", "Redis user ops"},
		{"DATABASE", "comment", "comment of the database"},
	} {
		if got := leftText(backupwork.Left{Kind: one[0], Name: one[1]}); got != one[2] {
			t.Errorf("%s %s: %q, want %q", one[0], one[1], got, one[2])
		}
	}
}

func TestWhyADatabaseStaysAway(t *testing.T) {
	for want, one := range map[string]absent{
		"the old server could not save it in this backup":                                    {failed: backupwork.FailedMissing, names: []string{"wiki"}},
		"the old server could not save them in this backup":                                  {failed: backupwork.FailedMissing, names: []string{"wiki", "crm"}},
		"the backup of it is damaged":                                                        {failed: backupwork.FailedDamaged, names: []string{"shop"}},
		"PostgreSQL did not accept rows of checked from its backup":                          {failed: backupwork.FailedDamaged, detail: "TABLE DATA checked", names: []string{"shop"}},
		"PostgreSQL did not accept constraint orders orders_pkey from their backups":         {failed: backupwork.FailedDamaged, detail: "CONSTRAINT orders orders_pkey", names: []string{"shop", "crm"}},
		"it has hypertables of TimescaleDB, which come back only by hand":                    {failed: backupwork.FailedRefused, detail: "TABLE _hyper_1_1_chunk in _timescaledb_internal", names: []string{"metrics"}},
		"it holds something that a project cannot have, table my_hyper_1":                    {failed: backupwork.FailedRefused, detail: "TABLE my_hyper_1", names: []string{"shop"}},
		"they hold something that a project cannot have, comment on event trigger audit_ddl": {failed: backupwork.FailedRefused, detail: "COMMENT EVENT TRIGGER audit_ddl", names: []string{"shop", "crm"}},
		"it holds something that a project cannot have":                                      {failed: backupwork.FailedRefused, names: []string{"shop"}},
	} {
		if got := one.why(); got != want {
			t.Errorf("%q, want %q", got, want)
		}
	}
	// The same file ends the same way every time, so another one is needed.
	old := absent{failed: backupwork.FailedOldStrings, names: []string{"shop", "crm"}}
	if want := "they have the old setting standard_conforming_strings = off, which PostgreSQL 19 does not have any more. Update Redgres on the old server. The documentation in its console then shows how to turn it on, under Move to another server. Make a new backup there after that. If the old server is gone, restore the file on an empty server with PostgreSQL 18, where everything comes back as it was"; old.why() != want || old.canCome() {
		t.Errorf("%q, another try %t", old.why(), old.canCome())
	}
}
