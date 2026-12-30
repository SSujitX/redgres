package logtidy

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestOnlyNamesOfKnownLogs(t *testing.T) {
	type want struct{ log, number, gz, left string }
	for _, c := range []struct {
		g    group
		name string
		want want
	}{
		{systemLogs, "syslog", want{log: "syslog"}},
		{systemLogs, "syslog.1", want{"syslog", "1", "", ""}},
		{systemLogs, "auth.log.12.gz", want{"auth.log", "12", ".gz", ""}},
		{systemLogs, "kern.log" + unfinished, want{"kern.log", "", "", unfinished}},
		{databaseLogs, "postgresql-18-main.log", want{log: "postgresql-18-main.log"}},
		{databaseLogs, "a.log.1.log", want{log: "a.log.1.log"}},
		{databaseLogs, "a.log.1.log.2.gz", want{"a.log.1.log", "2", ".gz", ""}},
	} {
		m := c.g.names.FindStringSubmatch(c.name)
		if m == nil || (want{m[1], m[2], m[3], m[4]}) != c.want {
			t.Errorf("%s: %q", c.name, m)
		}
	}
	for _, name := range []string{"syslog.old", "syslog.0", "syslog.01", "syslog.1.gz.1", "syslog.1234567", "syslog.1.xz", "syslog.1\n", "mysyslog", "syslog2", "dpkg.log", "dpkg.log.1", "auth_log", "wtmp", "journal"} {
		if systemLogs.names.MatchString(name) {
			t.Errorf("%q counts as a system log", name)
		}
	}
	for name, want := range map[string][]string{
		"messages": {"messages", "", "", "", "", ""}, "secure.1": {"secure", "1", "", "", "", ""}, "cron.2.gz": {"cron", "2", ".gz", "", "", ""},
		"maillog-20261220": {"maillog", "", "", "", "20261220", ""}, "messages-20261220.gz": {"messages", "", "", "", "20261220", ".gz"},
	} {
		if m := systemLogsRHEL.names.FindStringSubmatch(name); m == nil || !slices.Equal(m[1:], want) {
			t.Errorf("%s: %q", name, m)
		}
	}
	for _, name := range []string{"syslog", "spooler", "messages-2026122", "messages-20261220.1", "messages-20261220-1", "messages-10261220", "messages-20261220.xz", "messages-20261220\n"} {
		if systemLogsRHEL.names.MatchString(name) {
			t.Errorf("%q counts as a system log of AlmaLinux", name)
		}
	}
	for _, name := range []string{".log", "a.log.gz", "a.log-20261220", "a.log.-1", "a\n<3>b.log", "a b.log", "\x1b[2J.log", "ä.log", "a.LOG", "a.csv", "a.log.redgres-new.1"} {
		if databaseLogs.names.MatchString(name) {
			t.Errorf("%q counts as a database log", name)
		}
	}
}

const (
	ownID   = "c0be427d19d9424f894fc03e5ab679eb"
	otherID = "0123456789abcdef0123456789abcdef"
)

// fakeJournal is a directory of journals and a journalctl that removes whole
// files from it, the oldest first.
type fakeJournal struct {
	t    *testing.T
	root string
	ran  []string
	old  bool // as in Ubuntu 22.04: the files in use do not count
	grow int  // so many units come to the file in use before it counts
}

const unit = 64 << 10 // the size of a file is a number of these

func (j *fakeJournal) put(name string, units int) {
	path := filepath.Join(j.root, name)
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, bytes.Repeat([]byte("x"), units*unit), 0o600)); err != nil {
		j.t.Fatal(err)
	}
}

