package carejob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/SSujitX/redgres/internal/servercare"
)

var redisPatch = servercare.Package{Name: "Redis", From: "8.2.9", To: "8.2.13", Security: true,
	Restarts: []servercare.Service{servercare.ServiceRedis}, Image: true}

// lookedWithRedis is a server whose Redis has a patch, too.
func lookedWithRedis(t *testing.T) (*server, string) {
	t.Helper()
	s := newServer(t)
	s.image.from, s.image.to = redisPatch.From, redisPatch.To
	if run := s.do(servercare.Request{Action: servercare.Check}); run.Failed != "" {
		t.Fatalf("%+v", run)
	}
	return s, s.lastState().Plan
}

func TestRedisIsOneOfTheUpdates(t *testing.T) {
	s, plan := lookedWithRedis(t)
	state := s.lastState()
	if names(state.Packages) != "Redis libc6 nano postgresql-18" || state.PackageCount != 4 || state.SecurityCount != 2 || !reflect.DeepEqual(state.Packages[0], redisPatch) {
		t.Errorf("%+v", state)
	}
	if s.image.did != "" {
		t.Errorf("a look did %s", s.image.did)
	}
	// Another patch is another plan, and none is one more.
	seen := []string{plan}
	for _, to := range []string{"8.2.14", ""} {
		s.image.to = to
		s.do(servercare.Request{Action: servercare.Check})
		if again := s.lastState().Plan; slices.Contains(seen, again) {
			t.Errorf("to %q: the plan is the same", to)
		} else {
			seen = append(seen, again)
		}
	}
	// It has no hole that its makers know, so it is not marked.
	s.image.from, s.image.to = "8.12.2", "8.12.3"
	s.do(servercare.Request{Action: servercare.Check})
	if state := s.lastState(); state.Packages[0].Security || state.SecurityCount != 1 {
		t.Errorf("%+v", state.Packages[0])
	}
	// A list that is too long loses its end.
	for range servercare.MaxPackages {
		s.pkgs.offered = append(s.pkgs.offered, nano)
	}
	s.do(servercare.Request{Action: servercare.Check})
	if state := s.lastState(); state.Packages[0].Name != servercare.RedisName {
		t.Errorf("Redis was cut off: %+v", state.Packages[0])
	}
}

func TestLookWithoutAnAnswerAboutRedis(t *testing.T) {
	installed := func(s *server) { s.sys.files[redisFile] = "" }
	for name, c := range map[string]struct {
		change  func(*server)
		held    string
		unknown bool
		users   bool
	}{
		"it is up to date":        {func(*server) {}, "held", false, false},
		"it cannot be asked":      {func(s *server) { s.image.ask = errors.New("no answer") }, "held", true, false},
		"somebody else made it":   {func(s *server) { s.image.ask = fmt.Errorf("%w: volumes", backupops.ErrRedisForeign) }, "Redis held", false, false},
		"its users are in memory": {func(s *server) { s.image.ask = fmt.Errorf("%w", backupops.ErrRedisUsers) }, "Redis held", false, true},
		"it is stopped":           {func(s *server) { s.down = []string{redisContainer} }, "held", true, false},
		"its container is gone":   {func(s *server) { installed(s); s.gone = []string{redisContainer} }, "held", true, false},
		"Docker is stopped":       {func(s *server) { installed(s); s.down = []string{"docker.service"} }, "held", true, false},
		"it never was here":       {func(s *server) { s.gone = []string{redisContainer} }, "held", false, false},
		"Docker does not run":     {func(s *server) { s.down = []string{"docker.service"}; s.image.to = "8.2.13" }, "held", false, false},
		"there is no Docker here": {func(s *server) { delete(s.sys.files, docker); installed(s); s.image.to = "8.2.13" }, "held", false, false},
	} {
		s := newServer(t)
		c.change(s)
		run := s.do(servercare.Request{Action: servercare.Check})
		state := s.lastState()
		if run.Failed != "" || state.Failed != "" || names(state.Packages) != "libc6 nano postgresql-18" || strings.Join(state.HeldBack, " ") != c.held || state.RedisUnknown != c.unknown || state.RedisUsers != c.users {
			t.Errorf("%s: %+v", name, state)
		}
		// The next look knows more, or nothing new.
		s.down, s.gone, s.image.ask = nil, nil, nil
		s.do(servercare.Request{Action: servercare.Check})
		if s.lastState().RedisUnknown {
			t.Errorf("%s: it stays unknown", name)
		}
	}
}

