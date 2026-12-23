package logtidy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"slices"
	"strconv"
	"strings"
	"time"
)

// journalDir is the journal of one machine ID. A server made from an image can
// have that of the image beside its own.
type journalDir struct {
	active, archived int64
}

func total(dirs []journalDir) (sum int64) {
	for _, d := range dirs {
		sum += d.active + d.archived
	}
	return sum
}

func active(dirs []journalDir) (sum int64) {
	for _, d := range dirs {
		sum += d.active
	}
	return sum
}

func journals(ctx context.Context, root string) ([]journalDir, error) {
	var dirs []journalDir
	var failed error
	for _, place := range []string{"/var/log", "/run/log"} {
		found, err := journalsIn(ctx, root+place)
		dirs, failed = append(dirs, found...), errors.Join(failed, unlessMissing(err))
	}
	return dirs, failed
}

func journalsIn(ctx context.Context, path string) ([]journalDir, error) {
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
		// A name with a dot is a journal namespace, which has limits of its own.
		if info, err := journal.Lstat(name); err != nil || !info.IsDir() || strings.Contains(name, ".") {
			return unlessMissing(err)
		}
		dir, err := openBelow(journal, name)
		if err != nil {
			return unlessMissing(err)
		}
		defer dir.Close()
		var d journalDir
		err = eachName(ctx, dir, func(name string) error {
			torn := strings.HasSuffix(name, ".journal~")
			if !torn && !strings.HasSuffix(name, ".journal") {
				return nil
			}
			info, err := dir.Lstat(name)
			if err != nil || !info.Mode().IsRegular() {
				return unlessMissing(err)
			}
			if torn || strings.Contains(name, "@") {
				d.archived += allocated(info)
			} else {
				d.active += allocated(info)
			}
			return nil
		})
		dirs = append(dirs, d)
		return err
	})
	return dirs, err
}

// journal lets journalctl do the work: it knows which files journald uses.
func (t *tidier) journal(ctx context.Context, budget int64) error {
	before, err := journals(ctx, t.root)
	if err != nil || total(before) <= budget {
		return err
	}
	now := before
	// Only archived files can go. When those in use take most of the budget,
	// hardly any history would be left beside them, so they are archived first.
	if active(now) > budget/2 {
		if err := t.journalctl(ctx, "--rotate"); err != nil {
			return err
		}
		if now, err = journals(ctx, t.root); err != nil {
			return err
		}
	}
	keep := perDirectory(now, max(budget-active(now), budget/2))
	// With --merge it also takes the journals of other machine IDs.
	err = t.journalctl(ctx, "--merge", "--vacuum-size="+strconv.FormatInt(keep, 10))
	after, readErr := journals(ctx, t.root)
	if err = errors.Join(err, readErr); readErr != nil {
		return err
	}
	if total(after) < total(before) {
		fmt.Fprintf(t.out, "shortened the journal from %s to %s\n", size(total(before)), size(total(after)))
	}
	if err == nil && total(after) > budget {
		err = fmt.Errorf("still takes %s of %s", size(total(after)), size(budget))
	}
	return err
}

// perDirectory returns the limit for the archived files of each directory with
// which all of them together fit into room. journalctl applies its limit to
// every directory by itself.
func perDirectory(dirs []journalDir, room int64) int64 {
	sizes := make([]int64, len(dirs))
	for i, d := range dirs {
		sizes[i] = d.archived
	}
	slices.Sort(sizes)
	for i, s := range sizes {
		share := room / int64(len(sizes)-i)
		if s > share {
			return max(share, 1) // 0 would mean no limit
		}
		room -= s
	}
	return max(room, 1)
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
