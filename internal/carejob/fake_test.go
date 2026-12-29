package carejob

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/servercare"
)

// fakeSystem is a server in memory. What a program does is up to program.
type fakeSystem struct {
	files   map[string]string
	modes   map[string]fs.FileMode
	denied  map[string]error // files that cannot be read or written, and why
	full    bool             // nothing can be written
	asking  sync.Mutex       // the job looks for a request while it looks at the server
	request string
	refused error
	stuck   error // why the request cannot be removed
	folder  bool  // a folder with something in it stands in its place
	// withdrawn: the console removes the request right after the job has read it
	withdrawn bool
	boot      Boot
	free      int64
	cache     int64
	dropped   int
	busy      int // how often the lock of the package manager is taken; -1 is always
	held      int // how many locks of it the job has
	old       []string
	latest    string
	releases  string // the list of releases; empty when GitHub does not send it
	online    bool
	family    hostsystem.Family
	kernel    string
	program   func(ctx context.Context, out io.Writer, line string) error

	ran   []string
	steps []string
	// counts is every count of an installation that the console could read, as
	// "done/total", without repeats.
	counts []string
}

func newFakeSystem() *fakeSystem {
	return &fakeSystem{
		files: map[string]string{
			"/run/systemd/system":       "",
			docker:                      "",
			tunnelToken:                 "",
			clusterRecord:               "postgres_cluster=18/main\n",
			currentDir + "/VERSION":     "1.4.0\n",
			upgradeScript:               "#!/bin/bash\n",
			pinnedImages:                "redis:8.2.9@sha256:" + strings.Repeat("a", 64),
			crashes + "/_usr_bin.crash": "12345",
			crashes + "/vmcore":         "kernel",
		},
		modes:  map[string]fs.FileMode{},
		boot:   Boot{ID: "kernel-1", Since: time.Now().Add(-time.Hour), Mark: "kernel-1/1"},
		free:   10 << 30,
		cache:  3000,
		latest: releasePage + "1.5.0",
		releases: `[{"tag_name":"v1.5.0","published_at":"2027-01-20T08:00:00Z","body":"### Upgrade notes\n- Read this.\n### Fixed\n- A mistake."},
			{"tag_name":"v1.4.0","published_at":"2027-01-10T08:00:00Z","body":"### Added\n- A page."},
			{"tag_name":"v1.3.0","published_at":"2026-12-24T03:24:25Z","body":"### Added\n- Something old."}]`,
		online: true,
	}
}

func (f *fakeSystem) Lock(context.Context) (func(), error) { return func() {}, nil }
func (f *fakeSystem) Boot() (Boot, error)                  { return f.boot, nil }

func (f *fakeSystem) Request() ([]byte, error) {
	f.asking.Lock()
	defer f.asking.Unlock()
	if f.refused != nil {
		return nil, f.refused
	}
	if f.request == "" {
		return nil, fs.ErrNotExist
	}
	return []byte(f.request), nil
}

func (f *fakeSystem) DropRequest() (string, error) {
	f.asking.Lock()
	defer f.asking.Unlock()
	if f.stuck != nil {
		return "", f.stuck
	}
	if f.folder {
		f.folder, f.refused = false, nil
		return servercare.RequestFile + ".aside-x", nil
	}
	if f.request == "" && f.refused == nil || f.withdrawn {
		f.request = ""
		return "", fs.ErrNotExist
	}
	f.request, f.refused = "", nil
	return "", nil
}

func (f *fakeSystem) Read(name string) ([]byte, error) {
	if err := f.denied[name]; err != nil {
		return nil, err
	}
	body, ok := f.files[name]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return []byte(body), nil
}