// After a cut in the middle of a patch the question brings Redis back. The package servers
// have nothing to do with that.
func TestRedisIsAskedBeforeThePackages(t *testing.T) {
	broken := errors.New("exit status 100")
	for name, change := range map[string]func(*server){
		"no network": func(s *server) { s.pkgs.refresh = fail(servercare.FailedOffline, broken) },
		"broken apt": func(s *server) { s.pkgs.updates = fail(servercare.FailedPackages, broken) },
	} {
		s, _ := lookedWithRedis(t)
		old := s.lastState()
		old.At = old.At.Add(-lookEvery - time.Hour)
		if err := s.write(servercare.StateFile, old); err != nil {
			t.Fatal(err)
		}
		s.forget() // as after an update that was cut off
		change(s)
		s.image.asked = 0
		if err := s.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		if state := s.lastState(); s.image.asked != 1 || state.Failed == "" || state.Packages[0].Name != servercare.RedisName {
			t.Errorf("%s: Redis was asked %d times, %+v", name, s.image.asked, state)
		}
	}
}

// After a power cut Redis may lose at its next start what it writes until then. Package servers
// that do not answer can hold a look up for minutes.
func TestRedisWritesItsFileAnewBeforeTheLook(t *testing.T) {
	s := newServer(t)
	s.sys.files[redisFile] = ""
	s.image.onAnew = func(wait func() bool) error {
		if s.image.asked > 0 || wait == nil || !wait() {
			t.Error("not before the look")
		}
		return errors.New("it did not work")
	}
	if err := s.Run(t.Context()); err != nil || s.image.anew != 1 || s.image.asked != 1 || s.lastState().At.IsZero() {
		t.Errorf("%v, %d times, %d looks", err, s.image.anew, s.image.asked)
	}

	// It still reads its data. Somebody asks for something, and it comes back to this after it.
	s.image.onAnew = func(wait func() bool) error {
		if s.image.anew > 2 {
			return nil
		}
		if !wait() {
			t.Error("it does not wait although nobody asks")
		}
		s.ask(servercare.Request{Action: servercare.Check})
		if wait() {
			t.Error("it goes on although somebody asks")
		}
		return nil
	}
	if err := s.Run(t.Context()); err != nil || s.image.anew != 3 || s.lastRun().Action != servercare.Check || s.lastRun().Failed != "" {
		t.Errorf("%v, %d times, %+v", err, s.image.anew, s.lastRun())
	}

	// A restore waits until this job has ended.
	s.image.onAnew = func(wait func() bool) error {
		s.sys.files[backupwork.RestoreRunFile] = `{"started_at":"2026-12-29T17:00:00Z"}`
		if wait() {
			t.Error("it holds a restore up")
		}
		return nil
	}
	if err := s.Run(t.Context()); err != nil || s.image.anew != 4 {
		t.Errorf("%v, %d times", err, s.image.anew)
	}
	// The restore ends while this job still looks at the server, so nobody else would come back to it.
	s.image.onAnew = func(wait func() bool) error {
		if s.image.anew > 5 {
			return nil
		}
		wait()
		s.sys.files[backupwork.RestoreRunFile] = `{"started_at":"2026-12-29T17:00:00Z","ended_at":"2026-12-29T17:05:00Z"}`
		return nil
	}
	if err := s.Run(t.Context()); err != nil || s.image.anew != 6 {
		t.Errorf("after the restore: %v, %d times", err, s.image.anew)
	}

	// Asked while Docker is stopped, it would start.
	s.down = []string{"docker.service"}
	if err := s.Run(t.Context()); err != nil || s.image.anew != 6 {
		t.Errorf("%v, %d times", err, s.image.anew)
	}
}

