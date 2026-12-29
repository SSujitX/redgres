package carejob

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

func names(list []servercare.Package) string {
	var s []string
	for _, p := range list {
		s = append(s, p.Name)
	}
	return strings.Join(s, " ")
}

func TestLook(t *testing.T) {
	s, plan := looked(t)
	state := s.lastState()
	if len(plan) != 32 || state.Failed != "" || time.Since(state.At) > time.Minute {
		t.Errorf("plan %q, failed %q, at %s", plan, state.Failed, state.At)
	}
	if names(state.Packages) != "libc6 nano postgresql-18" || state.PackageCount != 3 || state.SecurityCount != 1 || !state.Automatic {
		t.Errorf("packages: %+v", state)
	}
	if !reflect.DeepEqual(state.Services, servercare.Services) {
		t.Errorf("services: %v", state.Services)
	}
	want := []servercare.Unused{
		{Part: servercare.PartDownloads, Bytes: 50, Count: 1, Items: []string{"nano_7.1_amd64.deb"}},
		{Part: servercare.PartPackages, Bytes: 1000, Count: 1, Items: []string{"linux-image-6.8.0-40-generic"}},
		{Part: servercare.PartImages, Bytes: 700, Count: 1, Items: []string{oldRedis}},
		{Part: servercare.PartCrashes, Bytes: 5, Count: 1, Items: []string{"_usr_bin.crash"}},
		{Part: servercare.PartMemory, Bytes: 3000, Count: 1, Items: []string{}},
	}
	if !reflect.DeepEqual(state.Clean, want) {
		t.Errorf("clean: %+v", state.Clean)
	}
	if r := state.Release; r.Installed != "1.4.0" || r.Latest != "1.5.0" || !r.Newer || r.From != "" || versions(r) != "1.5.0 1.4.0" || r.NotesCut {
		t.Errorf("release: %+v", r)
	}
	if got := strings.Join(s.sys.steps, " "); got != "- looking -" {
		t.Errorf("steps: %s", got)
	}
	for _, file := range []string{servercare.RunFile, servercare.StateFile} {
		if s.sys.modes[file] != 0o644 {
			t.Errorf("%s has mode %o", file, s.sys.modes[file])
		}
	}

	// The same server has the same plan, whatever is in its memory. Another version
	// is another plan.
	s.sys.cache = 9000
	s.do(servercare.Request{Action: servercare.Check})
	if again := s.lastState().Plan; again != plan {
		t.Errorf("the plan changed on its own: %s, %s", plan, again)
	}
	s.pkgs.offered[1].To = "7.3"
	s.do(servercare.Request{Action: servercare.Check})
	if s.lastState().Plan == plan {
		t.Error("another version has the same plan")
	}
}

func TestLookSaysWhatNeedsARestart(t *testing.T) {
	s := newServer(t)
	s.sys.files["/run/reboot-required"] = ""
	s.sys.files["/run/reboot-required.pkgs"] = "linux-base\nlibc6\nlibc6\n<script>\n"
	s.sys.old = []string{"/system.slice/postgresql@18-main.service"}
	s.gone = []string{"cloudflared-redgres.service"}
	s.do(servercare.Request{Action: servercare.Check})
	state := s.lastState()
	if !state.RebootNeeded || strings.Join(state.RebootFor, " ") != "libc6 linux-base" {
		t.Errorf("reboot: %v %q", state.RebootNeeded, state.RebootFor)
	}
	if !slices.Equal(state.RestartNeeded, []servercare.Service{servercare.ServicePostgreSQL}) {
		t.Errorf("restart: %v", state.RestartNeeded)
	}
	if slices.Contains(state.Services, servercare.ServiceTunnel) || len(state.Services) != 4 {
		t.Errorf("services: %v", state.Services)
	}
	// The restart settles it, and the plan stays what the owner sees.
	s.sys.old = nil
	s.do(servercare.Request{Action: servercare.Restart, Service: servercare.ServicePostgreSQL})
	if after := s.lastState(); len(after.RestartNeeded) != 0 || after.Plan != state.Plan || after.PackageCount != state.PackageCount || !after.RebootNeeded {
		t.Errorf("after the restart: %+v", after)
	}
	// The server restarts. Redis can read its data for many minutes, and the look waits for it.
	s.sys.boot.Mark = "the next one"
	s.sys.files[redisFile] = ""
	for _, name := range rebootFiles {
		delete(s.sys.files, name)
	}
	s.image.onAnew = func(func() bool) error {
		if after := s.lastState(); after.RebootNeeded || len(after.RebootFor) != 0 || after.Plan != state.Plan || s.details().Boot == "the next one" {
			t.Errorf("while Redis reads its data: %+v", after)
		}
		return nil
	}
	if err := s.Run(t.Context()); err != nil || s.image.anew != 1 || s.details().Boot != "the next one" {
		t.Errorf("after the start of the server: %v, %d times", err, s.image.anew)
	}
}