func (f *fakeSystem) Write(name string, body []byte, mode fs.FileMode) error {
	if f.full {
		return errors.New("no space left on device")
	}
	if err := f.denied[name]; err != nil {
		return err
	}
	f.files[name], f.modes[name] = string(body), mode
	if name == servercare.RunFile {
		var run servercare.Run
		if err := json.Unmarshal(body, &run); err != nil {
			return err
		}
		f.steps = append(f.steps, cmp.Or(run.Step, "-"))
		if count := fmt.Sprintf("%d/%d", run.Done, run.Total); run.Total > 0 && !slices.Contains(f.counts[max(0, len(f.counts)-1):], count) {
			f.counts = append(f.counts, count)
		}
	}
	return nil
}

func (f *fakeSystem) Remove(name string) error { delete(f.files, name); return nil }

func (f *fakeSystem) Exists(name string) bool { _, ok := f.files[name]; return ok }

type memory struct{ body []byte }

func (m *memory) WriteAt(p []byte, at int64) (int, error) {
	m.body = append(m.body[:at], p...)
	return len(p), nil
}
func (m *memory) Truncate(size int64) error { m.body = m.body[:size]; return nil }
func (m *memory) Close() error              { return nil }

type keptMemory struct {
	memory
	sys *fakeSystem
}

func (m *keptMemory) Close() error { m.sys.files[servercare.OutputFile] = string(m.body); return nil }

func (f *fakeSystem) Output() (OutputFile, error) { return &keptMemory{sys: f}, nil }

func (f *fakeSystem) Files(dir string) ([]File, error) {
	var list []File
	for name, body := range f.files {
		if path.Dir(name) == dir {
			list = append(list, File{Name: path.Base(name), Bytes: int64(len(body))})
		}
	}
	slices.SortFunc(list, func(a, b File) int { return cmp.Compare(a.Name, b.Name) })
	return list, nil
}

func (f *fakeSystem) Folders(dir string) ([]string, error) {
	var list []string
	for name := range f.files {
		if rest, ok := strings.CutPrefix(name, dir+"/"); ok && strings.Contains(rest, "/") {
			first, _, _ := strings.Cut(rest, "/")
			list = append(list, first)
		}
	}
	slices.Sort(list)
	return slices.Compact(list), nil
}

func (f *fakeSystem) Delete(dir string, file File) error {
	if int64(len(f.files[dir+"/"+file.Name])) != file.Bytes {
		return errors.New("another file now")
	}
	delete(f.files, dir+"/"+file.Name)
	return nil
}

func (f *fakeSystem) FileCache() int64     { return f.cache }
func (f *fakeSystem) DropFileCache() error { f.cache, f.dropped = 200, f.dropped+1; return nil }

func (f *fakeSystem) Free(string) (uint64, int64, error) { return 1, f.free, nil }

func (f *fakeSystem) TryLock(string) (func(), error) {
	if f.busy != 0 {
		f.busy--
		return nil, nil
	}
	f.held++
	return func() { f.held-- }, nil
}

func (f *fakeSystem) Run(ctx context.Context, out io.Writer, _ []string, program string, args ...string) error {
	line := path.Base(program) + " " + strings.Join(args, " ")
	f.ran = append(f.ran, line)
	if f.program == nil {
		return nil
	}
	return f.program(ctx, out, line)
}

func (f *fakeSystem) Kernel() string            { return cmp.Or(f.kernel, "6.8.0-51-generic") }
func (f *fakeSystem) Family() hostsystem.Family { return cmp.Or(f.family, hostsystem.Debian) }

func (f *fakeSystem) Outdated(cgroup string) bool { return slices.Contains(f.old, cgroup) }

func (f *fakeSystem) Get(_ context.Context, url string) ([]byte, error) {
	if !f.online || url != releaseList || f.releases == "" {
		return nil, errors.New("no route to host")
	}
	return []byte(f.releases), nil
}

func (f *fakeSystem) LeadsTo(_ context.Context, url string) (string, error) {
	if !f.online || url != latestRelease {
		return "", errors.New("no route to host")
	}
	return f.latest, nil
}