// "Look again" cuts the look after a power cut off, and "Restart" may come next.
func TestRedisWritesItsFileAnewBeforeItIsStopped(t *testing.T) {
	compose := servercare.Package{Name: "docker-ce", From: "29.0", To: "29.1", Restarts: []servercare.Service{servercare.ServiceRedis}}
	for name, c := range map[string]struct {
		request servercare.Request
		stops   string
		offered []servercare.Package
		patch   bool
	}{
		"a restart":               {request: servercare.Request{Action: servercare.Restart, Service: servercare.ServiceRedis}, stops: "docker container restart"},
		"a restart of the server": {request: servercare.Request{Action: servercare.Reboot}, stops: "systemctl reboot"},
		"an update of Docker":     {request: servercare.Request{Action: servercare.Update, Scope: servercare.AllUpdates, Databases: true}, offered: []servercare.Package{compose}},
		"a patch of Redis":        {request: servercare.Request{Action: servercare.Update, Scope: servercare.AllUpdates, Databases: true}, patch: true},
	} {
		s := newServer(t)
		s.sys.files[redisFile] = ""
		s.pkgs.offered = c.offered
		if c.patch {
			s.image.from, s.image.to = redisPatch.From, redisPatch.To
		}
		s.do(servercare.Request{Action: servercare.Check})
		stopped := func() bool {
			return c.stops != "" && s.sys.did(c.stops) || len(s.pkgs.installed) > 0 || strings.Contains(s.image.did, "replace")
		}
		c.request.Plan = s.lastState().Plan
		if c.request.Action != servercare.Update {
			c.request.Plan = ""
		}
		full := errors.New("Redis could not write its file anew: No space left on device")
		s.image.onAnew = func(wait func() bool) error {
			if wait != nil { // after the action
				return nil
			}
			if stopped() {
				t.Errorf("%s: not before", name)
			}
			return full
		}
		if run := s.do(c.request); run.Failed != servercare.FailedNoSpace || stopped() {
			t.Errorf("%s: without room: %+v, %q", name, run, s.sys.ran)
		}
		full = nil
		if run := s.do(c.request); !stopped() || run.Failed != "" && c.request.Action != servercare.Reboot {
			t.Errorf("%s: %+v, %q", name, run, s.sys.ran)
		}
	}
	// Another program is installed while Redis writes. What was looked at before counts no more.
	s := newServer(t)
	s.sys.files[redisFile] = ""
	s.image.onAnew = func(func() bool) error {
		s.pkgs.idle = fail(servercare.FailedBusy, errors.New("apt runs"))
		return nil
	}
	if run := s.do(servercare.Request{Action: servercare.Reboot}); run.Failed != servercare.FailedBusy || s.sys.did("systemctl reboot") {
		t.Errorf("a restart into an installation: %+v, %q", run, s.sys.ran)
	}
	// An update of PostgreSQL alone does not stop Redis, and must not fail because of it.
	s = newServer(t)
	s.sys.files[redisFile] = ""
	s.pkgs.offered = []servercare.Package{postgres}
	s.do(servercare.Request{Action: servercare.Check})
	s.image.onAnew = func(wait func() bool) error {
		if wait == nil {
			return errors.New("Redis could not write its file anew: No space left on device")
		}
		return nil
	}
	if run := s.do(servercare.Request{Action: servercare.Update, Plan: s.lastState().Plan, Scope: servercare.AllUpdates, Databases: true}); run.Failed != "" || run.Updated != 1 {
		t.Errorf("an update of PostgreSQL: %+v", run)
	}
	// What restarts nothing goes on without it.
	s, plan := lookedWithRedis(t)
	s.sys.files[redisFile] = ""
	s.image.onAnew = func(wait func() bool) error {
		if wait == nil {
			t.Error("Redis stays, and was asked")
		}
		return nil
	}
	if run := s.do(servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates}); run.Failed != "" || run.Updated == 0 {
		t.Errorf("%+v", run)
	}
}

