package logtidy

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// testLimit gives every group of files a budget of 1 MB and every log a share of
// 128 KB.
const (
	testLimit = 4 << 20
	testShare = testLimit / 4 / 8
)

type server struct {
	t    *testing.T
	root string
	out  bytes.Buffer
}

func newServer(t *testing.T) *server {
	s := &server{t: t, root: t.TempDir()}
	if err := os.MkdirAll(s.path(""), 0o755); err != nil {
		t.Fatal(err)
	}
	return s
}

// onAlma makes it a server with AlmaLinux.
func (s *server) onAlma() *server {
	s.t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Join(s.root, "etc"), 0o755), os.WriteFile(filepath.Join(s.root, "etc/os-release"), []byte("ID=\"almalinux\"\nVERSION_ID=\"10.0\"\n"), 0o644)); err != nil {
		s.t.Fatal(err)
	}
	return s
}

func (s *server) path(name string) string {
	return filepath.Join(s.root, "var/log/postgresql", name)
}

func (s *server) put(name string, data []byte, age time.Duration) {
	s.t.Helper()
	at := time.Now().Add(-age)
	if err := errors.Join(os.WriteFile(s.path(name), data, 0o640), os.Chtimes(s.path(name), at, at)); err != nil {
		s.t.Fatal(err)
	}
}

func (s *server) read(name string) []byte {
	s.t.Helper()
	raw, err := os.ReadFile(s.path(name))
	if err == nil && strings.HasSuffix(name, ".gz") {
		var z *gzip.Reader
		if z, err = gzip.NewReader(bytes.NewReader(raw)); err == nil {
			raw, err = io.ReadAll(z)
		}
	}
	if err != nil {
		s.t.Fatal(err)
	}
	return raw
}