func (f *fakeSystem) did(part string) bool {
	return slices.ContainsFunc(f.ran, func(line string) bool { return strings.Contains(line, part) })
}

// fakePackages is a package manager that does what its fields say.
type fakePackages struct {
	sys System

	refresh, updates, download, install, removal, idle error

	offered   []servercare.Package
	next      []servercare.Package // what a refresh brings
	unused    []unused
	downloads []File
	extra     []servercare.Package // what every installation brings along
	fits      error
	done      int      // how many of the installed ones count; -1 is all
	missing   []string // packages that no installation sets up
	installed [][]servercare.Package
	removed   []string
	onInstall func()
	// onDownload is what happens while the job fetches packages or waits to.
	onDownload func()

	// offer is what the lists have for packages that are not here. Without it every
	// name that is asked for is one new package, and nothing comes along.
	offer  func(names []string) ([]servercare.Package, int64, error)
	asked  [][]string // every question about such packages
	chosen [][]string // what each installation named as chosen by hand
	// out is where an installation that the owner chose says what it does, one line
	// for every package. Of the first cached ones Download says nothing: they are on
	// the disk already.
	out    io.Writer
	cached int
}

var fakeFetched, fakeSetUp = regexp.MustCompile(`^fetched `), regexp.MustCompile(`^set up `)

func (p *fakePackages) Offer(_ context.Context, names []string) ([]servercare.Package, int64, error) {
	p.asked = append(p.asked, slices.Clone(names))
	if p.offer != nil {
		return p.offer(names)
	}
	var all []servercare.Package
	for _, name := range names {
		all = append(all, servercare.Package{Name: name, To: "1.0-1"})
	}
	return all, int64(len(all)) << 20, nil
}

func (p *fakePackages) Counted() (fetched, setUp *regexp.Regexp) { return fakeFetched, fakeSetUp }

// say prints what a package manager would about each of these packages.
func (p *fakePackages) say(what string, all []servercare.Package, chosen []string) {
	if p.out == nil || len(chosen) == 0 {
		return
	}
	for _, q := range all {
		fmt.Fprintf(p.out, "%s %s (%s)\n", what, q.Name, q.To)
	}
}

func (p *fakePackages) Refresh(context.Context) error {
	if p.refresh == nil && p.next != nil {
		p.offered = p.next
	}
	return p.refresh
}
func (p *fakePackages) Updates(context.Context) (updates, error) {
	return updates{Packages: slices.Clone(p.offered), HeldBack: []string{"held"}}, p.updates
}
func (p *fakePackages) Unused(context.Context) ([]unused, error) { return slices.Clone(p.unused), nil }
func (p *fakePackages) Automatic(context.Context) bool           { return true }
func (p *fakePackages) Reboot(ctx context.Context) (bool, []string) {
	return (&apt{sys: p.sys}).Reboot(ctx)
}
func (p *fakePackages) Resolve(_ context.Context, want []servercare.Package, _ ...string) ([]servercare.Package, error) {
	if slices.ContainsFunc(want, func(p servercare.Package) bool { return p.Image }) {
		panic("a package manager got an image")
	}
	all := append(slices.Clone(want), p.extra...)
	for i := range all {
		all[i].Restarts = nil // a simulation does not say it
	}
	return all, nil
}
func (p *fakePackages) Fits(context.Context, []servercare.Package, ...string) error { return p.fits }
func (p *fakePackages) Download(_ context.Context, all []servercare.Package, chosen ...string) error {
	if p.onDownload != nil {
		p.onDownload()
	}
	if p.download == nil {
		p.say("fetched", all[min(p.cached, len(all)):], chosen)
	}
	return p.download
}
func (p *fakePackages) Install(_ context.Context, want []servercare.Package, chosen ...string) error {
	p.installed, p.chosen = append(p.installed, want), append(p.chosen, chosen)
	if p.install == nil {
		p.say("set up", want, chosen)
	}
	if p.onInstall != nil {
		p.onInstall()
	}
	if p.install == nil {
		p.offered = slices.DeleteFunc(slices.Clone(p.offered), func(q servercare.Package) bool {
			return slices.ContainsFunc(want, func(w servercare.Package) bool { return w.Name == q.Name })
		})
	}
	return p.install
}
func (p *fakePackages) Done(_ context.Context, want []servercare.Package) (int, error) {
	if p.done >= 0 {
		return p.done, nil
	}
	n := 0
	for _, q := range want {
		if !slices.Contains(p.missing, q.Name) {
			n++
		}
	}
	return n, nil
}
func (p *fakePackages) Tidy() {}
func (p *fakePackages) Remove(_ context.Context, list []unused) error {
	if p.removal != nil {
		return p.removal
	}
	for _, u := range list {
		p.removed = append(p.removed, u.Name)
	}
	p.unused = nil
	return nil
}
func (p *fakePackages) Downloads() ([]File, error) { return slices.Clone(p.downloads), nil }
func (p *fakePackages) RemoveDownloads(_ context.Context, files []File) (n int, bytes int64, err error) {
	for _, f := range files {
		p.removed, n, bytes = append(p.removed, f.Name), n+1, bytes+f.Bytes
	}
	p.downloads = nil
	return n, bytes, nil
}
func (p *fakePackages) Idle(context.Context) error { return p.idle }

