package hostlogs

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"
)

const docker = "/usr/bin/docker"

var errNoContainer = errors.New("container does not exist")

type containerLine struct {
	at    int64 // nanoseconds
	order int   // among the lines with the same time
	text  string
}

// containerPosition is a place between two lines: after the first n lines that
// have the time at.
type containerPosition struct {
	at int64
	n  int
}

func (p containerPosition) String() string {
	return "c" + strconv.FormatInt(p.at, 16) + "." + strconv.FormatInt(int64(p.n), 16)
}

func parseContainerPosition(s string) (containerPosition, bool) {
	rest, ok := strings.CutPrefix(s, "c")
	at, n, both := strings.Cut(rest, ".")
	if !ok || !both || !isHex(at) || !isHex(n) {
		return containerPosition{}, false
	}
	nanos, err1 := strconv.ParseInt(at, 16, 64)
	count, err2 := strconv.ParseInt(n, 16, 32)
	return containerPosition{at: nanos, n: int(count)}, err1 == nil && err2 == nil
}

// dockerTime is a time as docker accepts it, exact to the nanosecond.
func dockerTime(nanos int64) string {
	return fmt.Sprintf("%d.%09d", nanos/int64(time.Second), nanos%int64(time.Second))
}

// containerLines runs docker logs. It keeps the first lines when forward is set
// and the last ones otherwise; all is false when that left something out.
func (h *Helper) containerLines(ctx context.Context, name string, forward bool, args ...string) (kept []containerLine, all bool, err error) {
	cmd, err := h.start(ctx, true, docker, append(append([]string{"logs", "--timestamps"}, args...), name)...)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, false, errNoContainer // no Docker, no containers
	}
	if err != nil {
		return nil, false, err
	}
	lines := bufio.NewReaderSize(cmd, 64<<10)
	size, all, note := 0, true, tailBuffer{}
	for {
		line, n, err := readLine(lines, maxJournalLine)
		if err != nil {
			failed := cmd.finish()
			switch {
			case ctx.Err() != nil:
				return nil, false, errBudget
			case failed != nil && strings.Contains(string(note.data), "No such container"):
				return nil, false, errNoContainer
			case failed != nil:
				return nil, false, fmt.Errorf("%w %s", failed, note.line())
			case !errors.Is(err, io.EOF):
				return nil, false, err
			}
			return kept, all, nil
		}
		stamp, text, _ := strings.Cut(string(line), " ")
		at, err := time.Parse(time.RFC3339Nano, stamp)
		if err != nil {
			// Not from the container: docker itself says something.
			_, _ = note.Write(append(line, '\n'))
			continue
		}
		if len(text) > maxRecord {
			text = text[:maxRecord]
		}
		if forward && (len(kept) == maxLines || size+n > maxBytes) {
			_ = cmd.finish()
			return kept, false, nil
		}
		kept, size = append(kept, containerLine{at: at.UnixNano(), text: text}), size+n
		drop := 0
		for !forward && (len(kept)-drop > maxLines || size > maxBytes && len(kept)-drop > 1) {
			size -= len(kept[drop].text) + len(stamp) + 2
			drop++
		}
		if drop > 0 {
			kept, all = kept[drop:], false
		}
	}
}

// order sorts lines by time. The two streams of a container can be stored
// slightly out of order; lines with the same time stay as they are.
func order(lines []containerLine) {
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].at < lines[j].at })
	for i := range lines {
		lines[i].order = 0
		if i > 0 && lines[i].at == lines[i-1].at {
			lines[i].order = lines[i-1].order + 1
		}
	}
}

type containerStream struct {
	h       *Helper
	src     *source
	lines   []containerLine
	forward bool
	i       int // the next line; going back counted from the end
	all     bool

	// going back
	until containerPosition
	tails []int
	count int // lines of the last look
}

func (h *Helper) container(ctx context.Context, src *source, start containerPosition, forward bool) (stream, error) {
	s := &containerStream{h: h, src: src, forward: forward, until: start, tails: []int{1000, 16_000, 128_000, 0}, count: -1}
	settled := h.now().Add(-settle).UnixNano()
	if !forward {
		if start.at == 0 {
			s.until = containerPosition{at: settled, n: math.MaxInt32}
		}
		return s, s.look(ctx)
	}
	lines, all, err := h.containerLines(ctx, src.container, true, "--since", dockerTime(start.at))
	if err != nil {
		return nil, err
	}
	order(lines)
	if !all { // the first line left out may belong before the last ones kept
		for end := len(lines); end > 0; end-- {
			if lines[end-1].at < lines[len(lines)-1].at-int64(settle) {
				lines = lines[:end]
				break
			}
		}
	}
	for len(lines) > 0 && lines[len(lines)-1].at > settled {
		lines = lines[:len(lines)-1]
	}
	for len(lines) > 0 && (lines[0].at < start.at || lines[0].at == start.at && lines[0].order < start.n) {
		lines = lines[1:]
	}
	s.lines, s.all = lines, all
	return s, nil
}

// look asks for more of the end of the log. Docker applies --tail before
// --until, so the older the lines, the longer the tail must be.
func (s *containerStream) look(ctx context.Context) error {
	for len(s.tails) > 0 {
		tail := s.tails[0]
		s.tails = s.tails[1:]
		// A second later than needed: docker stops at the first line that is too
		// new, and lines can be slightly out of order.
		args := []string{"--until", dockerTime(s.until.at + int64(time.Second))}
		if tail > 0 {
			args = append(args, "--tail", strconv.Itoa(tail))
		}
		lines, all, err := s.h.containerLines(ctx, s.src.container, false, args...)
		if err != nil {
			return err
		}
		order(lines)
		found := len(lines)
		for len(lines) > 0 {
			if last := lines[len(lines)-1]; last.at < s.until.at || last.at == s.until.at && last.order < s.until.n {
				break
			}
			lines = lines[:len(lines)-1]
		}
		// The same lines as with a shorter tail: there is nothing before them.
		start := all && (tail == 0 || found > 0 && found == s.count)
		s.count = found
		if start || !all {
			s.tails = nil
		}
		s.all = start
		if !start { // lines with the time of the first one may be missing
			first := 0
			for first < len(lines) && lines[first].at == lines[0].at {
				first++
			}
			lines = lines[first:]
		}
		s.lines = lines
		if len(lines) > s.i {
			return nil
		}
	}
	return nil
}

func (s *containerStream) next(ctx context.Context) (record, error) {
	if ctx.Err() != nil {
		return record{}, errBudget
	}
	if s.i >= len(s.lines) && !s.forward && len(s.tails) > 0 {
		if err := s.look(ctx); err != nil {
			return record{}, err
		}
	}
	if s.i >= len(s.lines) {
		if s.all {
			return record{}, io.EOF
		}
		return record{}, errBudget
	}
	line := s.lines[s.i]
	if !s.forward {
		line = s.lines[len(s.lines)-1-s.i]
	}
	s.i++
	p := s.src.format.parse(clean(strings.TrimRight(line.text, "\r")))
	after := containerPosition{at: line.at, n: line.order + 1}.String()
	return record{id: after, time: time.Unix(0, line.at), level: p.level, origin: p.origin, text: p.text, skip: strings.TrimSpace(p.text) == "",
		before: containerPosition{at: line.at, n: line.order}.String(), after: after}, nil
}

func (s *containerStream) close() {}
