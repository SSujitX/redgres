package hostlogs

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"math/rand"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// output is a command that has already run.
type output struct {
	*bytes.Reader
	err error
}

func (o output) finish() error {
	if o.Len() > 0 {
		return nil // ended before it was read to the end
	}
	return o.err
}

type logLine struct {
	at   time.Time // as stored
	text string
	own  bool // in the journal of Redgres
}

func flagValue(args []string, name string) string {
	for i, arg := range args {
		if arg == name {
			return args[i+1]
		}
		if value, ok := strings.CutPrefix(arg, name+"="); ok {
			return value
		}
	}
	return ""
}

// dockerLogs answers docker logs as Docker 29 does: --tail counts lines of the
// whole log, --until ends at the first line that is newer, --since is inclusive.
func dockerLogs(t *testing.T, lines *[]logLine) func(context.Context, bool, string, ...string) (command, error) {
	moment := func(s string) time.Time {
		seconds, nanos, ok := strings.Cut(s, ".")
		sec, err1 := strconv.ParseInt(seconds, 10, 64)
		nano, err2 := strconv.ParseInt(nanos, 10, 64)
		if !ok || len(nanos) != 9 || err1 != nil || err2 != nil {
			t.Errorf("docker does not understand %q", s)
		}
		return time.Unix(sec, nano)
	}
	return func(_ context.Context, merged bool, path string, args ...string) (command, error) {
		if path != docker || !merged || args[0] != "logs" || args[len(args)-1] != "redgres-redis" {
			t.Errorf("unexpected %s %q", path, args)
		}
		selected := *lines
		if tail := flagValue(args, "--tail"); tail != "" {
			n, _ := strconv.Atoi(tail)
			selected = selected[max(0, len(selected)-n):]
		}
		var b bytes.Buffer
		for _, line := range selected {
			if since := flagValue(args, "--since"); since != "" && line.at.Before(moment(since)) {
				continue
			}
			if until := flagValue(args, "--until"); until != "" && line.at.After(moment(until)) {
				break
			}
			b.WriteString(line.at.UTC().Format("2006-01-02T15:04:05.000000000Z") + " " + line.text + "\n")
		}
		return output{Reader: bytes.NewReader(b.Bytes())}, nil
	}
}

func redisLines(rnd *rand.Rand, lines []logLine, n int, at time.Time) ([]logLine, time.Time) {
	for range n {
		at = at.Add([]time.Duration{0, 0, 1, time.Millisecond, time.Second}[rnd.Intn(5)])
		mark := "*#-."[rnd.Intn(4)]
		lines = append(lines, logLine{at: at, text: fmt.Sprintf("1:M 23 Dec 2026 10:48:22.811 %c record %d role%d@", mark, len(lines)+1, rnd.Intn(3))})
		// The other stream of the container was a moment faster.
		if k := len(lines) - 1; k > 0 && rnd.Intn(10) == 0 {
			lines[k-1], lines[k] = lines[k], lines[k-1]
		}
	}
	return lines, at
}

func redisWant(lines []logLine) []Entry {
	sorted := slices.Clone(lines)
	slices.SortStableFunc(sorted, func(a, b logLine) int { return a.at.Compare(b.at) })
	var out []Entry
	for _, line := range sorted {
		p := parseRedis(line.text)
		out = append(out, Entry{Time: line.at.UTC().Format("2006-01-02T15:04:05.000000Z"), Level: p.level, Origin: p.origin, Text: p.text})
	}
	return out
}

func filterEntries(all []Entry, q Query) []Entry {
	return (&pgLog{want: all}).filtered(0, q)
}

