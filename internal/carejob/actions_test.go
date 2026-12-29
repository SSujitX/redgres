package carejob

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/servercare"
)

func TestUpdate(t *testing.T) {
	for name, c := range map[string]struct {
		scope     servercare.Scope
		databases bool
		groups    string
		updated   int
	}{
		"security":               {servercare.SecurityOnly, false, "libc6", 1},
		"security and databases": {servercare.SecurityOnly, true, "libc6", 1},
		"all":                    {servercare.AllUpdates, false, "libc6 nano", 2},
		"all and databases":      {servercare.AllUpdates, true, "libc6 nano|postgresql-18", 3},
	} {
		s, plan := looked(t)
		run := s.do(servercare.Request{Action: servercare.Update, Plan: plan, Scope: c.scope, Databases: c.databases})
		var groups []string
		for _, g := range s.pkgs.installed {
			groups = append(groups, names(g))
		}
		if got := strings.Join(groups, "|"); got != c.groups || run.Failed != "" || run.Updated != c.updated {
			t.Errorf("%s: installed %q, %+v", name, got, run)
		}
		if got := strings.Join(s.sys.steps, " "); got != "- looking downloading installing checking looking -" {
			t.Errorf("%s: steps %s", name, got)
		}
		state := s.lastState()
		if state.Plan == plan || state.PackageCount != 3-c.updated {
			t.Errorf("%s: the state is from before: %+v", name, state)
		}
		// What is left can be installed right away.
		run = s.do(servercare.Request{Action: servercare.Update, Plan: state.Plan, Scope: servercare.AllUpdates, Databases: true})
		if run.Failed != "" || s.lastState().PackageCount != 0 {
			t.Errorf("%s: the rest: %+v", name, run)
		}
	}
}

func TestUpdateThatFails(t *testing.T) {
	all := servercare.Request{Action: servercare.Update, Scope: servercare.AllUpdates}
	offline := fail(servercare.FailedOffline, errors.New("404"))
	for name, c := range map[string]struct {
		change  func(*server)
		request servercare.Request
		failed  string
		install bool
	}{
		"another version meanwhile": {func(s *server) { s.pkgs.offered[0].To = "2.39-3" }, all, servercare.FailedChanged, false},
		"one more meanwhile":        {func(s *server) { s.pkgs.offered = append(s.pkgs.offered, servercare.Package{Name: "zlib"}) }, all, servercare.FailedChanged, false},
		"plan was used":             {func(s *server) { s.forget() }, all, servercare.FailedChanged, false},
		"brings something unknown":  {func(s *server) { s.pkgs.extra = []servercare.Package{{Name: "evil", To: "1"}} }, all, servercare.FailedPackages, false},
		"needs PostgreSQL":          {func(s *server) { s.pkgs.extra = []servercare.Package{postgres} }, all, servercare.FailedPackages, false},
		"no space":                  {func(s *server) { s.pkgs.fits = fail(servercare.FailedNoSpace, errors.New("full")) }, all, servercare.FailedNoSpace, false},
		"locked":                    {func(s *server) { s.pkgs.download = fail(servercare.FailedBusy, errors.New("apt")) }, all, servercare.FailedBusy, false},
		"offline":                   {func(s *server) { s.pkgs.download = offline }, all, servercare.FailedOffline, false},
		"version is gone": {func(s *server) {
			s.pkgs.download = offline
			s.pkgs.next = []servercare.Package{{Name: "libc6", From: "2.39-1", To: "2.39-9"}}
		}, all, servercare.FailedChanged, false},
		"new lists meanwhile": {func(s *server) {
			s.pkgs.onDownload = func() { s.pkgs.extra = []servercare.Package{{Name: "evil", To: "1"}} }
		}, all, servercare.FailedChanged, false},
		"dpkg failed":    {func(s *server) { s.pkgs.install = fail(servercare.FailedPackages, errors.New("exit 100")) }, all, servercare.FailedPackages, true},
		"not all of it":  {func(s *server) { s.pkgs.done = 1 }, all, servercare.FailedPackages, true},
		"service is off": {func(s *server) { s.pkgs.onInstall = func() { s.down = []string{"pgbouncer.service"} } }, all, servercare.FailedService, true},
		"both failed": {func(s *server) {
			s.pkgs.install = fail(servercare.FailedPackages, errors.New("exit 100"))
			s.pkgs.onInstall = func() { s.down = []string{redisContainer} }
		}, all, servercare.FailedService, true},
	} {
		s, plan := looked(t)
		c.change(s)
		c.request.Plan = plan
		run := s.do(c.request)
		if run.Failed != c.failed || run.EndedAt == nil || len(s.pkgs.installed) > 0 != c.install {
			t.Errorf("%s: %+v, installed %v", name, run, s.pkgs.installed)
		}
		if !strings.Contains(s.sys.files[servercare.OutputFile], "Stopped: ") {
			t.Errorf("%s: the output does not say why", name)
		}
		// Whatever happened, the console shows a plan that works.
		s.pkgs.extra, s.pkgs.fits, s.pkgs.download, s.pkgs.install, s.pkgs.done, s.down, s.pkgs.onInstall, s.pkgs.onDownload = nil, nil, nil, nil, -1, nil, nil, nil
		if run := s.do(servercare.Request{Action: servercare.Update, Plan: s.lastState().Plan, Scope: servercare.AllUpdates, Databases: true}); run.Failed != "" {
			t.Errorf("%s: the next one: %+v", name, run)
		}
	}
}