func (s *server) names() (names []string) {
	entries, err := os.ReadDir(s.path(""))
	if err != nil {
		s.t.Fatal(err)
	}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

func (s *server) tidy() error {
	s.out.Reset()
	job := tidier{root: s.root, out: &s.out, journalctl: func(context.Context, ...string) error {
		return errors.New("no journalctl here")
	}}
	return job.run(context.Background(), testLimit)
}

// lines makes text of about size bytes, every line of it different.
func lines(mark string, size int) []byte {
	var b bytes.Buffer
	for i := 0; b.Len() < size; i++ {
		fmt.Fprintf(&b, "%s line %d of a log that grows and grows\n", mark, i)
	}
	return b.Bytes()
}

func TestNothingToDo(t *testing.T) {
	s := newServer(t)
	if err := s.tidy(); err != nil || s.out.Len() > 0 {
		t.Fatalf("empty: %v %s", err, &s.out)
	}
	if err := os.RemoveAll(filepath.Join(s.root, "var")); err != nil {
		t.Fatal(err)
	}
	if err := s.tidy(); err != nil || s.out.Len() > 0 {
		t.Fatalf("no directory: %v %s", err, &s.out)
	}
	if system, database, err := Usage(context.Background(), s.root); err != nil || system != 0 || database != 0 {
		t.Fatalf("usage without a directory: %d %d %v", system, database, err)
	}
}

func TestShortenKeepsTheEndAndShiftsTheArchives(t *testing.T) {
	s := newServer(t)
	live := lines("now", 5*testShare)
	s.put("pg.log", live, time.Minute)
	s.put("pg.log.1", []byte("one\n"), time.Hour)
	s.put("pg.log.2.gz", []byte("two"), 2*time.Hour)
	s.put("pg.log.3", []byte("three"), 3*time.Hour)
	s.put("pg.log.5.gz", []byte("behind a gap"), 5*time.Hour)
	s.put("small.log", lines("small", testShare/2), 0)
	if err := s.tidy(); err != nil {
		t.Fatal(err)
	}
	if got := s.names(); !slices.Equal(got, []string{"pg.log", "pg.log.1", "pg.log.2.gz", "pg.log.3.gz", "pg.log.4", "pg.log.5.gz", "small.log"}) {
		t.Fatalf("names: %q", got)
	}
	if got := s.read("pg.log"); len(got) != 0 {
		t.Fatalf("the log still has %d bytes", len(got))
	}
	first := s.read("pg.log.1")
	if len(first) > testShare || len(first) < testShare-100 || !bytes.HasSuffix(live, first) || !bytes.HasPrefix(first, []byte("now line ")) {
		t.Fatalf("copy of %d bytes begins with %.40q", len(first), first)
	}
	if string(s.read("pg.log.2.gz")) != "one\n" {
		t.Fatal("the first archive was not compressed")
	}
	for name, want := range map[string]string{"pg.log.3.gz": "two", "pg.log.4": "three"} {
		if raw, err := os.ReadFile(s.path(name)); err != nil || string(raw) != want {
			t.Errorf("%s: %q %v", name, raw, err)
		}
	}
	info, err := os.Stat(s.path("pg.log.2.gz"))
	if err != nil || info.Mode().Perm() != 0o640 || time.Since(info.ModTime()) < 50*time.Minute {
		t.Errorf("compressed archive: %v %v", info, err)
	}
	if got := s.out.String(); strings.Count(got, "\n") != 1 || !strings.HasPrefix(got, "shortened ") {
		t.Errorf("printed %q", got)
	}
	if err := s.tidy(); err != nil || s.out.Len() > 0 {
		t.Errorf("again: %v %s", err, &s.out)
	}
}

func TestOldestArchivesGoFirst(t *testing.T) {
	s := newServer(t)
	part := lines("x", testLimit/4/4) // a quarter of the budget
	s.put("a.log", nil, 0)
	s.put("a.log.1", part, 1*time.Hour)
	s.put("a.log.2", part, 4*time.Hour)
	s.put("a.log.3", part, 6*time.Hour)
	s.put("gone.log.1.gz", part, 5*time.Hour)
	s.put("gone.log.7.gz", part, 7*time.Hour)
	s.put("a.log"+unfinished, []byte("x"), 0)
	s.put("a.log.old", part, 9*time.Hour)
	s.put("a.csv.1", part, 9*time.Hour)
	if err := s.tidy(); err != nil {
		t.Fatal(err)
	}
	if got := s.names(); !slices.Equal(got, []string{"a.csv.1", "a.log", "a.log.1", "a.log.2", "a.log.old", "gone.log.1.gz"}) {
		t.Fatalf("left: %q\n%s", got, &s.out)
	}
	if n := strings.Count(s.out.String(), "removed "); n != 3 {
		t.Errorf("printed %s", &s.out)
	}
}

// logrotate of AlmaLinux names an archive after its day. This job still puts the
// end of a log where the console looks for it.
func TestArchivesWithADay(t *testing.T) {
	s := newServer(t).onAlma()
	part := lines("x", testLimit/4/4)
	same := time.Now().Add(-90 * time.Hour)
	live := lines("now", 5*testShare)
	s.put("../messages", live, 0)
	s.put("../messages-20261220", part, 0)
	s.put("../messages-20261213", part, 0)
	s.put("../messages-20261206.gz", append(part, part...), 0)
	s.put("../secure-20261129", part, 200*time.Hour)
	s.put("../syslog", live, 0) // not a log of this system
	for _, name := range []string{"../messages-20261220", "../messages-20261213", "../messages-20261206.gz"} {
		if err := os.Chtimes(s.path(name), same, same); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.tidy(); err != nil {
		t.Fatal(err)
	}
	var got []string
	entries, err := os.ReadDir(s.path(".."))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			got = append(got, e.Name())
		}
	}
	if !slices.Equal(got, []string{"messages", "messages-20261213", "messages-20261220", "messages.1", "syslog"}) {
		t.Fatalf("left: %q\n%s", got, &s.out)
	}
	if first := s.read("../messages.1"); len(s.read("../messages")) != 0 || len(first) < testShare-100 || !bytes.HasSuffix(live, first) {
		t.Errorf("kept %d bytes", len(first))
	}
}

