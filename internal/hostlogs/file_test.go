package hostlogs

import (
	"context"
	"errors"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

var logStart = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)

// pgLog writes a PostgreSQL log and remembers what a reader must find in it.
type pgLog struct {
	t     testing.TB
	path  string
	rnd   *rand.Rand
	n     int
	want  []Entry
	whole map[Entry]string // the text of entries that are cut
	fresh bool             // the file is new
	each  bool             // write every record with a call of its own
	level string           // of the last record that is not a DETAIL or the like
	at    time.Time
}

func newPgLog(t testing.TB, seed int64) *pgLog {
	return &pgLog{t: t, path: filepath.Join(t.TempDir(), "postgresql-18-main.log"), rnd: rand.New(rand.NewSource(seed)), level: levelInfo, fresh: true, at: logStart, whole: map[Entry]string{}}
}

func (l *pgLog) file(flags int, text string) {
	f, err := os.OpenFile(l.path, os.O_CREATE|os.O_WRONLY|flags, 0o600)
	if err == nil {
		_, err = f.WriteString(text)
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		l.t.Fatal(err)
	}
}

// write appends n random records.
func (l *pgLog) write(n int) {
	batch := ""
	defer func() { l.file(os.O_APPEND, batch) }()
	for range n {
		l.n++
		l.at = l.at.Add(time.Duration(l.rnd.Intn(5000)) * time.Millisecond)
		body := fmt.Sprintf("record %d %s", l.n, strings.Repeat("x", l.rnd.Intn(120)))
		if l.rnd.Intn(300) == 0 {
			body += strings.Repeat("long ", 14_000) // more than one block
		}
		for range l.rnd.Intn(8) / 5 * l.rnd.Intn(4) {
			body += "\n  more " + fmt.Sprint(l.rnd.Intn(1000))
		}
		e := Entry{Time: l.at.Format("2006-01-02T15:04:05.000000Z"), Level: levelInfo}
		severity := []string{"LOG", "ERROR", "WARNING", "DETAIL", "STATEMENT", "FATAL", "none", "LOG", "LOG"}[l.rnd.Intn(9)]
		if l.fresh { // what it follows would be in a file that is gone later
			severity, l.fresh = "LOG", false
		}
		e.Text = body
		switch severity {
		case "ERROR":
			e.Level, l.level = levelError, levelError
		case "WARNING":
			e.Level, l.level = levelWarning, levelWarning
		case "FATAL":
			e.Level, l.level, e.Text = levelError, levelError, "FATAL: "+body
		case "DETAIL", "STATEMENT":
			e.Level, e.Text = l.level, severity+": "+body
		case "LOG":
			l.level = levelInfo
		}
		line := l.at.Format("2006-01-02 15:04:05.000") + " UTC [77] "
		if l.rnd.Intn(2) == 0 {
			e.Origin = fmt.Sprintf("role%d@shop", l.rnd.Intn(3))
			line += e.Origin + " "
		}
		line += severity + ":  "
		if severity == "none" { // without a head: a program PostgreSQL started
			line, e.Origin = "", ""
			body = strings.ReplaceAll(body, "\n", " ")
			e.Text = body
			e.Time = l.want[len(l.want)-1].Time
		}
		batch += line + strings.ReplaceAll(body, "\n", "\n\t") + "\n"
		if l.each {
			l.file(os.O_APPEND, batch)
			batch = ""
		}
		whole := e.Text
		if e.Text, e.Cut = cutText(whole, maxText); e.Cut {
			l.whole[e] = whole
		}
		l.want = append(l.want, e)
	}
}

// rotate does what logrotate does, and returns how many records are gone.
func (l *pgLog) rotate(copyTruncate bool) {
	l.fresh = true
	if !copyTruncate {
		_ = os.Remove(l.path + ".1")
		if err := os.Rename(l.path, l.path+".1"); err != nil {
			l.t.Fatal(err)
		}
		l.file(os.O_TRUNC, "")
		return
	}
	raw, err := os.ReadFile(l.path)
	if err == nil {
		_ = os.Remove(l.path + ".1")
		err = os.WriteFile(l.path+".1", raw, 0o600)
	}
	if err == nil {
		err = os.Truncate(l.path, 0)
	}
	if err != nil {
		l.t.Fatal(err)
	}
}