// What comes along is installed under its name and counts, so that apt chooses no
// version by itself.
func TestUpdateWithANewPackage(t *testing.T) {
	s := newServer(t)
	fresh := servercare.Package{Name: "libnew", To: "1"}
	s.pkgs.offered = append(s.pkgs.offered, fresh)
	s.pkgs.extra = []servercare.Package{fresh}
	s.do(servercare.Request{Action: servercare.Check})
	run := s.do(servercare.Request{Action: servercare.Update, Plan: s.lastState().Plan, Scope: servercare.SecurityOnly})
	if run.Failed != "" || run.Updated != 2 || len(s.pkgs.installed) != 1 || names(s.pkgs.installed[0]) != "libc6 libnew" {
		t.Errorf("%+v %v", run, s.pkgs.installed)
	}
}

// Packages restart their services themselves, but not on every server.
func TestUpdateRestartsWhatThePackagesDidNot(t *testing.T) {
	const cluster, engine = "/system.slice/postgresql@18-main.service", "/system.slice/docker.service"
	docker := servercare.Package{Name: "docker.io", From: "24", To: "29", Restarts: []servercare.Service{servercare.ServiceRedis}}
	for name, c := range map[string]struct {
		old       []string
		databases bool
		off       string
		want      string
	}{
		"all did it":             {nil, true, "", ""},
		"both did not":           {[]string{cluster, engine}, true, "", "systemctl restart postgresql@18-main.service,systemctl restart docker.service"},
		"another service is old": {[]string{"/system.slice/redgres.service", "/system.slice/pgbouncer.service"}, true, "", ""},
		"not agreed to":          {[]string{cluster, engine}, false, "", ""},
		"PostgreSQL was off":     {[]string{cluster}, true, "postgresql@18-main.service", ""},
	} {
		s := newServer(t)
		s.pkgs.offered = append(s.pkgs.offered, docker)
		s.do(servercare.Request{Action: servercare.Check})
		s.down = append(s.down, c.off)
		s.pkgs.onInstall = func() { s.sys.old = c.old }
		run := s.do(servercare.Request{Action: servercare.Update, Plan: s.lastState().Plan, Scope: servercare.AllUpdates, Databases: c.databases})
		var did []string
		for _, line := range s.sys.ran {
			if strings.HasPrefix(line, "systemctl restart") {
				did = append(did, line)
			}
		}
		if run.Failed != "" || strings.Join(did, ",") != c.want {
			t.Errorf("%s: %q, %+v", name, did, run)
		}
	}
}

func TestAnotherPlanIsNotThePlan(t *testing.T) {
	for _, req := range []servercare.Request{
		{Action: servercare.Update, Scope: servercare.AllUpdates},
		{Action: servercare.Clean, Parts: servercare.Parts},
	} {
		s, _ := looked(t)
		req.Plan = strings.Repeat("0", 32)
		if run := s.do(req); run.Failed != servercare.FailedChanged || len(s.pkgs.installed)+len(s.pkgs.removed) > 0 {
			t.Errorf("%s: %+v", req.Action, run)
		}
	}
}