func TestLockOfLogrotateOnAlmaLinux(t *testing.T) {
	s := newServer(t).onAlma()
	if got := strings.TrimPrefix(rotationState(s.root), s.root); got != "/var/lib/logrotate/logrotate.status" {
		t.Fatal(got)
	}
	if free, err := tryLock(s.rotationState()); !free || err != nil {
		t.Fatal(free, err)
	}
	s.put("pg.log", lines("p", 3*testShare), 0)
	if err := s.tidy(); err != nil || !strings.HasPrefix(s.out.String(), "left the database logs alone") {
		t.Fatalf("while logrotate runs: %v %s", err, &s.out)
	}
}

// What stands between the copy and the start of a record could be the second
// half of a statement with a password.
func TestCopyBeginsWithAWholeRecord(t *testing.T) {
	s := newServer(t)
	tail := lines("after", testShare/2)
	log := append(lines("before", 3*testShare), "LOG:  statement: ALTER ROLE app PASSWORD\n"...)
	log = append(log, bytes.Repeat([]byte("\t'secret'\n"), testShare/10)...)
	s.put("pg.log", append(log, tail...), 0)
	if err := s.tidy(); err != nil {
		t.Fatal(err)
	}
	if got := s.read("pg.log.1"); !bytes.Equal(got, tail) {
		t.Fatalf("%d bytes begin with %.60q", len(got), got)
	}

	s.put("one.log", bytes.Repeat([]byte("x"), 3*testShare), 0)
	if err := s.tidy(); err != nil {
		t.Fatal(err)
	}
	if got := s.read("one.log.1"); len(got) != 0 {
		t.Fatalf("a line without a start: %d bytes", len(got))
	}
}

func TestHostileEntriesAreLeftAlone(t *testing.T) {
	s := newServer(t)
	outside := filepath.Join(s.root, "outside")
	big := lines("precious", 4*testShare)
	link := func(name string) string { return s.path(name) }
	old := time.Now().Add(-1000 * time.Hour)
	if err := errors.Join(
		os.WriteFile(outside, big, 0o600),
		os.Symlink(outside, link("sym.log")), os.Symlink(outside, link("sym.log.1")),
		os.Link(outside, link("hard.log")), os.Link(outside, link("hard.log.3.gz")),
		syscall.Mkfifo(link("pipe.log"), 0o600), syscall.Mkfifo(link("pipe.log.1"), 0o600),
		os.Mkdir(link("dir.log"), 0o700), os.Mkdir(link("dir.log.2.gz"), 0o700),
		os.Symlink(outside, link("a.log.3.gz")), os.Mkdir(link("b.log.1"), 0o700),
		os.Symlink(outside, link("c.log"+unfinished)),
		os.Chtimes(outside, old, old),
	); err != nil {
		t.Fatal(err)
	}
	s.put("a.log", lines("a", 3*testShare), 0)
	s.put("a.log.1", []byte("a1"), time.Hour)
	s.put("a.log.2.gz", []byte("a2"), 2*time.Hour)
	s.put("b.log", lines("b", 3*testShare), 0)
	s.put("c.log", lines("c", 3*testShare), 0)
	s.put("evil\n<0>fake.log", big, 0)
	before := s.names()
	start := time.Now()
	err := s.tidy()
	if time.Since(start) > 5*time.Second {
		t.Fatal("waited")
	}
	// Nothing can stand at b.log.1, and nothing can be made for c.log.
	if err == nil || !strings.Contains(err.Error(), "b.log.1 is not") || !strings.Contains(err.Error(), "shorten c.log") || strings.Contains(err.Error(), "a.log") {
		t.Fatalf("error: %v", err)
	}
	if raw, err := os.ReadFile(outside); err != nil || !bytes.Equal(raw, big) {
		t.Fatalf("the file outside changed: %d bytes %v", len(raw), err)
	}
	if info, err := os.Stat(outside); err != nil || info.Mode().Perm() != 0o600 || !info.ModTime().Equal(old.Truncate(time.Nanosecond)) {
		t.Errorf("the file outside changed: %v %v", info, err)
	}
	// The archive passes over the number that a link has taken.
	want := append(slices.Clone(before), "a.log.4.gz")
	slices.Sort(want)
	if got := s.names(); !slices.Equal(got, want) {
		t.Fatalf("names\n got %q\nwant %q", got, want)
	}
	if len(s.read("a.log")) != 0 || len(s.read("b.log")) == 0 || len(s.read("c.log")) == 0 || len(s.read("evil\n<0>fake.log")) != len(big) {
		t.Error("the wrong logs were shortened")
	}
}