func testHelper(now func() time.Time) *Helper {
	return &Helper{start: func(context.Context, bool, string, ...string) (command, error) {
		return nil, errors.New("no command here")
	}, now: now}
}

func later() time.Time { return time.Now().Add(time.Hour) }

func (l *pgLog) filtered(from int, q Query) []Entry {
	var out []Entry
	for _, e := range l.want[from:] {
		text := e.Text
		if e.Cut {
			text = l.whole[e]
		}
		if q.Level != "" && slices.Index(levels, e.Level) > slices.Index(levels, q.Level) {
			continue
		}
		if !strings.Contains(strings.ToLower(text+"\n"+e.Origin), strings.ToLower(q.Search)) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func sameEntries(t *testing.T, what string, got, want []Entry) {
	t.Helper()
	seen := map[string]bool{}
	for i, e := range got {
		if e.ID == "" || seen[e.ID] {
			t.Fatalf("%s: entry %d has the ID %q again", what, i, e.ID)
		}
		seen[e.ID] = true
	}
	for i := 0; i < max(len(got), len(want)); i++ {
		if i >= len(got) || i >= len(want) {
			t.Fatalf("%s: %d entries, want %d", what, len(got), len(want))
		}
		g := got[i]
		g.ID = ""
		if g != want[i] {
			t.Fatalf("%s: entry %d of %d\n got %.300v\nwant %.300v", what, i, len(want), g, want[i])
		}
	}
}

func randomQuery(rnd *rand.Rand) Query {
	return Query{
		Limit:  1 + rnd.Intn([]int{3, 40, 500}[rnd.Intn(3)]),
		Level:  []string{"", "", "error", "warning", "info", "debug"}[rnd.Intn(6)],
		Search: []string{"", "", "RECORD 1", "role1@", "more", "nowhere"}[rnd.Intn(6)],
	}
}

type reader func(Query) (Page, error)

// allBack pages from the newest entry to the oldest.
func allBack(t *testing.T, read reader, q Query) (got []Entry, newest string) {
	t.Helper()
	for pages := 0; ; pages++ {
		page, err := read(q)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Entries) > q.Limit || pages > 5000 {
			t.Fatalf("page %d with %d entries, limit %d", pages, len(page.Entries), q.Limit)
		}
		if pages == 0 {
			newest = page.Newest
		}
		got = append(slices.Clone(page.Entries), got...)
		if page.Older == "" {
			return got, newest
		}
		if page.Older == q.Before {
			t.Fatalf("older stays at %q", q.Before)
		}
		q.Before = page.Older
	}
}

// allForward pages from a position to the end.
func allForward(t *testing.T, read reader, q Query) (got []Entry, newest string) {
	t.Helper()
	for pages := 0; ; pages++ {
		page, err := read(q)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, page.Entries...)
		if page.Newest == q.After || pages > 5000 {
			return got, page.Newest
		}
		q.After = page.Newest
	}
}

func TestFilePagingLosesAndRepeatsNothing(t *testing.T) {
	t.Parallel()
	for seed := int64(1); seed <= 24; seed++ {
		t.Run(fmt.Sprint("seed ", seed), func(t *testing.T) {
			t.Parallel()
			testFilePaging(t, seed)
		})
	}
}

func testFilePaging(t *testing.T, seed int64) {
	l := newPgLog(t, seed)
	h := testHelper(later)
	read := func(q Query) (Page, error) { return h.readFile(context.Background(), l.path, postgresFormat, q) }

	l.write(l.rnd.Intn(300))
	keep := 0 // the first record that is still in one of the two files
	for range 3 {
		q := randomQuery(l.rnd)
		got, mark := allBack(t, read, q)
		sameEntries(t, fmt.Sprintf("back %+v", q), got, l.filtered(keep, q))

		// What comes after a position, with a rotation in between.
		had := len(l.want)
		l.write(l.rnd.Intn(100))
		keep = had
		if raw, err := os.ReadFile(l.path); err == nil {
			keep = len(l.want) - countRecords(string(raw))
		}
		l.rotate(l.rnd.Intn(2) == 0)
		l.write(l.rnd.Intn(300))
		if mark != "" {
			q = randomQuery(l.rnd)
			q.After = mark
			got, _ = allForward(t, read, q)
			sameEntries(t, fmt.Sprintf("forward %+v", q), got, l.filtered(had, q))
		}
	}
	q := randomQuery(l.rnd)
	got, _ := allBack(t, read, q)
	sameEntries(t, fmt.Sprintf("last back %+v", q), got, l.filtered(keep, q))
}