func TestLongListsAreCutAndCounted(t *testing.T) {
	s := newServer(t)
	s.pkgs.offered = nil
	for i := range servercare.MaxPackages + 7 {
		s.pkgs.offered = append(s.pkgs.offered, servercare.Package{Name: "p" + strings.Repeat("x", i%50), From: "1", To: "2"})
		s.pkgs.downloads = append(s.pkgs.downloads, File{Name: "a.deb", Bytes: 1})
	}
	s.do(servercare.Request{Action: servercare.Check})
	state := s.lastState()
	if len(state.Packages) != servercare.MaxPackages || state.PackageCount != servercare.MaxPackages+7 {
		t.Errorf("%d packages, count %d", len(state.Packages), state.PackageCount)
	}
	if c := state.Clean[0]; len(c.Items) != servercare.MaxItems || c.Count != servercare.MaxPackages+8 {
		t.Errorf("%d downloads, count %d", len(c.Items), c.Count)
	}
}

func TestFailedLookKeepsTheOneBefore(t *testing.T) {
	s, plan := looked(t)
	before := s.lastState()
	s.pkgs.refresh = fail(servercare.FailedOffline, errors.New("no route"))
	if run := s.do(servercare.Request{Action: servercare.Check}); run.Failed != servercare.FailedOffline {
		t.Fatalf("%+v", run)
	}
	state := s.lastState()
	if state.Failed != servercare.FailedOffline || state.Plan != plan || !state.At.Equal(before.At) || state.PackageCount != 3 {
		t.Errorf("%+v", state)
	}

	// The very first one has nothing before it, and still no list is null.
	s = newServer(t)
	s.pkgs.refresh = fail(servercare.FailedBusy, errors.New("locked"))
	s.do(servercare.Request{Action: servercare.Check})
	body := s.sys.files[servercare.StateFile]
	if strings.Contains(body, "null") || len(s.lastState().Clean) != len(servercare.Parts) {
		t.Error(body)
	}
}

func TestGitHubDoesNotStopTheLook(t *testing.T) {
	for _, answer := range []string{"", "https://github.com/login", "https://github.com/SSujitX/redgres/releases", releasePage + "1.5.0; reboot", releasePage + "1.5.0-rc1",
		"https://github.com/SSujitX/redgres/releases/tag/nightly", "https://evil.example/SSujitX/redgres/releases/tag/v1.5.0"} {
		s := newServer(t)
		s.sys.latest, s.sys.online = answer, answer != ""
		run := s.do(servercare.Request{Action: servercare.Check})
		if r := s.lastState().Release; run.Failed != "" || r.Failed != servercare.FailedOffline || r.Latest != "" || r.Newer || r.Installed != "1.4.0" {
			t.Errorf("%q: %q %+v", answer, run.Failed, r)
		}
	}
}

func TestWithoutAKnownPackageManager(t *testing.T) {
	s := newServer(t)
	s.packages = nil
	if run := s.do(servercare.Request{Action: servercare.Check}); run.Failed != "" {
		t.Fatalf("%+v", run)
	}
	state := s.lastState()
	if state.Failed != servercare.FailedUnsupported || state.Release.Latest != "1.5.0" || len(state.Services) != 5 || state.Plan == "" {
		t.Errorf("%+v", state)
	}
	for _, req := range []servercare.Request{
		{Action: servercare.Update, Plan: state.Plan, Scope: servercare.AllUpdates},
		{Action: servercare.Clean, Plan: state.Plan, Parts: servercare.Parts},
	} {
		if run := s.do(req); run.Failed != servercare.FailedUnsupported {
			t.Errorf("%s: %+v", req.Action, run)
		}
	}
	if run := s.do(servercare.Request{Action: servercare.Restart, Service: servercare.ServiceRedis}); run.Failed != "" {
		t.Errorf("%+v", run)
	}
}