// A service that was down before the update is not the fault of the update.
func TestUpdateWithAServiceThatWasOff(t *testing.T) {
	s, plan := looked(t)
	s.down = []string{"cloudflared-redgres.service"}
	if run := s.do(servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates}); run.Failed != "" {
		t.Errorf("%+v", run)
	}
}

func TestClean(t *testing.T) {
	s, plan := looked(t)
	run := s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: servercare.Parts})
	if run.Failed != "" || run.Removed != 4 || run.Freed != 50+5+700+1000 || run.FreedMemory != 3000-200 {
		t.Errorf("%+v", run)
	}
	if got := strings.Join(s.pkgs.removed, " "); got != "nano_7.1_amd64.deb linux-image-6.8.0-40-generic" {
		t.Error(got)
	}
	if !s.sys.did("docker image rm " + oldRedis) {
		t.Errorf("%q", s.sys.ran)
	}
	if s.sys.Exists(crashes+"/_usr_bin.crash") || !s.sys.Exists(crashes+"/vmcore") {
		t.Error("not only the report was removed")
	}

	// Only what was asked for.
	s, plan = looked(t)
	run = s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: []servercare.Part{servercare.PartCrashes}})
	if run.Failed != "" || run.Removed != 1 || run.Freed != 5 || len(s.pkgs.removed) > 0 || s.sys.did("image rm") || s.sys.dropped > 0 {
		t.Errorf("%+v", run)
	}

	// The memory alone. What it holds has changed since the look, and may.
	memory := []servercare.Part{servercare.PartMemory}
	s, plan = looked(t)
	s.sys.cache = 9000
	run = s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: memory})
	if run.Failed != "" || run.Removed != 0 || run.Freed != 0 || run.FreedMemory != 9000-200 || len(s.pkgs.removed) > 0 {
		t.Errorf("%+v", run)
	}
	// Again right away the databases would never have their files in memory.
	run = s.do(servercare.Request{Action: servercare.Clean, Plan: s.lastState().Plan, Parts: memory})
	if run.Failed != servercare.FailedTooSoon || s.sys.dropped != 1 || run.FreedMemory != 0 || len(run.LeftOut) > 0 {
		t.Errorf("%+v", run)
	}
	// The rest does not have to wait for that.
	run = s.do(servercare.Request{Action: servercare.Clean, Plan: s.lastState().Plan, Parts: servercare.Parts})
	if run.Failed != "" || run.Removed != 4 || run.FreedMemory != 0 || s.sys.dropped != 1 || !slices.Equal(run.LeftOut, memory) {
		t.Errorf("%+v", run)
	}
	for _, wait := range []func(){
		func() { s.sys.boot.Since = s.sys.boot.Since.Add(-servercare.MemoryPause) },
		func() {
			s.sys.boot = Boot{ID: "kernel-2", Mark: "kernel-2/1", Since: time.Now().Add(-75 * time.Minute)}
		}, // restarted
	} {
		wait()
		s.sys.cache = 9000
		s.do(servercare.Request{Action: servercare.Check})
		run = s.do(servercare.Request{Action: servercare.Clean, Plan: s.lastState().Plan, Parts: memory})
		if run.Failed != "" || run.FreedMemory == 0 || len(run.LeftOut) > 0 {
			t.Errorf("%+v", run)
		}
	}
	// In a container the kernel is not ours to ask.
	s, _ = looked(t)
	s.sys.cache = -1
	s.do(servercare.Request{Action: servercare.Check})
	plan = s.lastState().Plan
	if entry := s.lastState().Clean[4]; entry.Part != servercare.PartMemory || entry.Count != 0 || entry.Bytes != 0 {
		t.Errorf("%+v", entry)
	}
	run = s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: memory})
	if run.Failed != servercare.FailedUnsupported || run.FreedMemory != 0 || s.sys.dropped > 0 {
		t.Errorf("%+v", run)
	}
	// The rest can go all the same.
	run = s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: servercare.Parts})
	if run.Failed != "" || run.Removed != 4 || s.sys.dropped > 0 {
		t.Errorf("%+v", run)
	}
}

