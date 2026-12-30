package logtidy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

// journalDir is a journal of one machine ID. A server made from an image can
// have that of the image beside its own.
type journalDir struct {
	path             string
	own              bool
	console          bool // the one of redgres.service, which journald keeps small itself
	active, archived int64
	largest          int64 // of the archived files
}

var (
	machineID = regexp.MustCompile(`^[0-9a-f]{32}$`)
	// Other directories are not of journald, or belong to the journal of another
	// service: they have limits of their own.
	journalName = regexp.MustCompile(`^([0-9a-f]{32})(\.` + Namespace + `)?$`)
)

func total(dirs []journalDir) (sum int64) {
	for _, d := range dirs {
		sum += d.active + d.archived
	}
	return sum
}

func ownActive(dirs []journalDir) (sum int64) {
	for _, d := range dirs {
		if d.own {
			sum += d.active
		}
	}
	return sum
}

// journals returns the directories in the order in which they may lose files:
// those of other machine IDs hold what was before this server, so they are first.
func journals(ctx context.Context, root string) ([]journalDir, error) {
	id, _ := os.ReadFile(root + "/etc/machine-id")
	own := strings.TrimSpace(string(id))
	var dirs []journalDir
	var failed error
	for _, place := range []string{"/var/log", "/run/log"} {
		found, err := journalsIn(ctx, root+place, own)
		dirs, failed = append(dirs, found...), errors.Join(failed, unlessMissing(err))
	}
	slices.SortStableFunc(dirs, func(a, b journalDir) int {
		switch {
		case a.own == b.own:
			return 0
		case b.own:
			return -1
		}
		return 1
	})
	return dirs, failed
}

func journalsIn(ctx context.Context, path, own string) ([]journalDir, error) {
	top, err := os.OpenRoot(path)
	if err != nil {
		return nil, err
	}
	defer top.Close()
	journal, err := openBelow(top, "journal")
	if err != nil {
		return nil, err
	}
	defer journal.Close()
	var dirs []journalDir
	err = eachName(ctx, journal, func(name string) error {
		m := journalName.FindStringSubmatch(name)
		if m == nil {
			return nil
		}
		dir, err := openBelow(journal, name)
		if err != nil {
			return unlessMissing(err)
		}
		defer dir.Close()
		// Without an ID to compare with, none may be treated as that of another.
		d := journalDir{path: path + "/journal/" + name, own: m[1] == own || !machineID.MatchString(own), console: m[2] != ""}
		err = eachName(ctx, dir, func(name string) error {
			torn := strings.HasSuffix(name, ".journal~")
			if !torn && !strings.HasSuffix(name, ".journal") {
				return nil
			}
			info, err := dir.Lstat(name)
			if err != nil || !info.Mode().IsRegular() {
				return unlessMissing(err)
			}
			if bytes := allocated(info); torn || strings.Contains(name, "@") {
				d.archived += bytes
				d.largest = max(d.largest, bytes)
			} else {
				d.active += bytes
			}
			return nil
		})
		dirs = append(dirs, d)
		return err
	})
	return dirs, err
}

// limited returns the journals that share the budget: all but the one that
// journald keeps small itself.
func limited(ctx context.Context, root string) ([]journalDir, error) {
	dirs, err := journals(ctx, root)
	return slices.DeleteFunc(dirs, func(d journalDir) bool { return d.own && d.console }), err
}

// journal lets journalctl do the work: it knows which files journald uses.
func (t *tidier) journal(ctx context.Context, budget int64) error {
	before, err := limited(ctx, t.root)
	if err != nil || total(before) <= budget {
		return err
	}
	now := before
	// Only archived files can go.
	if ownActive(now) >= budget {
		if err := t.journalctl(ctx, "--rotate"); err != nil {
			return err
		}
		if now, err = limited(ctx, t.root); err != nil {
			return err
		}
	}
	var failed error
	for i := range now {
		d, over := now[i], total(now)-budget
		if over <= 0 {
			break
		}
		keep := max(d.archived-over, 0)
		if d.own && ownActive(now) < budget/2 {
			// journalctl removes whole files, and one can be larger than the
			// budget. Without this the lowest limit could empty the journal.
			keep = max(keep, d.largest+t.step)
		}
		// journalctl counts the files in use as well, though it never removes them.
		// That of Ubuntu 22.04 does not: there the first round leaves too much.
		for _, inUse := range []int64{d.active, 0} {
			if now[i].archived <= keep {
				break
			}
			limit := max(keep+inUse, 1) // 0 would mean no limit
			if err := t.journalctl(ctx, "--directory="+d.path, "--vacuum-size="+strconv.FormatInt(limit, 10)); err != nil {
				failed = errors.Join(failed, err)
				break
			}
			after, err := limited(ctx, t.root)
			if err != nil || len(after) != len(now) {
				return errors.Join(failed, err) // the next hour goes on
			}
			now = after
		}
	}
	if total(now) < total(before) {
		fmt.Fprintf(t.out, "shortened the journal from %s to %s\n", size(total(before)), size(total(now)))
	}
	return failed
}

func runJournalctl(ctx context.Context, args ...string) error {
	cmd := exec.CommandContext(ctx, "/usr/bin/journalctl", args...)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LC_ALL=C", "HOME=/nonexistent"}
	cmd.WaitDelay = time.Second
	out, err := cmd.CombinedOutput()
	if errors.Is(err, fs.ErrNotExist) {
		return errors.New("journalctl is not installed")
	}
	if err != nil {
		out = bytes.TrimSpace(out)
		out = out[bytes.LastIndexByte(out, '\n')+1:]
		return fmt.Errorf("journalctl %s: %w: %.300q", args[0], err, out)
	}
	return nil
}