func countRecords(raw string) (n int) {
	for _, line := range strings.SplitAfter(raw, "\n") {
		if line != "" && line[0] != '\t' {
			n++
		}
	}
	return n
}

// A page polls while the server writes and rotates its log.
func TestFilePollWhileWriting(t *testing.T) {
	t.Parallel()
	l := newPgLog(t, 99)
	l.each = true
	h := testHelper(time.Now)
	l.write(20)
	done := make(chan struct{})
	writes := func() {
		defer close(done)
		for range 5 {
			l.write(60)
			time.Sleep(40 * time.Millisecond)
		}
		l.rotateLocked()
		for range 5 {
			l.write(60)
			time.Sleep(40 * time.Millisecond)
		}
	}
	var got []Entry
	q := Query{Limit: 50}
	for writing, finished := false, false; ; {
		page, err := h.readFile(context.Background(), l.path, postgresFormat, q)
		if err != nil {
			t.Fatal(err)
		}
		if q.After == "" && page.Older != "" {
			t.Fatal("the first page does not reach the start")
		}
		got = append(got, page.Entries...)
		if page.Newest == q.After && finished {
			break
		}
		if q.After = page.Newest; q.After == "" {
			got = nil
		}
		if !writing { // not before the first page, which has to reach the start
			writing = true
			go writes()
		}
		select {
		case <-done:
			if !finished {
				time.Sleep(2 * settle)
			}
			finished = true
		default:
		}
	}
	<-done
	sameEntries(t, "poll", got, l.want)
}

// rotateLocked is rotate with the pause between copy and truncate that
// logrotate has.
func (l *pgLog) rotateLocked() {
	raw, err := os.ReadFile(l.path)
	if err != nil {
		l.t.Error(err)
		return
	}
	if err := os.WriteFile(l.path+".1", raw[:len(raw)/2], 0o600); err != nil {
		l.t.Error(err)
	}
	time.Sleep(60 * time.Millisecond)
	if err := os.WriteFile(l.path+".1", raw, 0o600); err != nil {
		l.t.Error(err)
	}
	time.Sleep(60 * time.Millisecond)
	if err := os.Truncate(l.path, 0); err != nil {
		l.t.Error(err)
	}
}

// The ERROR of the first line is in a file that is gone.
func TestFileRecordsWithoutTheOneTheyFollow(t *testing.T) {
	t.Parallel()
	l := newPgLog(t, 8)
	l.file(0, "tar: x\n2026-12-22 18:01:02.003 UTC [1] a@b DETAIL:  y\n2026-12-22 18:01:03.003 UTC [1] a@b ERROR:  z\n2026-12-22 18:01:03.003 UTC [1] a@b HINT:  h\n")
	h := testHelper(later)
	read := func(q Query) (Page, error) { return h.readFile(context.Background(), l.path, postgresFormat, q) }
	back, _ := allBack(t, read, Query{Limit: 1})
	var got []string
	for _, e := range back {
		got = append(got, e.Level+" "+e.Text)
	}
	if strings.Join(got, "|") != "info tar: x|info DETAIL: y|error z|error HINT: h" {
		t.Fatalf("got %q", got)
	}
	forward, _ := allForward(t, read, Query{Limit: 1, After: back[0].ID})
	if !slices.Equal(forward, back[1:]) {
		t.Fatalf("forward %v\nback %v", forward, back[1:])
	}
}