// The console shows until when the memory waits. It learns that from the note of the
// job and never decides about it.
func TestTheMemoryWaits(t *testing.T) {
	memory := []servercare.Part{servercare.PartMemory}
	s, plan := looked(t)
	if strings.Contains(s.sys.files[servercare.StateFile], "after") {
		t.Error("it waits before it was freed")
	}
	after := func() time.Duration {
		t.Helper()
		for _, entry := range s.lastState().Clean[:4] {
			if entry.After != nil {
				t.Errorf("%s waits", entry.Part)
			}
		}
		if at := s.lastState().Clean[4].After; at != nil {
			return time.Until(*at).Round(time.Minute)
		}
		return 0
	}
	if run := s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: servercare.Parts}); run.Failed != "" || run.FreedMemory == 0 {
		t.Fatalf("%+v", run)
	}
	if got := after(); got != servercare.MemoryPause {
		t.Errorf("right after it: %s", got)
	}
	// A look that fails keeps the rest of the state, but not this.
	s.sys.boot.Since = s.sys.boot.Since.Add(-4 * time.Minute)
	s.pkgs.refresh = fail(servercare.FailedOffline, errors.New("no route"))
	if s.do(servercare.Request{Action: servercare.Check}); after() != 6*time.Minute || s.lastState().Failed == "" {
		t.Errorf("four minutes later: %+v", s.lastState())
	}
	// What the state says does not count, only the note does.
	forged := s.lastState()
	forged.Clean[4].After = nil
	if err := s.write(servercare.StateFile, forged); err != nil {
		t.Fatal(err)
	}
	if run := s.do(servercare.Request{Action: servercare.Clean, Plan: forged.Plan, Parts: memory}); run.Failed != servercare.FailedTooSoon || s.sys.dropped != 1 {
		t.Errorf("%+v", run)
	}
	s.sys.boot.Since = s.sys.boot.Since.Add(-6 * time.Minute)
	if s.do(servercare.Request{Action: servercare.Check}); after() != 0 {
		t.Errorf("ten minutes later: %+v", s.lastState())
	}
	// Another plan than the one the owner saw stops all of it, waiting or not.
	s, plan = looked(t)
	s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: memory})
	plan = s.lastState().Plan
	s.pkgs.unused[0].Name = "linux-image-6.8.0-41-generic"
	if run := s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: servercare.Parts}); run.Failed != servercare.FailedChanged || run.Removed != 0 || len(run.LeftOut) > 0 {
		t.Errorf("%+v", run)
	}
}

func TestCleanThatFails(t *testing.T) {
	for name, c := range map[string]struct {
		change  func(*server)
		parts   []servercare.Part
		failed  string
		removed int
	}{
		"something else now":   {func(s *server) { s.pkgs.unused[0].Name = "linux-image-6.8.0-41-generic" }, servercare.Parts, servercare.FailedChanged, 0},
		"changed but not that": {func(s *server) { s.pkgs.unused[0].Name = "other" }, []servercare.Part{servercare.PartCrashes}, "", 1},
		"apt failed":           {func(s *server) { s.pkgs.removal = fail(servercare.FailedPackages, errors.New("exit 100")) }, servercare.Parts, servercare.FailedPackages, 3},
	} {
		s, plan := looked(t)
		c.change(s)
		run := s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: c.parts})
		if run.Failed != c.failed || run.Removed != c.removed {
			t.Errorf("%s: %+v", name, run)
		}
	}
}

func TestRestart(t *testing.T) {
	for service, want := range map[servercare.Service]string{
		servercare.ServicePostgreSQL: "systemctl restart postgresql@18-main.service",
		servercare.ServicePgBouncer:  "systemctl restart pgbouncer.service",
		servercare.ServiceRedis:      "docker container restart -t 120 redgres-redis",
		servercare.ServiceTunnel:     "systemctl restart cloudflared-redgres.service",
		servercare.ServiceRedgres:    "systemctl restart redgres.service",
	} {
		s, _ := looked(t)
		run := s.do(servercare.Request{Action: servercare.Restart, Service: service})
		if run.Failed != "" || !s.sys.did(want) {
			t.Errorf("%s: %+v, %q", service, run, s.sys.ran)
		}
		if got := strings.Join(s.sys.steps, " "); got != "- restarting checking -" {
			t.Errorf("%s: steps %s", service, got)
		}
	}
}

