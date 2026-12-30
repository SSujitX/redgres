// Package logtidy keeps the logs of this server within the space that the owner
// chose. `redgres logs tidy` runs it as root, every hour and after a change.
//
// Others can write where it works: the group of PostgreSQL in
// /var/log/postgresql, rsyslog in /var/log. So every directory is pinned, every
// file is checked and then used through its descriptor, and whatever is not a
// regular file with one single link is left alone.
package logtidy

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"regexp"

	"github.com/SSujitX/redgres/internal/hostsystem"
)

// group is a set of logs in one directory that share a budget.
type group struct {
	label string
	sub   string // directory in /var/log, or "" for that one itself
	names *regexp.Regexp
}

// A name is a log, one of its archives, or what a run that was killed left. It
// is printable ASCII, so that it can stand in a message as it is.
const (
	unfinished = ".redgres-new"
	afterLog   = `(?:\.([1-9][0-9]{0,5})(\.gz)?|(\.redgres-new))?$`
	// logrotate of AlmaLinux names an archive after its day.
	afterLogDated = `(?:\.([1-9][0-9]{0,5})(\.gz)?|(\.redgres-new)|-(2[0-9]{7})(\.gz)?)?$`
)

var (
	systemLogs   = group{label: "system logs", names: regexp.MustCompile(`^(syslog|auth\.log|kern\.log)` + afterLog)}
	databaseLogs = group{label: "database logs", sub: "postgresql", names: regexp.MustCompile(`^([!-~]+\.log)` + afterLog)}

	systemLogsRHEL   = group{label: systemLogs.label, names: regexp.MustCompile(`^(messages|secure|cron|maillog)` + afterLogDated)}
	databaseLogsRHEL = group{label: databaseLogs.label, sub: databaseLogs.sub, names: regexp.MustCompile(`^([!-~]+\.log)` + afterLogDated)}
)

func groups(root string) (system, database group) {
	if hostsystem.Read(root) == hostsystem.RHEL {
		return systemLogsRHEL, databaseLogsRHEL
	}
	return systemLogs, databaseLogs
}

// Namespace is the journal that only redgres.service writes to. A web process
// under foreign control cannot push out the lines of others with it.
const Namespace = "redgres"

// ownJournal is what deploy/systemd/journald@redgres.conf allows that journal.
// It is set aside whether it is used or not: what the web process writes must not
// decide how much of the journal of the system stays.
const ownJournal = 32 << 20

type tidier struct {
	root       string
	out        io.Writer
	journalctl func(ctx context.Context, args ...string) error
	step       int64 // by how much journald makes a file longer, also while this runs
}

// Run brings the logs under limit, in bytes: half of it for the journals, a
// quarter for PostgreSQL and PgBouncer, a quarter for the files of rsyslog. It
// writes one line to out for everything it removed or shortened. A part that
// fails does not stop the others. root is "" outside tests.
func Run(ctx context.Context, root string, limit int64, out io.Writer) error {
	t := tidier{root: root, out: out, journalctl: runJournalctl, step: 8 << 20}
	return t.run(ctx, limit)
}

func (t *tidier) run(ctx context.Context, limit int64) error {
	system, database := groups(t.root)
	// The database logs come last: postgres can fill that directory with names
	// until the time is up.
	return errors.Join(
		named("journal", t.journal(ctx, max(limit/2-ownJournal, 0))),
		named(system.label, t.files(ctx, system, limit/4)),
		named(database.label, t.files(ctx, database, limit/4)),
	)
}

func named(what string, err error) error {
	if err == nil {
		return nil
	}
	return fmt.Errorf("%s: %w", what, err)
}

// Usage says how much space the logs take that Run looks after. root is ""
// outside tests. A directory that is not there takes none.
func Usage(ctx context.Context, root string) (system, database int64, err error) {
	systemLogs, databaseLogs := groups(root)
	dirs, journalErr := journals(ctx, root)
	system, systemErr := systemLogs.usage(ctx, root)
	database, databaseErr := databaseLogs.usage(ctx, root)
	return system + total(dirs), database, errors.Join(
		named("journal", journalErr), named(systemLogs.label, systemErr), named(databaseLogs.label, databaseErr))
}

func (g group) usage(ctx context.Context, root string) (int64, error) {
	dir, err := g.open(root)
	if err != nil {
		return 0, unlessMissing(err)
	}
	defer dir.Close()
	l, err := g.list(ctx, dir)
	sum := int64(0)
	for _, f := range append(l.logs, l.archives...) {
		sum += f.bytes
	}
	return sum, err
}

func (g group) open(root string) (*os.Root, error) {
	top, err := os.OpenRoot(root + "/var/log")
	if err != nil || g.sub == "" {
		return top, err
	}
	defer top.Close()
	return openBelow(top, g.sub)
}

// openBelow pins a directory in a pinned one. A link in its place is refused,
// also when it is put there meanwhile.
func openBelow(top *os.Root, name string) (*os.Root, error) {
	seen, err := top.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !seen.IsDir() {
		return nil, fmt.Errorf("%s is not a real directory", name)
	}
	dir, err := top.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if opened, err := dir.Stat("."); err != nil || !os.SameFile(seen, opened) {
		_ = dir.Close()
		return nil, fmt.Errorf("%s changed while it was opened", name)
	}
	return dir, nil
}

func unlessMissing(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}

// eachName reads a directory in pieces, so that its size does not matter.
func eachName(ctx context.Context, dir *os.Root, use func(name string) error) error {
	d, err := dir.Open(".")
	if err != nil {
		return err
	}
	defer d.Close()
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		names, err := d.Readdirnames(512)
		for _, name := range names {
			if err := use(name); err != nil {
				return err
			}
		}
		if errors.Is(err, io.EOF) {
			return nil
		}
		if err != nil {
			return err
		}
	}
}

func size(bytes int64) string {
	return fmt.Sprintf("%.1f MB", float64(bytes)/(1<<20))
}