// fakeRedis is a container of Redis that has a patch when to is set.
type fakeRedis struct {
	from, to            string
	ask, fetch, replace error
	answers             error
	onFetch, onReplace  func()
	onAnswers           func()
	here                bool // the image was loaded before
	idle                bool // Replace finds nothing to do
	did                 string
	asked, anew         int
	onAnew              func(wait func() bool) error
}

func (r *fakeRedis) Versions(context.Context) (string, string, error) {
	r.asked++
	return r.from, r.to, r.ask
}

func (r *fakeRedis) Fetch(context.Context) error {
	r.did += "fetch "
	if r.onFetch != nil {
		r.onFetch()
	}
	return r.fetch
}

func (r *fakeRedis) Replace(context.Context) error {
	r.did += "replace "
	if r.onReplace != nil {
		r.onReplace()
	}
	if r.replace == nil && !r.idle {
		r.from, r.to = r.to, ""
	}
	return r.replace
}

func (r *fakeRedis) Answers(ctx context.Context) error {
	if r.onAnswers != nil {
		r.onAnswers()
	}
	return errors.Join(r.answers, ctx.Err())
}

func (r *fakeRedis) WriteAnew(_ context.Context, wait func() bool) error {
	r.anew++
	if r.onAnew == nil {
		return nil
	}
	return r.onAnew(wait)
}

// server is a job on a fake server where every service runs.
type server struct {
	*Job
	sys   *fakeSystem
	pkgs  *fakePackages
	image *fakeRedis
	down  []string // units and containers that do not run
	gone  []string // units that are not here
	t     *testing.T
	n     int
	// backup is how often systemd still says that a backup is at work.
	backup int
}

var (
	libc     = servercare.Package{Name: "libc6", From: "2.39-1", To: "2.39-2", Security: true}
	nano     = servercare.Package{Name: "nano", From: "7.1", To: "7.2"}
	postgres = servercare.Package{Name: "postgresql-18", From: "18.6", To: "18.7", Restarts: []servercare.Service{servercare.ServicePostgreSQL}}
)