func TestRestartThatFails(t *testing.T) {
	request := servercare.Request{Action: servercare.Restart, Service: servercare.ServicePostgreSQL}
	unit := "postgresql@18-main.service"
	for name, c := range map[string]struct {
		change func(*server)
		failed string
		tried  bool
	}{
		"not here":     {func(s *server) { s.gone = []string{unit} }, servercare.FailedUnsupported, false},
		"no record":    {func(s *server) { delete(s.sys.files, clusterRecord) }, servercare.FailedUnsupported, false},
		"odd record":   {func(s *server) { s.sys.files[clusterRecord] = "postgres_cluster=18/main;reboot\n" }, servercare.FailedUnsupported, false},
		"no systemd":   {func(s *server) { delete(s.sys.files, "/run/systemd/system") }, servercare.FailedUnsupported, false},
		"does not run": {func(s *server) { s.down = []string{unit} }, servercare.FailedService, true},
	} {
		s, _ := looked(t)
		c.change(s)
		run := s.do(request)
		if run.Failed != c.failed || s.sys.did("systemctl restart") != c.tried {
			t.Errorf("%s: %+v, %q", name, run, s.sys.ran)
		}
	}
}

// The container of a Redis that cannot read its data is there and starts again and again.
func TestRestartOfRedisWaitsForItsAnswer(t *testing.T) {
	request := servercare.Request{Action: servercare.Restart, Service: servercare.ServiceRedis}
	for name, c := range map[string]struct {
		answers error
		down    bool
		failed  string
		says    string
	}{
		"it cannot read its data": {fmt.Errorf("%w: Bad file format reading the append only file", backupops.ErrRedisData), false, servercare.FailedRedisData, "Bad file format"},
		"it ends at its start":    {errors.New("Redis ends at every start"), false, servercare.FailedService, "ends at every start"},
		"it is paused":            {nil, true, servercare.FailedService, "not running: redis"},
		"it works":                {nil, false, "", ""},
	} {
		s, _ := looked(t)
		s.image.answers = c.answers
		if c.down {
			s.down = []string{redisContainer}
		}
		run := s.do(request)
		if output := s.sys.files[servercare.OutputFile]; run.Failed != c.failed || !strings.Contains(output, c.says) || !s.sys.did("docker container restart") {
			t.Errorf("%s: %+v, %q", name, run, output)
		}
		// Another service says nothing about Redis.
		if run := s.do(servercare.Request{Action: servercare.Restart, Service: servercare.ServicePgBouncer}); run.Failed != "" {
			t.Errorf("%s: %+v", name, run)
		}
	}
	// It reads its data for long, and the server goes down meanwhile.
	s, _ := looked(t)
	ctx, cancel := context.WithCancel(t.Context())
	s.image.onAnswers = cancel
	s.ask(request)
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if run := s.lastRun(); run.Failed != "" || !slices.Contains(s.lastState().Services, servercare.ServiceRedis) {
		t.Errorf("%+v, %+v", run, s.lastState().Services)
	}
}

// The message about a Redis that does not answer leads to this restart. The data is in a folder
// of the server.
func TestRestartMakesTheContainerOfRedisAgain(t *testing.T) {
	request := servercare.Request{Action: servercare.Restart, Service: servercare.ServiceRedis}
	s, _ := looked(t)
	s.gone = []string{redisContainer}
	if run := s.do(request); run.Failed != servercare.FailedUnsupported || s.sys.did("docker compose") {
		t.Errorf("a Redis that is not from here: %+v, %q", run, s.sys.ran)
	}
	s.sys.files[redisFile] = ""
	s.do(servercare.Request{Action: servercare.Check})
	if state := s.lastState(); !slices.Contains(state.Services, servercare.ServiceRedis) || !state.RedisUnknown {
		t.Errorf("%+v", state)
	}
	if run := s.do(request); run.Failed != "" || !s.sys.did("docker compose") || s.sys.did("docker container restart") || !slices.Contains(s.lastState().Services, servercare.ServiceRedis) {
		t.Errorf("%+v, %q", run, s.sys.ran)
	}
	if run := s.do(request); run.Failed != "" || !s.sys.did("docker container restart") {
		t.Errorf("%+v, %q", run, s.sys.ran)
	}
}