func TestUpdateOfRedis(t *testing.T) {
	security, all := servercare.SecurityOnly, servercare.AllUpdates
	for name, c := range map[string]struct {
		from      string
		offered   []servercare.Package
		scope     servercare.Scope
		databases bool
		groups    string
		did       string
		updated   int
	}{
		"all and databases":       {"8.2.9", []servercare.Package{libc, nano, postgres}, all, true, "libc6 nano|postgresql-18", "fetch replace ", 4},
		"all without databases":   {"8.2.9", []servercare.Package{libc, nano, postgres}, all, false, "libc6 nano", "", 2},
		"security and databases":  {"8.2.9", []servercare.Package{libc, nano, postgres}, security, true, "libc6", "fetch replace ", 2},
		"security, not databases": {"8.2.9", []servercare.Package{libc, nano, postgres}, security, false, "libc6", "", 1},
		"not for security":        {"8.2.13", []servercare.Package{libc}, security, true, "libc6", "", 1},
		"only Redis is there":     {"8.2.9", nil, all, true, "", "fetch replace ", 1},
		"only Redis is wanted":    {"8.2.9", []servercare.Package{nano, postgres}, security, true, "", "fetch replace ", 1},
		"it was not chosen":       {"8.2.9", nil, all, false, "", "", 0},
	} {
		s := newServer(t)
		s.pkgs.offered, s.image.from, s.image.to = c.offered, c.from, "8.2.14"
		s.do(servercare.Request{Action: servercare.Check})
		quiet := c.groups == ""
		if quiet {
			// Whoever calls the package manager for nothing gets something.
			s.pkgs.extra, s.pkgs.fits, s.pkgs.download, s.pkgs.done = []servercare.Package{libc}, errors.New("asked for room"), errors.New("asked to load"), 7
		}
		s.image.onReplace = func() {
			if s.lastRun().Step != servercare.StepInstalling || len(s.pkgs.installed) == 0 != quiet {
				t.Errorf("%s: Redis is replaced at %q after %v", name, s.lastRun().Step, s.pkgs.installed)
			}
		}
		run := s.do(servercare.Request{Action: servercare.Update, Plan: s.lastState().Plan, Scope: c.scope, Databases: c.databases})
		var groups []string
		for _, g := range s.pkgs.installed {
			groups = append(groups, names(g))
		}
		if got := strings.Join(groups, "|"); got != c.groups || s.image.did != c.did || run.Failed != "" || run.Updated != c.updated {
			t.Errorf("%s: installed %q, Redis %q, %+v", name, got, s.image.did, run)
		}
		waits := strings.HasPrefix(names(s.lastState().Packages), servercare.RedisName)
		if state := s.lastState(); state.PackageCount != len(c.offered)+1-c.updated || waits != (c.did == "") {
			t.Errorf("%s: afterwards %+v", name, state.Packages)
		}
	}
}