func newServer(t *testing.T) *server {
	s := &server{sys: newFakeSystem(), image: &fakeRedis{}, t: t}
	s.pkgs = &fakePackages{
		sys:       s.sys,
		done:      -1,
		offered:   []servercare.Package{libc, nano, postgres},
		unused:    []unused{{Name: "linux-image-6.8.0-40-generic", Version: "6.8.0-40.40", Bytes: 1000}},
		downloads: []File{{Name: "nano_7.1_amd64.deb", Bytes: 50}},
	}
	s.sys.program = s.answerProgram
	s.Job = New(s.sys, s.image, slog.New(slog.DiscardHandler))
	s.packages = s.pkgs
	// As New does it for apt and dnf. Every count is written at once: no test waits
	// for a clock.
	s.pkgs.out, s.counted.every = io.MultiWriter(&s.counted, s.out), 0
	s.poll, s.comeBack, s.goDown, s.pause = time.Microsecond, 5*time.Millisecond, time.Millisecond, time.Millisecond
	s.patience = time.Minute
	return s
}

const oldRedis = "redis:7.4.1"

func (s *server) answerProgram(_ context.Context, out io.Writer, line string) error {
	last := line[strings.LastIndexByte(line, ' ')+1:]
	switch {
	case strings.HasPrefix(line, "systemctl show"):
		load, active := "loaded", "active"
		if slices.Contains(s.gone, last) {
			load, active = "not-found", "inactive"
		}
		if slices.Contains(s.down, last) {
			active = "failed"
		}
		if last == backupUnit && s.backup > 0 {
			s.backup, active = s.backup-1, "activating"
		}
		fmt.Fprintf(out, "LoadState=%s\nActiveState=%s\nControlGroup=/system.slice/%s\n", load, active, last)
	case strings.HasPrefix(line, "docker container inspect") && last == redisContainer:
		if slices.Contains(s.gone, last) {
			fmt.Fprintln(out, "Error response from daemon: No such container: "+last)
			return errors.New("exit status 1")
		}
		status := "running"
		if slices.Contains(s.down, last) {
			status = "paused"
		}
		fmt.Fprintln(out, status)
	case line == "docker compose -f /etc/redgres/redis-compose.yml up --detach redis":
		s.gone = slices.DeleteFunc(s.gone, func(name string) bool { return name == redisContainer })
	case strings.HasPrefix(line, "docker info"):
		fmt.Fprintln(out, "/var/lib/docker [[Backing Filesystem extfs]]")
	case strings.HasPrefix(line, "docker image inspect --format {{.Id}} redis:") && !s.image.here:
		return errors.New("exit status 1")
	case strings.HasPrefix(line, "docker image ls"):
		fmt.Fprintln(out, strings.Repeat("x", 64))
	case strings.HasPrefix(line, "docker image inspect"):
		fmt.Fprintf(out, `{"Id":"sha256:%s","RepoTags":[%q],"RepoDigests":[],"Size":700}`+"\n", strings.Repeat("7", 64), oldRedis)
	}
	return nil
}

// do lets the console ask and returns what it reads afterwards.
func (s *server) do(req servercare.Request) servercare.Run {
	s.t.Helper()
	s.ask(req)
	if err := s.Run(s.t.Context()); err != nil {
		s.t.Fatal(err)
	}
	return s.lastRun()
}

func (s *server) ask(req servercare.Request) string {
	s.n++
	if req.ID == "" {
		req.ID = fmt.Sprintf("%032x", s.n)
	}
	if req.At.IsZero() {
		req.At = time.Now().UTC()
	}
	body, err := json.Marshal(req)
	if err != nil {
		s.t.Fatal(err)
	}
	s.sys.asking.Lock()
	s.sys.request = string(body)
	s.sys.asking.Unlock()
	s.sys.steps, s.sys.ran, s.sys.counts = nil, nil, nil
	return req.ID
}

// looked is a server that was looked at, with the plan of that.
func looked(t *testing.T) (*server, string) {
	t.Helper()
	s := newServer(t)
	if run := s.do(servercare.Request{Action: servercare.Check}); run.Failed != "" || run.EndedAt == nil {
		t.Fatalf("the first look: %+v", run)
	}
	return s, s.lastState().Plan
}