// A restart under a backup costs it all databases that are not saved yet.
func TestRestartsWaitForABackup(t *testing.T) {
	all := servercare.Request{Action: servercare.Update, Scope: servercare.AllUpdates, Databases: true}
	calm := servercare.Request{Action: servercare.Update, Scope: servercare.AllUpdates}
	service := func(s servercare.Service) servercare.Request {
		return servercare.Request{Action: servercare.Restart, Service: s}
	}
	for name, c := range map[string]struct {
		request servercare.Request
		waits   bool
		steps   string // while the backup ends in time
	}{
		"PostgreSQL":                      {service(servercare.ServicePostgreSQL), true, "- backup restarting checking -"},
		"Redis":                           {service(servercare.ServiceRedis), true, "- backup restarting checking -"},
		"PgBouncer":                       {service(servercare.ServicePgBouncer), false, "- restarting checking -"},
		"Redgres":                         {service(servercare.ServiceRedgres), false, "- restarting checking -"},
		"the server":                      {servercare.Request{Action: servercare.Reboot}, true, "- backup restarting -"},
		"an update of PostgreSQL":         {all, true, "- looking downloading backup installing checking looking -"},
		"an update that restarts nothing": {calm, false, "- looking downloading installing checking looking -"},
	} {
		s, plan := looked(t)
		if c.request.Action == servercare.Update {
			c.request.Plan = plan
		}
		s.backup = 3
		answer, early := s.sys.program, false
		s.sys.program = func(ctx context.Context, out io.Writer, line string) error {
			early = early || strings.Contains(line, "restart ") && s.backup > 0 || line == "systemctl reboot" && s.backup > 0
			return answer(ctx, out, line)
		}
		s.pkgs.onInstall = func() { early = early || s.backup > 0 }
		run := s.do(c.request)
		if steps := strings.Join(s.sys.steps, " "); steps != c.steps || early == c.waits || run.Failed == servercare.FailedBackupRunning {
			t.Errorf("%s: %+v, steps %s, before the backup was over: %v", name, run, steps, early)
		}

		// One that takes too long: nothing is changed, and the same can be asked for again.
		s, plan = looked(t)
		if c.request.Action == servercare.Update {
			c.request.Plan = plan
		}
		s.backup, s.patience = 1<<30, 0
		run = s.do(c.request)
		did := s.sys.did("systemctl restart") || s.sys.did("container restart") || s.sys.did("reboot") || len(s.pkgs.installed) > 0
		if (run.Failed == servercare.FailedBackupRunning) != c.waits || did == c.waits || c.waits && s.details().Plan != plan {
			t.Errorf("%s, and the backup does not end: %+v, did something: %v, plan %q", name, run, did, s.details().Plan)
		}
	}
}

// What restarts nothing goes in first, which can take long enough for a backup to begin.
func TestABackupThatBeginsDuringAnUpdate(t *testing.T) {
	for name, c := range map[string]struct {
		backup   int
		patience time.Duration
		restore  string
		failed   string
		updated  int
		steps    string
	}{
		"it ends in time":     {3, time.Minute, "", "", 3, "installing backup installing checking"},
		"it takes too long":   {1 << 30, 0, "", servercare.FailedBackupRunning, 2, "checking"},
		"a restore comes too": {1 << 30, time.Minute, `{"id":"a","started_at":"2027-01-20T08:00:00Z","step":"restoring"}`, servercare.FailedRestore, 2, "downloading installing checking"},
	} {
		s, plan := looked(t)
		s.patience, s.pkgs.done = c.patience, c.updated
		s.pkgs.onInstall = func() {
			if len(s.pkgs.installed) == 1 {
				s.backup = c.backup
				if c.restore != "" {
					s.sys.files[backupwork.RestoreRunFile] = c.restore
				}
			} else if s.backup != 0 {
				t.Errorf("%s: PostgreSQL restarts while the backup is there %d times more", name, s.backup)
			}
		}
		run := s.do(servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates, Databases: true})
		if steps := strings.Join(s.sys.steps, " "); run.Failed != c.failed || run.Updated != c.updated || len(s.pkgs.installed) != c.updated-1 || !strings.Contains(steps, c.steps) {
			t.Errorf("%s: %+v, installed %v, steps %s", name, run, s.pkgs.installed, steps)
		}
	}
}

// The unit of the tunnel is installed before there is a domain.
func TestTunnelWithoutADomain(t *testing.T) {
	s, _ := looked(t)
	delete(s.sys.files, tunnelToken)
	if run := s.do(servercare.Request{Action: servercare.Restart, Service: servercare.ServiceTunnel}); run.Failed != servercare.FailedUnsupported || s.sys.did("systemctl restart") {
		t.Errorf("%+v", run)
	}
}