func TestRequestsThatAreNotAnswered(t *testing.T) {
	good := servercare.Request{ID: strings.Repeat("a", 32), At: time.Now().UTC(), Action: servercare.Reboot}
	encode := func(change func(*servercare.Request)) string {
		req := good
		change(&req)
		body, _ := json.Marshal(req)
		return string(body)
	}
	for name, body := range map[string]string{
		"old":           encode(func(r *servercare.Request) { r.At = r.At.Add(-servercare.RequestLife - time.Second) }),
		"future":        encode(func(r *servercare.Request) { r.At = r.At.Add(time.Minute) }),
		"no time":       encode(func(r *servercare.Request) { r.At = time.Time{} }),
		"bad id":        encode(func(r *servercare.Request) { r.ID = "../../etc/passwd" }),
		"unknown field": strings.Replace(encode(func(*servercare.Request) {}), "{", `{"command":"id",`, 1),
		"two":           strings.Repeat(encode(func(*servercare.Request) {}), 2),
		"cut":           encode(func(*servercare.Request) {})[:40],
		"no object":     `"reboot"`,
		"null":          "null",
		"nothing":       " ",
	} {
		s, _ := looked(t)
		before := s.sys.files[servercare.RunFile]
		s.sys.request, s.sys.ran = body, nil
		if err := s.Run(t.Context()); err != nil {
			t.Error(name, err)
		}
		if s.sys.did("reboot") || s.sys.files[servercare.RunFile] != before {
			t.Errorf("%s was answered: %q", name, s.sys.ran)
		}
		if s.sys.request != "" {
			t.Errorf("%s is still there", name)
		}
	}

	// A file that the server refuses to read, in a place where it cannot be
	// removed, does not hold the job.
	s, _ := looked(t)
	s.sys.refused, s.sys.stuck = errors.New("a pipe"), errors.New("a directory")
	if err := s.Run(t.Context()); err != nil {
		t.Error(err)
	}
}

// Whoever has taken over the console can put a folder in the place of the request,
// and the console could never write one again. The journal says where the folder
// went, also right after another refusal, but not every time.
func TestFolderInPlaceOfTheRequest(t *testing.T) {
	s, _ := looked(t)
	journal := &strings.Builder{}
	s.log = slog.New(slog.NewTextHandler(journal, nil))
	s.sys.request = "nonsense"
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	for range 3 {
		s.sys.refused, s.sys.folder = errors.New("the request is not a regular file"), true
		if err := s.Run(t.Context()); err != nil || s.sys.folder || s.stuck {
			t.Fatalf("%v, still there: %v", err, s.sys.folder)
		}
	}
	if text := journal.String(); strings.Count(text, servercare.RequestFile+".aside-x") != 1 || strings.Count(text, "\n") != 2 {
		t.Error(text)
	}
	if run := s.do(servercare.Request{Action: servercare.Check}); run.Failed != "" {
		t.Errorf("%+v", run)
	}
}

// The console withdraws a request at the moment when the job has read it, and
// writes down that nothing was done.
func TestWithdrawnRequest(t *testing.T) {
	s, _ := looked(t)
	before := s.sys.files[servercare.RunFile]
	s.sys.withdrawn = true
	s.ask(servercare.Request{Action: servercare.Reboot})
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if s.sys.did("reboot") || s.sys.files[servercare.RunFile] != before {
		t.Errorf("%q", s.sys.ran)
	}
}

// Whoever has taken over the console can write a request all the time, but no text
// of their own into the journal of the system, and not many lines.
func TestRefusedRequestsLeaveTheJournalAlone(t *testing.T) {
	s, _ := looked(t)
	journal := &strings.Builder{}
	s.log = slog.New(slog.NewTextHandler(journal, nil))
	for range 2 {
		journal.Reset()
		for _, body := range []string{
			`{"` + strings.Repeat("noise", 600) + `":1}`,
			`{"action":"noise`,
			`{"id":"` + strings.Repeat("d", 32) + `","at":"` + time.Now().UTC().Format(time.RFC3339) + `","action":"restart","service":"noise"}`,
		} {
			for range 5 {
				s.sys.request = body
				if err := s.Run(t.Context()); err != nil {
					t.Fatal(err)
				}
			}
		}
		if text := journal.String(); strings.Count(text, "\n") != 1 || strings.Contains(text, "noise") || !strings.Contains(text, errUnreadable.Error()) {
			t.Errorf("%d bytes: %.500s", len(text), text)
		}
		s.sys.boot.Since = s.sys.boot.Since.Add(-refusalPause)
	}
}

