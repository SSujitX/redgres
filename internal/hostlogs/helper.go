package hostlogs

import (
	"bufio"
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/logtidy"
	"github.com/SSujitX/redgres/internal/roothelper"
)

const (
	requestTime = 5 * time.Second
	sourcesTime = 3 * time.Second

	opSources = "sources"
	opRead    = "read"
	opUsage   = "usage"

	failUnknownSource = "unknown_source"
	failBadPosition   = "bad_position"
	failBadRequest    = "bad_request"
	failFailed        = "failed"
)

type request struct {
	Op string `json:"op"`
	Query
}

type answer struct {
	Error string `json:"error,omitempty"`
	// Detail says why a request failed, for the journal of the web process.
	Detail  string   `json:"detail,omitempty"`
	Sources []Source `json:"sources,omitempty"`
	Usage   *Usage   `json:"usage,omitempty"`
	*Page
}

// Helper is the side that runs as root.
type Helper struct {
	root    string // "" outside tests
	family  hostsystem.Family
	start   func(ctx context.Context, merged bool, path string, args ...string) (command, error)
	cluster func() (string, error)
	now     func() time.Time
}

func NewHelper() *Helper {
	return &Helper{family: hostsystem.Read(""), start: startCommand, cluster: backupops.RecordedCluster, now: time.Now}
}

// Handle answers one request on a connection whose caller was checked.
func (h *Helper) Handle(ctx context.Context, conn net.Conn) error {
	_ = conn.SetDeadline(time.Now().Add(requestTime))
	r := bufio.NewReader(conn)
	var q request
	if err := roothelper.ReadRequest(r, &q); err != nil {
		return roothelper.WriteLine(conn, answer{Error: failBadRequest})
	}
	_ = conn.SetDeadline(time.Now().Add(maxTime + 2*requestTime))
	ctx, cancel := context.WithTimeout(ctx, maxTime)
	defer cancel()
	go func() { // nothing more is expected: this returns when the caller is gone
		_, _ = io.Copy(io.Discard, r)
		cancel()
	}()
	return roothelper.WriteLine(conn, h.answer(ctx, q))
}

func (h *Helper) answer(ctx context.Context, q request) answer {
	switch q.Op {
	case opSources:
		return answer{Sources: h.sources(ctx)}
	case opRead:
		page, err := h.read(ctx, q.Query)
		switch {
		case err == nil:
			return answer{Page: &page}
		case errors.Is(err, ErrUnknownSource):
			return answer{Error: failUnknownSource}
		case errors.Is(err, ErrBadPosition):
			return answer{Error: failBadPosition}
		case errors.Is(err, ErrBadRequest):
			return answer{Error: failBadRequest}
		}
		return answer{Error: failFailed, Detail: err.Error()}
	case opUsage:
		system, database, err := logtidy.Usage(ctx, h.root)
		if err != nil {
			return answer{Error: failFailed, Detail: err.Error()}
		}
		return answer{Usage: &Usage{SystemBytes: system, DatabaseBytes: database}}
	}
	return answer{Error: failBadRequest}
}

func (h *Helper) read(ctx context.Context, q Query) (Page, error) {
	src := findSource(q.Source)
	if src == nil {
		return Page{}, ErrUnknownSource
	}
	switch q.Check() {
	case "":
	case "before", "after":
		return Page{}, ErrBadPosition
	default:
		return Page{}, ErrBadRequest
	}
	start, forward := q.Before+q.After, q.After != ""
	var s stream
	var err error
	switch src.kind {
	case fromFile:
		path := src.file(h)
		if path == "" {
			return emptyPage(q), nil
		}
		return h.readFile(ctx, path, src.format, q)
	case fromContainer:
		var at containerPosition
		if start != "" {
			var ok bool
			if at, ok = parseContainerPosition(start); !ok {
				return Page{}, ErrBadPosition
			}
		}
		s, err = h.container(ctx, src, at, forward)
		if errors.Is(err, errNoContainer) {
			return emptyPage(q), nil
		}
	default:
		cursor := ""
		if start != "" {
			var ok bool
			if cursor, ok = decodeCursor(start); !ok {
				return Page{}, ErrBadPosition
			}
		}
		s, err = h.journal(ctx, src, cursor, forward)
	}
	if err != nil {
		return Page{}, err
	}
	defer s.close()
	return collect(ctx, s, q, h.now(), forward, start)
}

// emptyPage is the answer for a log that is not there. It keeps the place of a
// page that follows it: an update takes a container away for a moment, and
// rotation a file.
func emptyPage(q Query) Page {
	return Page{Entries: []Entry{}, Newest: q.After}
}

var unitDirs = []string{"/etc/systemd/system", "/run/systemd/system", "/usr/local/lib/systemd/system", "/usr/lib/systemd/system", "/lib/systemd/system"}