func TestNothingButALookWhileARestoreRuns(t *testing.T) {
	const running, over = `{"id":"a","database":"\"ended_at\":","started_at":"2027-01-20T08:00:00Z","step":"restoring"}`,
		`{"id":"a","started_at":"2027-01-20T08:00:00Z","ended_at":"2027-01-20T08:01:00Z"}`
	for name, c := range map[string]struct {
		record, state string
		journal       bool
		refused       bool
	}{
		"it runs":                                {running, "active", false, true},
		"it begins again after a kill":           {running, "activating", true, true},
		"it is over, and its job still runs":     {over, "active", false, false},
		"it is over, and its job cleans up":      {over, "active", true, true},
		"it was cut off, and its job gave it up": {running, "failed", true, false},
		"there was none yet":                     {"", "inactive", false, false},
		"systemd does not say":                   {running, "", false, true},
	} {
		for _, request := range []servercare.Request{
			{Action: servercare.Update, Scope: servercare.AllUpdates},
			{Action: servercare.Clean, Parts: []servercare.Part{servercare.PartImages}},
			{Action: servercare.Restart, Service: servercare.ServiceRedis},
			{Action: servercare.Reboot},
			{Action: servercare.Upgrade, Version: "1.5.0"},
			{Action: servercare.Check},
		} {
			s, plan := looked(t)
			if request.Plan = ""; request.Action == servercare.Update || request.Action == servercare.Clean {
				request.Plan = plan
			}
			if c.record != "" {
				s.sys.files[backupwork.RestoreRunFile] = c.record
			}
			if c.journal {
				s.sys.files[restoreJournal] = "{}"
			}
			answer, seen := s.sys.program, false
			s.sys.program = func(ctx context.Context, out io.Writer, line string) error {
				if strings.HasPrefix(line, "systemctl show") && strings.HasSuffix(line, " redgres-restore.service") {
					// The restore job reads this record, so it has to be there already.
					var run servercare.Run
					seen = json.Unmarshal([]byte(s.sys.files[servercare.RunFile]), &run) == nil && run.Action == request.Action && run.EndedAt == nil
					_, err := io.WriteString(out, "LoadState=loaded\nActiveState="+c.state+"\n")
					return err
				}
				return answer(ctx, out, line)
			}
			s.sys.ran = nil
			run := s.do(request)
			refused := c.refused && request.Action != servercare.Check
			if run.Failed == servercare.FailedRestore != refused || refused && !seen {
				t.Errorf("%s, %s: failed %q, the record was there before: %v", name, request.Action, run.Failed, seen)
			}
			if refused && (s.sys.did("restart") || s.sys.did("reboot") || s.sys.did("upgrade.sh") || len(s.pkgs.installed) > 0) {
				t.Errorf("%s, %s: it did something: %q", name, request.Action, s.sys.ran)
			}
		}
	}
}