func TestDirectoryThatIsALink(t *testing.T) {
	s := newServer(t)
	elsewhere := filepath.Join(s.root, "elsewhere")
	if err := errors.Join(os.Remove(s.path("")), os.Mkdir(elsewhere, 0o755), os.WriteFile(filepath.Join(elsewhere, "x.log"), lines("x", 3*testShare), 0o600), os.Symlink("../../elsewhere", s.path(""))); err != nil {
		t.Fatal(err)
	}
	if err := s.tidy(); err == nil {
		t.Error("a link was followed")
	}
	if names, _ := os.ReadDir(elsewhere); len(names) != 1 {
		t.Errorf("changed: %v", names)
	}
}

// One part that fails must not keep the others from their work.
func TestPartsDoNotStopEachOther(t *testing.T) {
	s := newServer(t)
	journal := filepath.Join(s.root, "var/log/journal", ownID)
	if err := errors.Join(os.MkdirAll(journal, 0o755), os.WriteFile(filepath.Join(journal, "system.journal"), bytes.Repeat([]byte("x"), testLimit), 0o640),
		os.WriteFile(filepath.Join(s.root, "var/log/syslog"), lines("s", 3*testShare), 0o640)); err != nil {
		t.Fatal(err)
	}
	s.put("pg.log", lines("p", 3*testShare), 0)
	system, database, err := Usage(context.Background(), s.root)
	if err != nil || system < testLimit+3*testShare || database < 3*testShare || database > 4*testShare {
		t.Fatalf("usage: %d %d %v", system, database, err)
	}
	if err := s.tidy(); err == nil || !strings.HasPrefix(err.Error(), "journal: ") || strings.Contains(err.Error(), "\n") {
		t.Fatalf("error: %v", err)
	}
	if strings.Count(s.out.String(), "shortened ") != 2 || len(s.read("pg.log")) != 0 {
		t.Fatalf("printed %s", &s.out)
	}
}

func TestOwnerAndModeOfTheLog(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
	s := newServer(t)
	s.put("pg.log", lines("p", 3*testShare), 0)
	s.put("pg.log.1", []byte("older\n"), time.Hour)
	if err := errors.Join(os.Chown(s.path("pg.log"), 4001, 4002), os.Chmod(s.path("pg.log"), 0o604), os.Chown(s.path("pg.log.1"), 4003, 4004), os.Chmod(s.path("pg.log.1"), 0o440)); err != nil {
		t.Fatal(err)
	}
	if err := s.tidy(); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string]string{"pg.log": "4001:4002 604", "pg.log.1": "4001:4002 604", "pg.log.2.gz": "4003:4004 440"} {
		info, err := os.Stat(s.path(name))
		if err != nil {
			t.Fatal(err)
		}
		st := info.Sys().(*syscall.Stat_t)
		if got := fmt.Sprintf("%d:%d %o", st.Uid, st.Gid, info.Mode().Perm()); got != want {
			t.Errorf("%s: %s, want %s", name, got, want)
		}
	}
}

func (s *server) rotationState() *os.File {
	s.t.Helper()
	path := rotationState(s.root)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		s.t.Fatal(err)
	}
	f, err := os.Create(path)
	if err != nil {
		s.t.Fatal(err)
	}
	s.t.Cleanup(func() { _ = f.Close() })
	return f
}