func TestUpdateOfRedisThatFails(t *testing.T) {
	const both, onlyFetch = "fetch replace ", "fetch "
	docker := func(text string) error {
		return fmt.Errorf("download Redis 8.2.13: docker failed with exit status 1: %q", text)
	}
	for name, c := range map[string]struct {
		change  func(*server)
		failed  string
		did     string
		updated int
	}{
		"another patch meanwhile":  {func(s *server) { s.image.to = "8.2.14" }, servercare.FailedChanged, "", 0},
		"somebody else made it":    {func(s *server) { s.image.ask = backupops.ErrRedisForeign }, servercare.FailedChanged, "", 0},
		"no room for the image":    {func(s *server) { s.sys.free = redisRoom + spareSpace - 1 }, servercare.FailedNoSpace, "", 0},
		"the image is here":        {func(s *server) { s.sys.free, s.image.here = 1, true }, "", both, 4},
		"no room after all":        {func(s *server) { s.image.fetch = docker("write /var/lib: no space left on device") }, servercare.FailedNoSpace, onlyFetch, 0},
		"no room for the packages": {func(s *server) { s.pkgs.fits = fail(servercare.FailedNoSpace, errors.New("full")) }, servercare.FailedNoSpace, onlyFetch, 0},
		"Docker Hub is away": {func(s *server) {
			s.image.fetch = docker(`failed to authorize: failed to fetch oauth token: Post "https://auth.docker.io/token": net/http: TLS handshake timeout`)
		}, servercare.FailedOffline, onlyFetch, 0},
		"Docker Hub has a fault": {func(s *server) { s.image.fetch = docker("error from registry: unknown error") }, servercare.FailedOffline, onlyFetch, 0},
		"Docker of Debian": {func(s *server) {
			s.image.fetch = docker("error pulling image configuration: download failed after attempts=6: net/http: TLS handshake timeout")
		}, servercare.FailedOffline, onlyFetch, 0},
		"the download stands still": {func(s *server) { s.image.fetch = errors.New("download Redis 8.2.13: Docker Hub is too slow") }, servercare.FailedOffline, onlyFetch, 0},
		"too many downloads":        {func(s *server) { s.image.fetch = docker("toomanyrequests: You have reached your pull rate limit") }, servercare.FailedOffline, onlyFetch, 0},
		"Docker fails":              {func(s *server) { s.image.fetch = docker("not found") }, servercare.FailedRedis, onlyFetch, 0},
		"the packages fail":         {func(s *server) { s.pkgs.install = fail(servercare.FailedPackages, errors.New("exit 100")) }, servercare.FailedPackages, onlyFetch, 3},
		"not all packages":          {func(s *server) { s.pkgs.done = 2 }, servercare.FailedPackages, onlyFetch, 2},
		"the old one is back":       {func(s *server) { s.image.replace = errors.New("Redis 8.2.13 does not work here, so 8.2.9 runs again") }, servercare.FailedRedis, both, 3},
		"a restore is waiting":      {func(s *server) { s.image.replace = fmt.Errorf("%w: restore", backupops.ErrRedisBusy) }, servercare.FailedRedisBusy, both, 3},
		"neither works":             {func(s *server) { s.image.replace = fmt.Errorf("%w: 8.2.9 does not answer", backupops.ErrRedisDown) }, servercare.FailedRedisDown, both, 3},
		"neither runs": {func(s *server) {
			s.image.replace = fmt.Errorf("%w: 8.2.9 ends at its start", backupops.ErrRedisDown)
			s.image.onReplace = func() { s.down = []string{redisContainer} }
		}, servercare.FailedRedisDown, both, 3},
		"its data is damaged": {func(s *server) {
			s.image.replace = fmt.Errorf("%w: 8.2.9 ends at its start", backupops.ErrRedisDown)
			s.image.onReplace = func() { s.image.answers = fmt.Errorf("%w: Bad file format", backupops.ErrRedisData) }
		}, servercare.FailedRedisData, both, 3},
		"it stops later":          {func(s *server) { s.image.onReplace = func() { s.down = []string{redisContainer} } }, servercare.FailedService, both, 4},
		"Docker did not start it": {func(s *server) { s.pkgs.onInstall = func() { s.down = []string{redisContainer} } }, servercare.FailedService, onlyFetch, 3},
		"it found nothing to do":  {func(s *server) { s.image.idle = true }, servercare.FailedRedis, both, 3},
		"somebody was quicker": {func(s *server) {
			s.image.idle, s.image.onReplace = true, func() { s.image.ask = backupops.ErrRedisForeign }
		}, servercare.FailedRedis, both, 3},
	} {
		s, plan := lookedWithRedis(t)
		c.change(s)
		run := s.do(servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates, Databases: true})
		if run.Failed != c.failed || s.image.did != c.did || run.Updated != c.updated {
			t.Errorf("%s: Redis %q, %+v", name, s.image.did, run)
		}
		if installed := len(s.pkgs.installed) > 0; installed != (c.updated > 0) {
			t.Errorf("%s: installed %v", name, s.pkgs.installed)
		}
		output := s.sys.files[servercare.OutputFile]
		says := strings.Contains(output, "Stopped: ")
		if c.failed == servercare.FailedOffline {
			says = strings.Contains(output, "Docker Hub does not answer")
		}
		if says != (c.failed != "") {
			t.Errorf("%s: the output says %q", name, output)
		}
		// Whatever happened, the next one works.
		s.down, s.image.ask, s.image.fetch, s.image.replace, s.image.answers, s.image.onReplace, s.image.idle = nil, nil, nil, nil, nil, nil, false
		s.sys.free, s.pkgs.fits, s.pkgs.install, s.pkgs.onInstall, s.pkgs.done = 10<<30, nil, nil, nil, -1
		s.do(servercare.Request{Action: servercare.Check})
		if run := s.do(servercare.Request{Action: servercare.Update, Plan: s.lastState().Plan, Scope: servercare.AllUpdates, Databases: true}); run.Failed != "" || s.lastState().PackageCount != 0 {
			t.Errorf("%s: the next one: %+v", name, run)
		}
	}
}