func (j *fakeJournal) journalctl(_ context.Context, args ...string) error {
	if args[0] == "--rotate" {
		j.ran = append(j.ran, "rotate")
		dir := filepath.Join(j.root, "var/log/journal", ownID)
		if err := os.Rename(filepath.Join(dir, "system.journal"), filepath.Join(dir, "system@9.journal")); err != nil {
			return err
		}
		j.put("var/log/journal/"+ownID+"/system.journal", 1)
		return nil
	}
	dir, ok := strings.CutPrefix(args[0], "--directory=")
	limit, err := strconv.ParseInt(strings.TrimPrefix(args[1], "--vacuum-size="), 10, 64)
	if !ok || err != nil || limit < 1 {
		return fmt.Errorf("called with %q", args)
	}
	j.ran = append(j.ran, filepath.Base(dir)[:4])
	if j.grow > 0 {
		info, _ := os.Stat(filepath.Join(dir, "system.journal"))
		j.put("var/log/journal/"+ownID+"/system.journal", int(info.Size()/unit)+j.grow)
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*@*"))
	count := files
	if !j.old {
		count, _ = filepath.Glob(filepath.Join(dir, "*.journal*"))
	}
	sum := int64(0)
	for _, f := range count {
		info, _ := os.Stat(f)
		sum += info.Size()
	}
	for _, f := range files {
		if sum <= limit {
			break
		}
		info, _ := os.Stat(f)
		sum -= info.Size()
		if err := os.Remove(f); err != nil {
			return err
		}
	}
	return nil
}

func TestJournal(t *testing.T) {
	const own, other = "var/log/journal/" + ownID + "/", "var/log/journal/" + otherID + "/"
	for _, c := range []struct {
		name  string
		files map[string]int
		ran   string
		left  int
	}{
		{"within the budget", map[string]int{own + "system.journal": 8, own + "system@1.journal": 8}, "", 16},
		{"the oldest go", map[string]int{own + "system.journal": 2, own + "system@1.journal": 8, own + "system@2.journal": 6, own + "user-1000@3.journal~": 6}, "c0be", 14},
		{"another machine first", map[string]int{own + "system.journal": 2, own + "system@1.journal": 12, other + "system@1.journal": 4, other + "system@2.journal": 4}, "0123", 14},
		{"another machine is not enough", map[string]int{own + "system.journal": 2, own + "system@1.journal": 8, own + "system@2.journal": 8, other + "system@2.journal": 4}, "0123 c0be", 10},
		{"the newest stays, though it is too large", map[string]int{own + "system.journal": 2, own + "system@1.journal": 20, own + "system@2.journal": 20}, "c0be", 22},
		{"enough is in use", map[string]int{own + "system.journal": 9, own + "system@1.journal": 20}, "c0be", 9},
		{"too much is in use", map[string]int{own + "system.journal": 17, own + "system@1.journal": 5}, "rotate c0be", 18},
		{"not of journald", map[string]int{own + "system.journal": 8, "var/log/journal/remote/x@1.journal": 40, "var/log/journal/" + ownID + ".ns/system@1.journal": 40}, "", 8},
		{"what redgres.service wrote pushes nothing out", map[string]int{own + "system.journal": 8, own + "system@1.journal": 8, "var/log/journal/" + ownID + ".redgres/system@1.journal": 40}, "", 56},
		{"but that of another machine goes", map[string]int{own + "system.journal": 8, own + "system@1.journal": 4, "var/log/journal/" + otherID + ".redgres/system@1.journal": 40}, "0123", 12},
	} {
		for _, old := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, Ubuntu 22.04 %v", c.name, old), func(t *testing.T) {
				j := &fakeJournal{t: t, root: t.TempDir(), old: old}
				out := j.tidy(c.files)
				dirs, err := journals(context.Background(), j.root)
				if old { // the second round is that of the same journal
					j.ran = slices.Compact(j.ran)
				}
				if err != nil || total(dirs) != int64(c.left)*unit || strings.Join(j.ran, " ") != c.ran {
					t.Errorf("%d are left after %q, want %d after %q, %v", total(dirs)/unit, j.ran, c.left, c.ran, err)
				}
				if (out != "") != (c.ran != "") {
					t.Errorf("printed %q", out)
				}
			})
		}
	}
}

// tidy makes the files and brings them under 16 units.
func (j *fakeJournal) tidy(files map[string]int) string {
	j.t.Helper()
	for name, units := range files {
		j.put(name, units)
	}
	if err := errors.Join(os.Mkdir(filepath.Join(j.root, "etc"), 0o755), os.WriteFile(filepath.Join(j.root, "etc/machine-id"), []byte(ownID+"\n"), 0o644)); err != nil {
		j.t.Fatal(err)
	}
	var out bytes.Buffer
	job := tidier{root: j.root, out: &out, journalctl: j.journalctl, step: unit}
	if err := job.journal(context.Background(), 16*unit); err != nil {
		j.t.Fatal(err)
	}
	return out.String()
}

// A log that runs over is when the job has most to do, and when the file in use grows meanwhile.
func TestTheNewestJournalStaysWhileTheOneInUseGrows(t *testing.T) {
	const own = "var/log/journal/" + ownID + "/"
	for _, old := range []bool{false, true} {
		j := &fakeJournal{t: t, root: t.TempDir(), old: old, grow: 1}
		j.tidy(map[string]int{own + "system.journal": 17, own + "system@1.journal": 20})
		left, _ := filepath.Glob(filepath.Join(j.root, own, "*@*"))
		if len(left) != 1 || filepath.Base(left[0]) != "system@9.journal" {
			t.Errorf("Ubuntu 22.04 %v: %q are left after %q, want the one from the rotation", old, left, j.ran)
		}
	}
}