func TestLogsWaitForLogrotate(t *testing.T) {
	s := newServer(t)
	logrotate := s.rotationState()
	if free, err := tryLock(logrotate); !free || err != nil {
		t.Fatal(free, err)
	}
	s.put("pg.log", []byte("small\n"), 0)
	if err := s.tidy(); err != nil || s.out.Len() > 0 {
		t.Fatalf("nothing to do: %v %s", err, &s.out)
	}
	big := lines("p", 3*testShare)
	s.put("pg.log", big, 0)
	s.put("pg.log.1", big, time.Hour)
	if err := s.tidy(); err != nil || s.out.String() != "left the database logs alone, because logrotate is at work. The next run looks again\n" {
		t.Fatalf("while logrotate runs: %v %s", err, &s.out)
	}
	if !bytes.Equal(s.read("pg.log"), big) || !bytes.Equal(s.read("pg.log.1"), big) || len(s.names()) != 2 {
		t.Fatalf("changed: %q", s.names())
	}
	_ = logrotate.Close()
	if err := s.tidy(); err != nil || len(s.read("pg.log")) != 0 {
		t.Fatalf("after logrotate: %v %s", err, &s.out)
	}
}

func TestLogrotateWaitsForTheJob(t *testing.T) {
	s := newServer(t)
	unlock, free, err := lockRotation(s.root)
	if !free || err != nil {
		t.Fatalf("without logrotate: %v %v", free, err)
	}
	unlock()
	logrotate := s.rotationState()
	if unlock, free, err = lockRotation(s.root); !free || err != nil {
		t.Fatal(free, err)
	}
	if got, err := tryLock(logrotate); got || err != nil {
		t.Fatalf("both have the lock: %v", err)
	}
	unlock()
	if got, err := tryLock(logrotate); !got || err != nil {
		t.Fatalf("the lock stays: %v", err)
	}
}

// Without the lock too: the first run of logrotate has no file to hold it on.
func TestArchiveThatIsStillWritten(t *testing.T) {
	s := newServer(t)
	s.put("pg.log.1", []byte("the first half\n"), 0)
	dir, err := databaseLogs.open(s.root)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	l, err := databaseLogs.list(context.Background(), dir)
	if err != nil || len(l.archives) != 1 {
		t.Fatal(l, err)
	}
	whole := []byte("the first half\nand the second\n")
	s.put("pg.log.1", whole, 0)
	if err := shift(context.Background(), dir, l, "pg.log", testLimit); !errors.Is(err, errRotated) {
		t.Fatalf("shift: %v", err)
	}
	if got := s.names(); !slices.Equal(got, []string{"pg.log.1"}) || !bytes.Equal(s.read("pg.log.1"), whole) {
		t.Fatalf("left %q", got)
	}
}

func TestLogWhoseArchivesWereJustMoved(t *testing.T) {
	s := newServer(t)
	big := lines("p", 3*testShare)
	s.put("pg.log", big, 0)
	s.put("pg.log.2", []byte("older\n"), 48*time.Hour)
	if err := s.tidy(); !errors.Is(err, errRotated) || !bytes.Equal(s.read("pg.log"), big) || len(s.names()) != 2 {
		t.Fatalf("%v, left %q", err, s.names())
	}
	info, err := os.Stat(s.path("pg.log.2"))
	if err != nil {
		t.Fatal(err)
	}
	for age, want := range map[time.Duration]bool{0: true, 59 * time.Minute: true, 61 * time.Minute: false, -time.Hour: false} {
		at := info.Sys().(*syscall.Stat_t)
		at.Ctim = syscall.NsecToTimespec(time.Now().Add(-age - time.Millisecond).UnixNano())
		if got := justMoved(file{info: info}); got != want {
			t.Errorf("moved %s ago: %v", age, got)
		}
	}
}

// A program goes on writing while its log is shortened again and again. What is
// left is whole and in order, and next to nothing falls between the last look at
// the log and its truncation. A busy machine can stop the program just there, so one try
// of three is enough for that.
func TestWriterThatGoesOn(t *testing.T) {
	for try := 1; ; try++ {
		lost, written := writeWhileTidied(t)
		if lost < 0 {
			t.Fatalf("%d of %d bytes are lost", lost, written)
		}
		if lost <= written/100 {
			return
		}
		if try == 3 {
			t.Fatalf("%d of %d bytes are lost, and more than one of a hundred in each try", lost, written)
		}
	}
}