func TestFileUnfinishedLine(t *testing.T) {
	t.Parallel()
	l := newPgLog(t, 5)
	now := time.Now()
	h := testHelper(func() time.Time { return now })
	const head = "2026-12-22 18:01:02.003 UTC [1201] a@b "
	l.file(0, head+"LOG:  one\n"+head+"LOG:  tw")
	texts := func(q Query) (string, string) {
		q.Limit = 10
		page, err := h.readFile(context.Background(), l.path, postgresFormat, q)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range page.Entries {
			out = append(out, e.Text)
		}
		return strings.Join(out, "|"), page.Newest
	}
	now = time.Now().Add(time.Second)
	got, newest := texts(Query{})
	if got != "one" {
		t.Fatalf("while it is written: %q", got)
	}
	l.file(os.O_APPEND, "o\n")
	now = time.Now().Add(time.Second)
	if got, _ = texts(Query{After: newest}); got != "two" {
		t.Fatalf("when it is finished: %q", got)
	}
	l.file(os.O_APPEND, head+"LOG:  thr")
	now = time.Now().Add(time.Minute)
	if got, newest = texts(Query{}); got != "one|two|thr" {
		t.Fatalf("left unfinished: %q", got)
	}
	// It goes on after all: shown again as a whole, never as its second half.
	l.file(os.O_APPEND, "ee\n")
	now = time.Now().Add(time.Minute)
	if got, _ = texts(Query{After: newest}); got != "three" {
		t.Fatalf("went on: %q", got)
	}
	now = time.Now()
	if got, _ = texts(Query{}); got != "one|two" {
		t.Fatalf("a record written just now: %q", got)
	}
}

func TestFilePositionsThatAreGoneOrForged(t *testing.T) {
	t.Parallel()
	l := newPgLog(t, 6)
	h := testHelper(later)
	read := func(q Query) Page {
		q.Limit = 500
		page, err := h.readFile(context.Background(), l.path, postgresFormat, q)
		if err != nil {
			t.Fatal(err)
		}
		return page
	}
	const head = "2026-12-22 18:01:02.003 UTC [1201] a@b "
	const first = head + "LOG:  statement: ALTER ROLE app PASSWORD\n\t'topsecretvalue' LOGIN\n"
	l.file(0, first+head+"LOG:  last\n")
	parts, err := openLog(context.Background(), l.path, postgresFormat, later())
	if err != nil {
		t.Fatal(err)
	}
	// Every offset, also in the middle of a secret: nothing of it may show.
	for off := int64(1); off < parts.parts[0].size+20; off++ {
		position := fmt.Sprintf("f%x.%s", off, parts.parts[0].hash(min(off, parts.parts[0].size)))
		for _, q := range []Query{{After: position}, {Before: position}} {
			for _, e := range read(q).Entries {
				for i := 0; i+4 <= len("topsecretvalue"); i++ {
					if strings.Contains(e.Text, "topsecretvalue"[i:i+4]) {
						t.Fatalf("offset %d: %+v shows %q", off, q, e.Text)
					}
				}
			}
		}
	}
	parts.close()

	mark := read(Query{}).Newest
	l.file(os.O_TRUNC, head+"LOG:  new\n")
	if page := read(Query{After: mark}); len(page.Entries) != 1 || page.Entries[0].Text != "new" || page.Older != "" {
		t.Fatalf("after a position that is gone: %+v", page)
	}
	if page := read(Query{Before: mark}); len(page.Entries) != 0 || page.Older != "" {
		t.Fatalf("before a position that is gone: %+v", page)
	}
	for _, bad := range []string{"c1.2", "f1", "f0.0011223344556677", "f1.00", "fffffffffffffffffffff.0011223344556677"} {
		if _, err := h.readFile(context.Background(), l.path, postgresFormat, Query{Limit: 1, After: bad}); !errors.Is(err, ErrBadPosition) {
			t.Errorf("%s: %v", bad, err)
		}
	}
	if page, err := h.readFile(context.Background(), l.path+"x", postgresFormat, Query{Limit: 1}); err != nil || len(page.Entries) != 0 || page.Newest != "" {
		t.Errorf("no file: %+v %v", page, err)
	}
	if page, err := h.readFile(context.Background(), l.path+"x", postgresFormat, Query{Limit: 1, After: mark}); err != nil || page.Newest != mark {
		t.Errorf("no file for a moment: %+v %v", page, err)
	}
	l.file(os.O_TRUNC, "")
	if page := read(Query{}); len(page.Entries) != 0 || page.Newest != "" || page.Older != "" {
		t.Errorf("empty file: %+v", page)
	}
}