// What Replace has done counts, also when Redis then does not say its version.
func TestRedisSaysNothingAfterItsUpdate(t *testing.T) {
	s, plan := lookedWithRedis(t)
	s.image.onReplace = func() { s.image.ask = errors.New("no answer in time") }
	run := s.do(servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates, Databases: true})
	if state := s.lastState(); run.Failed != "" || run.Updated != 4 || s.image.from != "8.2.13" || !state.RedisUnknown || state.PackageCount != 0 {
		t.Errorf("%+v, %+v", run, state)
	}
	if output := s.sys.files[servercare.OutputFile]; !strings.Contains(output, "Redis 8.2.13 runs, with its keys and users.") {
		t.Errorf("the output says %q", output)
	}
}

// The backup begins while the packages are being installed.
func TestRedisWaitsForABackup(t *testing.T) {
	s, plan := lookedWithRedis(t)
	s.pkgs.onInstall = func() { s.backup = 3 }
	s.image.onReplace = func() {
		if step := s.lastRun().Step; step != servercare.StepInstalling || s.backup != 0 {
			t.Errorf("Redis is replaced at %q, and the backup is there %d times more", step, s.backup)
		}
	}
	update := servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates, Databases: true}
	run := s.do(update)
	if steps := strings.Join(s.sys.steps, " "); run.Failed != "" || run.Updated != 4 || !strings.Contains(steps, "installing backup installing checking") {
		t.Errorf("%+v, steps %s", run, steps)
	}
	// A restore that began after this update waits for it, and the backup waits for the restore.
	s, update.Plan = lookedWithRedis(t)
	s.pkgs.onInstall = func() {
		if len(s.pkgs.installed) < 2 { // PostgreSQL would wait for it as well
			return
		}
		s.backup = 1 << 30
		if err := s.write(backupwork.RestoreRunFile, backupwork.RestoreRun{StartedAt: time.Now()}); err != nil {
			t.Error(err)
		}
	}
	if run := s.do(update); run.Failed != servercare.FailedRedisBusy || run.Updated != 3 || s.image.did != "fetch " || s.backup < 1<<29 {
		t.Errorf("a restore began meanwhile: %+v, Redis %q", run, s.image.did)
	}
	// A backup that takes too long keeps its Redis.
	s, update.Plan = lookedWithRedis(t)
	s.patience = 0
	s.pkgs.onInstall = func() {
		if len(s.pkgs.installed) == 2 {
			s.backup = 1 << 30
		}
	}
	if run := s.do(update); run.Failed != servercare.FailedRedisBusy || run.Updated != 3 || s.image.did != "fetch " {
		t.Errorf("%+v, Redis %q", run, s.image.did)
	}
}

// The server goes down while the image is loaded. Nothing has begun yet, so nothing does.
func TestUpdateStoppedWhileTheImageLoads(t *testing.T) {
	s, plan := lookedWithRedis(t)
	ctx, cancel := context.WithCancel(t.Context())
	s.image.onFetch, s.image.fetch = cancel, errors.New("signal: killed")
	s.ask(servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates, Databases: true})
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if run := s.lastRun(); run.Failed != servercare.FailedInterrupted || s.image.did != "fetch " || len(s.pkgs.installed) > 0 {
		t.Errorf("%+v, %q, %v", run, s.image.did, s.pkgs.installed)
	}
	// Once Redis is about to be replaced, it comes to its end.
	s, plan = lookedWithRedis(t)
	ctx, cancel = context.WithCancel(t.Context())
	s.pkgs.onInstall = cancel
	s.ask(servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates, Databases: true})
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if run := s.lastRun(); run.Failed != "" || run.Updated != 4 || s.image.from != "8.2.13" {
		t.Errorf("%+v, %+v", run, s.image)
	}
}