func writeWhileTidied(t *testing.T) (lost, written int64) {
	t.Helper()
	s := newServer(t)
	s.put("pg.log", nil, 0)
	f, err := os.OpenFile(s.path("pg.log"), os.O_WRONLY|os.O_APPEND, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	stop, wrote := make(chan struct{}), make(chan int)
	go func() {
		n := 0
		defer func() { wrote <- n }()
		for {
			select {
			case <-stop:
				return
			default:
			}
			size, err := fmt.Fprintf(f, "record %d %s\n", n, strings.Repeat("x", n%90))
			written += int64(size)
			if err != nil {
				t.Error(err)
				return
			}
			if n++; n%20 == 0 {
				time.Sleep(time.Millisecond)
			}
		}
	}()
	rounds, moved := 0, int64(0)
	for end := time.Now().Add(4 * time.Second); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		if err := s.tidy(); err != nil {
			t.Error(err)
			break
		}
		if strings.Contains(s.out.String(), "shortened ") {
			rounds++
			moved += endOfCopy(t, s.path("pg.log.1"))
		}
	}
	close(stop)
	n := <-wrote
	lost = written - moved - int64(len(s.read("pg.log")))
	var all []byte
	for number := 200; number > 1; number-- {
		if name := fmt.Sprintf("pg.log.%d.gz", number); slices.Contains(s.names(), name) {
			all = append(all, s.read(name)...)
		}
	}
	all = append(append(all, s.read("pg.log.1")...), s.read("pg.log")...)
	seen, last := 0, -1
	for _, line := range strings.Split(strings.TrimSuffix(string(all), "\n"), "\n") {
		number := -1
		if _, err := fmt.Sscanf(line, "record %d", &number); err != nil || number <= last {
			// The copy ends after a second share, also within a line, when the program stood
			// still for so long that more was written. That is one of the tries that count
			// as lost.
			if lost > written/100 {
				return lost, written
			}
			t.Fatalf("line %.60q after %d", line, last)
		}
		seen, last = seen+1, number
	}
	t.Logf("%d rounds; %d of %d records are kept; %d of %d bytes fell in between", rounds, seen, n, lost, written)
	if rounds < 2 || last != n-1 {
		t.Fatalf("%d rounds, the last record is %d of %d", rounds, last, n)
	}
	return lost, written
}

// endOfCopy returns how long the log was that a copy was made from.
func endOfCopy(t *testing.T, path string) int64 {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	o, ok := ReadOrigin(f)
	info, err := f.Stat()
	if !ok || err != nil {
		t.Fatalf("no origin: %v", err)
	}
	return o.Cut + info.Size()
}

// A log that fills the disk must be shortened without space to spare.
func TestFullDisk(t *testing.T) {
	if os.Getuid() != 0 {
		t.Skip("needs root")
	}
	s := newServer(t)
	if err := unix.Mount("tmpfs", s.path(""), "tmpfs", 0, "size=2m"); err != nil {
		t.Skip("cannot mount: ", err)
	}
	defer func() { _ = unix.Unmount(s.path(""), unix.MNT_DETACH) }()
	s.put("pg.log.1", []byte("older\n"), time.Hour)
	f, err := os.Create(s.path("pg.log"))
	if err != nil {
		t.Fatal(err)
	}
	text := lines("full", 3<<20)
	n, err := f.Write(text)
	_ = f.Close()
	if !errors.Is(err, syscall.ENOSPC) {
		t.Fatalf("wrote %d: %v", n, err)
	}
	if err := s.tidy(); err != nil {
		t.Fatal(err)
	}
	if got := s.names(); !slices.Equal(got, []string{"pg.log", "pg.log.1", "pg.log.2"}) && !slices.Equal(got, []string{"pg.log", "pg.log.1", "pg.log.2.gz"}) {
		t.Fatalf("names: %q", got)
	}
	first := s.read("pg.log.1")
	if len(s.read("pg.log")) != 0 || len(first) < testShare-100 || !bytes.HasSuffix(text[:n], first) {
		t.Fatalf("kept %d bytes", len(first))
	}
}