func TestContainerPagingLosesAndRepeatsNothing(t *testing.T) {
	t.Parallel()
	for seed := int64(1); seed <= 40; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		var lines []logLine
		h := testHelper(later)
		h.start = dockerLogs(t, &lines)
		read := func(q Query) (Page, error) {
			q.Source = "redis"
			return h.read(context.Background(), q)
		}
		at := logStart
		lines, at = redisLines(rnd, lines, rnd.Intn([]int{5, 900, 3500}[rnd.Intn(3)]), at)
		q := randomQuery(rnd)
		got, mark := allBack(t, read, q)
		sameEntries(t, fmt.Sprintf("seed %d back %+v", seed, q), got, filterEntries(redisWant(lines), q))
		if mark == "" {
			continue
		}
		had := len(lines)
		lines, _ = redisLines(rnd, lines, rnd.Intn(700), at.Add(time.Nanosecond))
		q = randomQuery(rnd)
		q.After = mark
		got, _ = allForward(t, read, q)
		sameEntries(t, fmt.Sprintf("seed %d forward %+v", seed, q), got, filterEntries(redisWant(lines)[had:], q))
	}
}

// Lines of the last moment wait for the next poll: one with an earlier time may
// still follow.
func TestContainerPollWhileWriting(t *testing.T) {
	t.Parallel()
	base := time.Now()
	now := base
	var lines []logLine
	h := testHelper(func() time.Time { return now })
	h.start = dockerLogs(t, &lines)
	add := func(ago time.Duration, text string) { lines = append(lines, logLine{at: now.Add(-ago), text: text}) }
	texts := func(after string) (string, string) {
		page, err := h.read(context.Background(), Query{Source: "redis", Limit: 50, After: after})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range page.Entries {
			out = append(out, e.Text)
		}
		return strings.Join(out, " "), page.Newest
	}
	add(time.Second, "a")
	add(time.Millisecond, "c")
	got, newest := texts("")
	add(2*time.Millisecond, "b") // stored later, but older
	now = base.Add(time.Second)
	more, _ := texts(newest)
	if got != "a" || more != "b c" {
		t.Fatalf("first %q, then %q", got, more)
	}
}

func TestContainerFailures(t *testing.T) {
	t.Parallel()
	h := testHelper(later)
	say := func(text string) {
		h.start = func(context.Context, bool, string, ...string) (command, error) {
			return output{Reader: bytes.NewReader([]byte(text)), err: errors.New("exit status 1")}, nil
		}
	}
	say("Error response from daemon: No such container: redgres-redis\n")
	page, err := h.read(context.Background(), Query{Source: "redis", Limit: 5})
	if err != nil || page.Entries == nil || len(page.Entries) != 0 {
		t.Fatalf("no container: %+v %v", page, err)
	}
	// An update recreates the container; a page that follows it keeps its place.
	const place = "c5.1"
	if page, err = h.read(context.Background(), Query{Source: "redis", Limit: 5, After: place}); err != nil || page.Newest != place {
		t.Fatalf("no container for a moment: %+v %v", page, err)
	}
	h.start = func(context.Context, bool, string, ...string) (command, error) {
		return nil, fmt.Errorf("start docker: %w", fs.ErrNotExist)
	}
	if page, err = h.read(context.Background(), Query{Source: "redis", Limit: 5}); err != nil || len(page.Entries) != 0 {
		t.Fatalf("no docker program: %+v %v", page, err)
	}
	say("Cannot connect to the Docker daemon at unix:///var/run/docker.sock.\n")
	if _, err := h.read(context.Background(), Query{Source: "redis", Limit: 5}); err == nil || !strings.Contains(err.Error(), "Cannot connect") {
		t.Fatalf("no docker: %v", err)
	}
}