// Docker 29 has the images elsewhere.
func TestRoomForRedisIsWhereTheImagesAre(t *testing.T) {
	for info, want := range map[string]string{
		"/var/lib/docker [[Backing Filesystem extfs]]":                 "/var/lib/docker",
		"/var/lib/docker [[driver-type io.containerd.snapshotter.v1]]": "/var/lib/containerd",
		"/data/docker [[Backing Filesystem xfs]]":                      "/data/docker",
	} {
		sys := &diskOf{fakeSystem: newFakeSystem()}
		sys.program = func(_ context.Context, out io.Writer, line string) error {
			if line == "docker info --format {{.DockerRootDir}} {{.DriverStatus}}" {
				_, err := fmt.Fprintln(out, info)
				return err
			}
			if want := "docker image inspect --format {{.Id}} " + release.RedisImage("8.2"); line != want {
				t.Errorf("%s, want %s", line, want)
			}
			return errors.New("exit status 1")
		}
		if err := New(sys, nil, nil).roomForRedis(t.Context(), "8.2.13"); err != nil || sys.asked != want {
			t.Errorf("%s: %v, %s", info, err, sys.asked)
		}
	}
}

func TestTheFolderOfContainerdIsTheOneOfItsSettings(t *testing.T) {
	before := containerdConfig
	t.Cleanup(func() { containerdConfig = before })
	containerdConfig = filepath.Join(t.TempDir(), "config.toml")
	const usual = "/var/lib/containerd"
	if got := containerdFolder(); got != usual {
		t.Errorf("without a file: %s", got)
	}
	for config, want := range map[string]string{
		"#root = \"/no\"\n": usual,
		"version = 2\nroot = \"/data/containerd\"\n[grpc]\n": "/data/containerd",
		"  root='/data/c d' # larger disk\n":                 "/data/c d",
		"[plugins]\nroot = \"/no\"\n":                        usual,
		"root_x = \"/no\"\n":                                 usual,
	} {
		if err := os.WriteFile(containerdConfig, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := containerdFolder(); got != want {
			t.Errorf("%q: %s, want %s", config, got, want)
		}
	}
}

type diskOf struct {
	*fakeSystem
	asked string
}

func (d *diskOf) Free(path string) (uint64, int64, error) {
	d.asked = path
	return d.fakeSystem.Free(path)
}

// The job that installs a new Redgres looks once more, and knows only the image of Redis
// that it came with. So the first job of the new version looks again.
func TestTheNewVersionLooksAgain(t *testing.T) {
	s, _ := looked(t)
	if s.lastState().By != "1.4.0" {
		t.Fatalf("%+v", s.lastState())
	}
	before := s.sys.program
	s.sys.program = func(ctx context.Context, out io.Writer, line string) error {
		if strings.HasPrefix(line, "bash ") {
			s.sys.files[currentDir+"/VERSION"] = "1.5.0\n"
		}
		return before(ctx, out, line)
	}
	run := s.do(servercare.Request{Action: servercare.Upgrade, Version: "1.5.0"})
	if state := s.lastState(); run.Failed != "" || state.Release.Installed != "1.5.0" || state.By != "1.4.0" {
		t.Fatalf("%+v, %+v", run, state)
	}
	s.image.from, s.image.to = redisPatch.From, redisPatch.To // what the new version knows
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if state := s.lastState(); state.By != "1.5.0" || state.Packages[0].Name != servercare.RedisName || s.lastRun().ID != run.ID {
		t.Errorf("%+v", state)
	}
	// Once is enough.
	s.sys.ran = nil
	if err := s.Run(t.Context()); err != nil || len(s.sys.ran) > 0 {
		t.Errorf("%v %q", err, s.sys.ran)
	}
}

// What the job of an older version wrote names neither itself nor an image.
func TestStateOfAnOlderJob(t *testing.T) {
	s, plan := looked(t)
	var state map[string]any
	if err := json.Unmarshal([]byte(s.sys.files[servercare.StateFile]), &state); err != nil {
		t.Fatal(err)
	}
	if text := s.sys.files[servercare.StateFile]; strings.Contains(text, `"image"`) || strings.Contains(text, `"outdated"`) {
		t.Errorf("packages say more than before: %s", text)
	}
	delete(state, "by")
	body, _ := json.Marshal(state)
	s.sys.files[servercare.StateFile] = string(body)
	// Its plan still counts, when Redis needs nothing.
	run := s.do(servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates})
	if run.Failed != "" || run.Updated != 2 {
		t.Errorf("%+v", run)
	}
	s.sys.files[servercare.StateFile] = string(body)
	s.image.from, s.image.to = redisPatch.From, redisPatch.To
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if state := s.lastState(); state.By != "1.4.0" || state.Packages[0].Name != servercare.RedisName {
		t.Errorf("%+v", state)
	}
}