// systemd starts the job again for as long as the request is there.
func TestPauseWhenTheRequestCannotBeRemoved(t *testing.T) {
	s, _ := looked(t)
	run := func() time.Duration {
		start := time.Now()
		_ = s.Run(t.Context())
		return time.Since(start)
	}
	s.pause = 30 * time.Millisecond
	s.sys.refused, s.sys.stuck = errors.New("a directory"), errors.New("not empty")
	if took := run(); took < s.pause {
		t.Errorf("only %s", took)
	}
	s.pause = time.Hour
	s.stuck, s.sys.refused, s.sys.stuck = false, nil, nil // another start
	if took := run(); took > time.Minute {
		t.Errorf("%s", took)
	}
}

func TestInvalidRequestGetsAnAnswer(t *testing.T) {
	s, _ := looked(t)
	id := s.ask(servercare.Request{Action: servercare.Restart, Service: "sshd; reboot", Version: "x"})
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	run := s.lastRun()
	if run.ID != id || run.Failed != servercare.FailedInvalid || run.EndedAt == nil {
		t.Errorf("%+v", run)
	}
	if body := s.sys.files[servercare.RunFile]; strings.Contains(body, "sshd") {
		t.Errorf("the request came through: %s", body)
	}
}

func TestSameRequestIsAnsweredOnce(t *testing.T) {
	s, _ := looked(t)
	s.sys.stuck = errors.New("read only")
	id := s.ask(servercare.Request{Action: servercare.Restart, Service: servercare.ServicePgBouncer})
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	// Unless it can be removed, nothing is done at all.
	if run := s.lastRun(); run.ID != id || run.Failed != servercare.FailedInternal || s.sys.did("systemctl restart") {
		t.Errorf("%+v %q", run, s.sys.ran)
	}
	s.sys.ran = nil
	for range 2 {
		if err := s.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	if s.sys.did("systemctl restart") {
		t.Error("the request was answered again")
	}
}

func TestNothingIsDoneWithoutARecord(t *testing.T) {
	s, plan := looked(t)
	s.sys.full = true
	s.do(servercare.Request{Action: servercare.Update, Plan: plan, Scope: servercare.AllUpdates, Databases: true})
	if len(s.pkgs.installed) > 0 {
		t.Error("packages were installed")
	}
	// A clean-up is the way out of a full disk.
	s.do(servercare.Request{Action: servercare.Clean, Plan: plan, Parts: []servercare.Part{servercare.PartDownloads}})
	if len(s.pkgs.removed) != 1 {
		t.Error("nothing was removed")
	}
}

func TestRunWithoutAnEnd(t *testing.T) {
	start := time.Now().UTC().Add(-10 * time.Minute)
	for name, c := range map[string]struct {
		action servercare.Action
		boot   Boot
		failed string
	}{
		"killed":                   {servercare.Update, Boot{ID: "a", Mark: "a/1", Since: start.Add(-time.Hour)}, servercare.FailedInterrupted},
		"server went down":         {servercare.Update, Boot{ID: "b", Mark: "b/1", Since: start.Add(time.Minute)}, servercare.FailedInterrupted},
		"server did not restart":   {servercare.Reboot, Boot{ID: "a", Mark: "a/1", Since: start.Add(-time.Hour)}, servercare.FailedInterrupted},
		"server restarted":         {servercare.Reboot, Boot{ID: "b", Mark: "b/1", Since: start.Add(time.Minute)}, ""},
		"container restarted":      {servercare.Reboot, Boot{ID: "a", Mark: "a/2", Since: start.Add(time.Minute)}, ""},
		"clock was wrong at start": {servercare.Reboot, Boot{ID: "b", Mark: "b/1", Since: start.Add(-time.Minute)}, ""},
	} {
		s, _ := looked(t)
		s.sys.boot = c.boot
		body, _ := json.Marshal(servercare.Run{
			Request:   servercare.Request{ID: strings.Repeat("c", 32), At: start, Action: c.action},
			StartedAt: start, BootID: "a", Step: servercare.StepInstalling,
		})
		s.sys.files[servercare.RunFile] = string(body)
		if err := s.Run(t.Context()); err != nil {
			t.Fatal(err)
		}
		run := s.lastRun()
		if run.EndedAt == nil || run.EndedAt.Before(run.StartedAt) || run.Failed != c.failed || run.Step != "" {
			t.Errorf("%s: %+v", name, run)
		}
		// The plan from before may not be used any more, and there is a new one.
		if s.details().Boot != c.boot.Mark {
			t.Errorf("%s: no look afterwards", name)
		}
	}
}

func TestLooksByItselfOnceADay(t *testing.T) {
	s, _ := looked(t)
	s.sys.ran = nil
	before := s.sys.files[servercare.RunFile]
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if len(s.sys.ran) > 0 {
		t.Errorf("a look so soon: %q", s.sys.ran)
	}
	state := s.lastState()
	state.At = state.At.Add(-25 * time.Hour)
	if err := s.write(servercare.StateFile, state); err != nil {
		t.Fatal(err)
	}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	if time.Since(s.lastState().At) > time.Minute {
		t.Error("no look after a day")
	}
	if s.sys.files[servercare.RunFile] != before {
		t.Error("a look that nobody asked for changed the last action")
	}
}

func TestRequestComesBeforeTheDailyLook(t *testing.T) {
	s := newServer(t)
	held := make(chan struct{})
	first := true
	s.packages = &slowPackages{fakePackages: s.pkgs, wait: func(ctx context.Context) error {
		if !first {
			return nil
		}
		first = false
		s.ask(servercare.Request{Action: servercare.Restart, Service: servercare.ServiceTunnel})
		close(held)
		<-ctx.Done()
		return ctx.Err()
	}}
	if err := s.Run(t.Context()); err != nil {
		t.Fatal(err)
	}
	<-held
	if run := s.lastRun(); run.Action != servercare.Restart || run.Failed != "" {
		t.Errorf("%+v", run)
	}
	if s.lastState().At.IsZero() {
		t.Error("the look was not done later")
	}
}

type slowPackages struct {
	*fakePackages
	wait func(context.Context) error
}

func (p *slowPackages) Refresh(ctx context.Context) error { return p.wait(ctx) }

func TestStoppedInTheMiddle(t *testing.T) {
	s, _ := looked(t)
	ctx, cancel := context.WithCancel(t.Context())
	s.packages = &slowPackages{fakePackages: s.pkgs, wait: func(ctx context.Context) error {
		cancel()
		<-ctx.Done()
		return ctx.Err()
	}}
	before := s.sys.files[servercare.StateFile]
	s.ask(servercare.Request{Action: servercare.Check})
	if err := s.Run(ctx); err != nil {
		t.Fatal(err)
	}
	if run := s.lastRun(); run.Failed != servercare.FailedInterrupted || run.EndedAt == nil {
		t.Errorf("%+v", run)
	}
	if s.sys.files[servercare.StateFile] != before {
		t.Error("the state changed")
	}
}

func TestPanicEndsTheRun(t *testing.T) {
	s, _ := looked(t)
	s.packages = &slowPackages{fakePackages: s.pkgs, wait: func(context.Context) error { panic("no") }}
	if run := s.do(servercare.Request{Action: servercare.Check}); run.Failed != servercare.FailedInternal || run.EndedAt == nil {
		t.Errorf("%+v", run)
	}
}

func TestWaitingIsAStepOfItsOwn(t *testing.T) {
	s := newServer(t)
	s.run.ID = "x"
	s.sys.steps = nil
	for _, step := range []string{servercare.StepLooking, servercare.StepWaiting, servercare.StepWaiting, "", "", servercare.StepInstalling} {
		s.step(step)
	}
	if got := strings.Join(s.sys.steps, " "); got != "looking waiting looking installing" {
		t.Error(got)
	}
}

func TestNewKnowsApt(t *testing.T) {
	sys := newFakeSystem()
	if j := New(sys, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); j.packages != nil {
		t.Error("a package manager on a system without one")
	}
	sys.files[aptGet] = ""
	if j := New(sys, nil, slog.New(slog.NewTextHandler(io.Discard, nil))); j.packages == nil {
		t.Error("apt was not found")
	}
}