// journalOutput answers journalctl for entries that are numbered from 1. Like
// journalctl it finds a cursor by number in the journal it is from, and by time
// in the other.
func journalOutput(t *testing.T, lines *[]logLine, oldest *int) func(context.Context, bool, string, ...string) (command, error) {
	return func(_ context.Context, _ bool, path string, args ...string) (command, error) {
		if path != journalctl {
			t.Errorf("unexpected %s", path)
		}
		order := []int{}
		for i := *oldest; i <= len(*lines); i++ {
			order = append(order, i)
		}
		reverse := slices.Contains(args, "--reverse")
		if cursor := flagValue(args, "--cursor"); cursor != "" {
			_, rest, _ := strings.Cut(cursor, ";i=")
			digits, _, _ := strings.Cut(rest, ";")
			number, err := strconv.ParseInt(digits, 16, 64)
			_, rest, _ = strings.Cut(cursor, ";m=")
			digits, _, _ = strings.Cut(rest, ";")
			micros, failed := strconv.ParseInt(digits, 16, 64)
			if err != nil || failed != nil {
				t.Errorf("cursor %q", cursor)
			}
			order = slices.DeleteFunc(order, func(i int) bool {
				from, to := int(number), i
				if line := (*lines)[i-1]; line.own != strings.HasPrefix(cursor, "s=ef;") {
					from, to = int(micros), int(line.at.UnixMicro())
				}
				return reverse && to > from || !reverse && to < from
			})
		}
		if reverse {
			slices.Reverse(order)
		}
		var b bytes.Buffer
		for _, i := range order {
			line, journal := (*lines)[i-1], "ab"
			if line.own {
				journal = "ef"
			}
			raw, _ := json.Marshal(map[string]string{
				"__CURSOR": fmt.Sprintf("s=%s;i=%x;b=cd;m=%x;t=2;x=3", journal, i, line.at.UnixMicro()), "__REALTIME_TIMESTAMP": strconv.FormatInt(line.at.UnixMicro(), 10),
				"PRIORITY": strconv.Itoa(i % 8), "SYSLOG_IDENTIFIER": "x", "_TRANSPORT": "kernel", "MESSAGE": line.text})
			b.Write(append(raw, '\n'))
		}
		return output{Reader: bytes.NewReader(b.Bytes())}, nil
	}
}

func TestJournalPagingLosesAndRepeatsNothing(t *testing.T) {
	t.Parallel()
	for seed := int64(1); seed <= 40; seed++ {
		rnd := rand.New(rand.NewSource(seed))
		var lines []logLine
		oldest := 1
		h := testHelper(later)
		h.start = journalOutput(t, &lines, &oldest)
		src := []string{"system", "firewall"}[seed%2]
		read := func(q Query) (Page, error) {
			q.Source = src
			return h.read(context.Background(), q)
		}
		write := func(n int) {
			for range n {
				text := fmt.Sprintf("record %d", len(lines)+1)
				if rnd.Intn(2) == 0 {
					text = "[UFW BLOCK] " + text
				}
				lines = append(lines, logLine{at: logStart.Add(time.Duration(len(lines)) * time.Second), text: text})
			}
		}
		want := func(from int, q Query) []Entry {
			var all []Entry
			for i := from; i < len(lines); i++ {
				if src == "firewall" && !strings.HasPrefix(lines[i].text, "[UFW") {
					continue
				}
				level := []string{levelError, levelError, levelError, levelError, levelWarning, levelInfo, levelInfo, levelDebug}[(i+1)%8]
				all = append(all, Entry{Time: lines[i].at.Format("2006-01-02T15:04:05.000000Z"), Level: level, Origin: "x", Text: lines[i].text})
			}
			return filterEntries(all, q)
		}
		write(1 + rnd.Intn(600))
		q := randomQuery(rnd)
		got, mark := allBack(t, read, q)
		sameEntries(t, fmt.Sprintf("seed %d back %+v", seed, q), got, want(0, q))
		had := len(lines)
		write(1 + rnd.Intn(300))
		q = randomQuery(rnd)
		q.After = mark
		got, _ = allForward(t, read, q)
		sameEntries(t, fmt.Sprintf("seed %d forward %+v", seed, q), got, want(had, q))

		// The journal has dropped the entry the position names, and a few more.
		oldest = min(had+3, len(lines))
		got, _ = allForward(t, read, q)
		sameEntries(t, fmt.Sprintf("seed %d after a gap %+v", seed, q), got, want(oldest-1, q))
	}
}