func TestFileBounds(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	h := testHelper(later)
	line := func(i int) string {
		return logStart.Add(time.Duration(i)*time.Second).Format("2006-01-02 15:04:05.000") + fmt.Sprintf(" UTC [7] LOG:  n%d", i)
	}
	write := func(name string, lines func(b *strings.Builder)) string {
		var b strings.Builder
		lines(&b)
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(b.String()), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	read := func(path string, q Query) Page {
		start := time.Now()
		page, err := h.readFile(context.Background(), path, postgresFormat, q)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("%s %+v: %d entries, partial %v, %v", filepath.Base(path), q, len(page.Entries), page.Partial, time.Since(start))
		return page
	}
	t.Run("lines", func(t *testing.T) {
		t.Parallel()
		many := write("many", func(b *strings.Builder) {
			for i := range 120_000 {
				b.WriteString(line(i) + "\n")
			}
		})
		q := Query{Limit: 5, Search: "n7$"}
		page := read(many, q)
		if !page.Partial || page.Older == "" || len(page.Entries) != 0 {
			t.Fatalf("50,000 lines: %+v", page)
		}
		for pages := 1; page.Older != ""; pages++ {
			q.Before = page.Older
			if page = read(many, q); pages > 3 {
				t.Fatal("does not get to the start")
			}
		}
		if page.Partial {
			t.Fatal("the last page is not partial")
		}
	})
	t.Run("bytes", func(t *testing.T) {
		t.Parallel()
		wide := write("wide", func(b *strings.Builder) {
			for i := range 700 {
				b.WriteString(line(i) + strings.Repeat(" wide", 20<<10) + "\n")
			}
		})
		page := read(wide, Query{Limit: 5, Search: "nothing"})
		if !page.Partial || page.Older == "" {
			t.Fatalf("32 MiB: partial %v older %q", page.Partial, page.Older)
		}
		if page = read(wide, Query{Limit: 500}); !page.Partial || len(page.Entries) < 100 || len(page.Entries) > 130 || page.Older == "" || !page.Entries[0].Cut {
			t.Fatalf("1 MiB: %d entries, partial %v", len(page.Entries), page.Partial)
		}
		size := 0
		for _, e := range page.Entries {
			size += len(e.Text)
		}
		if size > 1<<20 {
			t.Fatalf("%d bytes of text", size)
		}

	})
	t.Run("hole", func(t *testing.T) {
		t.Parallel()
		// A hole of NULs, as a file that was truncated under its writer has.
		hole := write("hole", func(b *strings.Builder) {
			b.WriteString(line(0) + "\n" + strings.Repeat("\x00", 40<<20) + line(1) + "\n" + line(2) + "\n")
		})
		page := read(hole, Query{Limit: 500})
		for page.Older != "" {
			page = read(hole, Query{Limit: 500, Before: page.Older})
		}
		if len(page.Entries) == 0 || page.Entries[0].Text != "n0" {
			t.Fatalf("behind a hole: %.200v", page.Entries)
		}
	})
}

func TestFileSince(t *testing.T) {
	t.Parallel()
	l := newPgLog(t, 7)
	l.write(400)
	now := l.at.Add(time.Second)
	if err := os.Chtimes(l.path, logStart, logStart); err != nil {
		t.Fatal(err)
	}
	h := testHelper(func() time.Time { return now })
	var want []Entry
	for _, e := range l.want {
		if at, _ := time.Parse(time.RFC3339Nano, e.Time); !at.Before(now.Add(-15 * time.Minute)) {
			want = append(want, e)
		}
	}
	if len(want) == 0 || len(want) == len(l.want) {
		t.Fatalf("%d of %d entries tell nothing", len(want), len(l.want))
	}
	got, _ := allBack(t, func(q Query) (Page, error) { return h.readFile(context.Background(), l.path, postgresFormat, q) }, Query{Limit: 30, Since: "15m"})
	sameEntries(t, "since", got, want)
}