func (h *Helper) sources(ctx context.Context) []Source {
	ctx, cancel := context.WithTimeout(ctx, sourcesTime)
	defer cancel()
	containers := h.containers(ctx)
	journal := h.exists(journalctl)
	list := make([]Source, 0, len(sources))
	for _, src := range sources {
		s := Source{ID: src.id}
		switch src.kind {
		case fromFile:
			if s.Origin = src.file(h); s.Origin != "" {
				info, err := os.Lstat(s.Origin)
				s.Available = err == nil && info.Mode().IsRegular() && !logsElsewhere(s.Origin)
				s.Origin = strings.TrimPrefix(s.Origin, h.root)
			}
		case fromContainer:
			s.Origin, s.Available = src.container, containers[src.container]
		default:
			s.Origin, s.Available = "journal", journal && (len(src.needs) == 0 || slices.ContainsFunc(src.needs, h.exists))
			if units := h.units(&src); len(units) > 0 {
				s.Origin, s.Available = strings.Join(units, ", "), journal && h.anyUnit(units)
			}
		}
		list = append(list, s)
	}
	return list
}

func (h *Helper) units(src *source) []string {
	if h.family == hostsystem.RHEL && src.rhel != nil {
		return src.rhel
	}
	return src.units
}

func (h *Helper) exists(path string) bool {
	_, err := os.Stat(h.root + path)
	return err == nil
}

func (h *Helper) anyUnit(units []string) bool {
	for _, unit := range units {
		for _, dir := range unitDirs {
			if h.exists(dir + "/" + unit) {
				return true
			}
		}
	}
	return false
}

// containers returns the names of the containers on this host. Without Docker
// there are none.
func (h *Helper) containers(ctx context.Context) map[string]bool {
	names := map[string]bool{}
	if !h.exists(docker) {
		return names
	}
	cmd, err := h.start(ctx, false, docker, "ps", "--all", "--filter", "name=redgres-", "--format", "{{.Names}}")
	if err != nil {
		return names
	}
	raw, _ := io.ReadAll(io.LimitReader(cmd, 64<<10))
	if cmd.finish() == nil {
		for _, name := range strings.Fields(string(raw)) {
			names[name] = true
		}
	}
	return names
}

var clusterName = regexp.MustCompile(`^(\d{1,3})/([A-Za-z0-9_][A-Za-z0-9_-]{0,62})$`)

// postgresLog is the log pg_ctlcluster gives the cluster of this install. When
// the installer recorded none, the only cluster called main is the one.
func (h *Helper) postgresLog() string {
	name, err := h.cluster()
	if err != nil {
		found, _ := filepath.Glob(h.root + "/etc/postgresql/*/main")
		if len(found) != 1 {
			return ""
		}
		name = filepath.Base(filepath.Dir(found[0])) + "/main"
	}
	parts := clusterName.FindStringSubmatch(name)
	if parts == nil {
		return ""
	}
	return h.root + "/var/log/postgresql/postgresql-" + parts[1] + "-" + parts[2] + ".log"
}

func (h *Helper) packagesLog() string {
	if h.family == hostsystem.RHEL {
		return h.root + "/var/log/dnf.rpm.log"
	}
	return h.root + "/var/log/dpkg.log"
}

// logsElsewhere reports that PostgreSQL said here, after its last start, that it
// writes its log to another place.
func logsElsewhere(path string) bool {
	p, err := openPart(path)
	if err != nil {
		return false
	}
	defer p.file.Close()
	tail := make([]byte, min(p.size, 4<<10))
	n, _ := p.file.ReadAt(tail, p.size-int64(len(tail)))
	text := string(tail[:n])
	return max(strings.LastIndex(text, "redirecting log output to logging collector process"),
		strings.LastIndex(text, "ending log output to stderr")) > strings.LastIndex(text, "starting PostgreSQL ")
}

// Serve answers the connections of a listener until ctx ends, for hosts where
// systemd does not start one helper per connection.
func (h *Helper) Serve(ctx context.Context, listener *net.UnixListener, log *slog.Logger) error {
	stop := context.AfterFunc(ctx, func() { _ = listener.Close() })
	defer stop()
	slots := make(chan struct{}, 16)
	for {
		conn, err := listener.AcceptUnix()
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		slots <- struct{}{}
		go func() {
			defer func() { <-slots }()
			if err := h.HandleCaller(ctx, conn); err != nil {
				log.Warn("logs request", "error", err)
			}
		}()
	}
}

// HandleCaller checks who is calling and answers one request.
func (h *Helper) HandleCaller(ctx context.Context, conn *net.UnixConn) error {
	defer conn.Close()
	if err := roothelper.CheckCaller(conn); err != nil {
		return err
	}
	err := h.Handle(ctx, conn)
	if errors.Is(err, net.ErrClosed) || isGone(err) {
		return nil // the page was closed
	}
	return err
}