// What redgres.service writes is in a journal of its own. Another process writes
// it, so an entry can appear before one that a page would already have passed.
func TestTwoJournalsInOneView(t *testing.T) {
	t.Parallel()
	base := time.Now()
	now := base
	var lines []logLine
	oldest, namespace := 1, ""
	h := testHelper(func() time.Time { return now })
	answer := journalOutput(t, &lines, &oldest)
	h.start = func(ctx context.Context, merged bool, path string, args ...string) (command, error) {
		namespace = flagValue(args, "--namespace")
		return answer(ctx, merged, path, args...)
	}
	texts := func(source, after string) (string, string) {
		page, err := h.read(context.Background(), Query{Source: source, Limit: 50, After: after})
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, e := range page.Entries {
			out = append(out, e.Text)
		}
		return strings.Join(out, " "), page.Newest
	}
	at := func(ago time.Duration, text string) logLine { return logLine{at: base.Add(-ago), text: text} }
	for _, source := range []string{"redgres", "system"} {
		now = base
		lines = []logLine{at(time.Second, "a"), at(time.Millisecond, "c")}
		got, newest := texts(source, "")
		if again, place := texts(source, newest); got != "a" || again != "" || place != newest || namespace != "+redgres" {
			t.Fatalf("%s: first %q, then %q, namespace %q", source, got, again, namespace)
		}
		lines = []logLine{lines[0], at(2*time.Millisecond, "b"), lines[1]}
		now = base.Add(time.Second)
		if more, _ := texts(source, newest); more != "b c" {
			t.Fatalf("%s: later %q", source, more)
		}
	}
	// The web process must not be able to write into the list of sign-ins.
	now = base
	for _, source := range []string{"backup", "terminal", "tunnel", "certificates", "kernel", "sign-ins", "docker"} {
		if got, _ := texts(source, ""); got != "a b c" || namespace != "" {
			t.Errorf("%s: %q, namespace %q", source, got, namespace)
		}
	}
}

// Two journals can have entries in the same microsecond. No end of a page may
// lose or repeat one of them.
func TestEntriesOfOneMoment(t *testing.T) {
	t.Parallel()
	lines := []logLine{{logStart, "a", false}, {logStart.Add(time.Second), "b", true}, {logStart.Add(time.Second), "c", false},
		{logStart.Add(time.Second), "d", false}, {logStart.Add(time.Second), "e", true}, {logStart.Add(2 * time.Second), "f", false}}
	oldest := 1
	h := testHelper(later)
	h.start = journalOutput(t, &lines, &oldest)
	for limit := 1; limit <= len(lines); limit++ {
		var back, on string
		var first Page
		for before := ""; ; {
			page, err := h.read(context.Background(), Query{Source: "system", Limit: limit, Before: before})
			if err != nil {
				t.Fatal(err)
			}
			part := ""
			for _, e := range page.Entries {
				part += e.Text
			}
			back, first = part+back, page
			if before = page.Older; before == "" || len(back) > len(lines) {
				break
			}
		}
		for after := first.Entries[0].ID; len(on) <= len(lines); {
			page, err := h.read(context.Background(), Query{Source: "system", Limit: limit, After: after})
			if err != nil {
				t.Fatal(err)
			}
			for _, e := range page.Entries {
				on += e.Text
			}
			if after = page.Newest; len(page.Entries) == 0 {
				break
			}
		}
		if back != "abcdef" || on != "bcdef" {
			t.Errorf("pages of %d: back %q, on %q", limit, back, on)
		}
	}
}

func TestSearchCannotGuessSecrets(t *testing.T) {
	t.Parallel()
	lines := []logLine{{at: logStart, text: `[UFW BLOCK] password=hunter2secret from here`}}
	oldest := 1
	h := testHelper(later)
	h.start = journalOutput(t, &lines, &oldest)
	for search, want := range map[string]int{"hunter2": 0, "password=h": 0, "[hidden]": 1, "FROM here": 1} {
		page, err := h.read(context.Background(), Query{Source: "system", Limit: 5, Search: search})
		if err != nil || len(page.Entries) != want || page.Newest == "" {
			t.Errorf("%q: %+v %v", search, page, err)
		}
	}
}