func TestReboot(t *testing.T) {
	s, _ := looked(t)
	s.sys.boot.Since = time.Now().Add(-5 * time.Minute)
	if run := s.do(servercare.Request{Action: servercare.Reboot}); run.Failed != servercare.FailedTooSoon || s.sys.did("reboot") {
		t.Errorf("%+v, %q", run, s.sys.ran)
	}
	s.sys.boot.Since = time.Now().Add(-11 * time.Minute)
	s.pkgs.idle = fail(servercare.FailedBusy, errors.New("apt"))
	if run := s.do(servercare.Request{Action: servercare.Reboot}); run.Failed != servercare.FailedBusy || s.sys.did("reboot") {
		t.Errorf("%+v, %q", run, s.sys.ran)
	}
	s.pkgs.idle = nil
	answer := s.sys.program
	s.sys.files["/run/redgres-release/lock"] = ""
	s.sys.program = func(ctx context.Context, out io.Writer, line string) error {
		// Every account can lock /opt/redgres, so that must not count.
		if line == "flock --nonblock /run/redgres-release/lock /bin/true" {
			return errors.New("exit status 1")
		}
		return answer(ctx, out, line)
	}
	if run := s.do(servercare.Request{Action: servercare.Reboot}); run.Failed != servercare.FailedBusy || s.sys.did("reboot") {
		t.Errorf("during an update of Redgres: %+v, %q", run, s.sys.ran)
	}
	// Free, and before the first update there is nothing to lock.
	s.sys.program = answer
	if run := s.do(servercare.Request{Action: servercare.Reboot}); run.Failed != servercare.FailedInternal || !s.sys.did("flock --nonblock /run/redgres-release/lock") {
		t.Errorf("%+v, %q", run, s.sys.ran)
	}
	delete(s.sys.files, "/run/redgres-release/lock")
	s.sys.ran = nil
	if run := s.do(servercare.Request{Action: servercare.Reboot}); run.Failed != servercare.FailedInternal || s.sys.did("flock") || !s.sys.did("systemctl reboot") {
		t.Errorf("the server did not go down: %+v, %q", run, s.sys.ran)
	}

	// systemd ends the job while the server goes down. Then the run stays open.
	s.goDown = time.Minute
	ctx, cancel := context.WithCancel(t.Context())
	before := s.sys.program
	s.sys.program = func(c context.Context, out io.Writer, line string) error {
		if line == "systemctl reboot" {
			cancel()
			return nil
		}
		return before(c, out, line)
	}
	s.ask(servercare.Request{Action: servercare.Reboot})
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if run := s.lastRun(); run.EndedAt != nil || run.Failed != "" || run.Step != servercare.StepRestarting || run.BootID != "kernel-1" {
		t.Errorf("%+v", run)
	}
	if s.sys.request != "" {
		t.Error("the request is still there")
	}
}

func TestUpgrade(t *testing.T) {
	want := "bash -p " + scriptCopy + " --expect 1.5.0"
	for name, c := range map[string]struct {
		version string
		change  func(*server)
		install func(*server) error
		failed  string
		tried   bool
	}{
		"works":              {"1.5.0", func(*server) {}, func(s *server) error { s.sys.files[currentDir+"/VERSION"] = "1.5.0\n"; return nil }, "", true},
		"newer one meantime": {"1.4.9", func(*server) {}, nil, servercare.FailedChanged, false},
		"installed already":  {"1.5.0", func(s *server) { s.sys.files[currentDir+"/VERSION"] = "1.5.0\n" }, nil, servercare.FailedChanged, false},
		"an older one":       {"1.5.0", func(s *server) { s.sys.files[currentDir+"/VERSION"] = "1.10.0\n" }, nil, servercare.FailedChanged, false},
		"offline":            {"1.5.0", func(s *server) { s.sys.online = false }, nil, servercare.FailedOffline, false},
		"no script":          {"1.5.0", func(s *server) { delete(s.sys.files, upgradeScript) }, nil, servercare.FailedUnsupported, false},
		"script failed":      {"1.5.0", func(*server) {}, func(*server) error { return errors.New("exit status 1") }, servercare.FailedUpgrade, true},
		"still the old one":  {"1.5.0", func(*server) {}, func(*server) error { return nil }, servercare.FailedUpgrade, true},
		"console is down": {"1.5.0", func(*server) {}, func(s *server) error {
			s.down = []string{"redgres.service"}
			return errors.New("exit status 1")
		}, servercare.FailedService, true},
	} {
		s, _ := looked(t)
		c.change(s)
		before := s.sys.program
		s.sys.program = func(ctx context.Context, out io.Writer, line string) error {
			if strings.HasPrefix(line, "bash ") {
				if line != want || s.sys.modes[scriptCopy] != 0o700 || !s.sys.Exists(scriptCopy) {
					t.Errorf("%s: %s", name, line)
				}
				return c.install(s)
			}
			return before(ctx, out, line)
		}
		run := s.do(servercare.Request{Action: servercare.Upgrade, Version: c.version})
		if run.Failed != c.failed || s.sys.did("bash ") != c.tried {
			t.Errorf("%s: %+v, %q", name, run, s.sys.ran)
		}
		if s.sys.Exists(scriptCopy) {
			t.Errorf("%s: the copy of the script is still there", name)
		}
		if r := s.lastState().Release; c.failed == servercare.FailedChanged && (r.Latest != "1.5.0" || r.Newer != servercare.Newer("1.5.0", r.Installed)) {
			t.Errorf("%s: the console still shows %+v", name, r)
		}
	}
}
