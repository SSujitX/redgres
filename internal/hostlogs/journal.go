package hostlogs

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/logtidy"
)

const journalctl = "/usr/bin/journalctl"

// maxJournalLine is one entry as JSON. A longer one is left out: its position
// may stand anywhere in it.
const maxJournalLine = 8 << 20

// ownUnit is the unit of this helper. The console asks every two seconds, and
// what the system says about starting it must not fill the log being watched.
// The unit keeps such messages out of the journal; this covers those that the
// kernel writes on servers with auditing.
const ownUnit = "redgres-logs@"

type journalStream struct {
	src     *source
	cmd     command
	lines   *bufio.Reader
	skip    string // the entry the position names, which was already shown
	found   bool   // that entry has come
	forward bool
	now     func() time.Time
	read    int
	closed  bool
}

func (h *Helper) journal(ctx context.Context, src *source, cursor string, forward bool) (stream, error) {
	// Without --all long messages would come as null.
	args := []string{"--quiet", "--no-pager", "--all", "--output=json",
		"--output-fields=MESSAGE,PRIORITY,SYSLOG_IDENTIFIER,_COMM,_SYSTEMD_UNIT,_TRANSPORT"}
	if !forward {
		args = append(args, "--reverse")
	}
	if cursor != "" {
		// Not --after-cursor: before systemd 256 it also skips an entry when the
		// one the cursor names is gone.
		args = append(args, "--cursor="+cursor)
	}
	if src.ownJournal {
		args = append(args, "--namespace=+"+logtidy.Namespace)
	}
	for _, unit := range h.units(src) {
		args = append(args, "--unit="+unit)
	}
	cmd, err := h.start(ctx, false, journalctl, append(args, src.match...)...)
	if err != nil {
		return nil, err
	}
	return &journalStream{src: src, cmd: cmd, lines: bufio.NewReaderSize(cmd, 64<<10), skip: cursor, forward: forward, now: h.now}, nil
}

func (s *journalStream) next(ctx context.Context) (record, error) {
	for {
		if ctx.Err() != nil || s.read > maxBytes {
			return record{}, errBudget
		}
		line, size, err := readLine(s.lines, maxJournalLine)
		s.read += size
		if err != nil {
			if ctx.Err() != nil {
				return record{}, errBudget
			}
			s.closed = true
			if failed := s.cmd.finish(); failed != nil {
				return record{}, failed
			}
			if !errors.Is(err, io.EOF) {
				return record{}, err
			}
			return record{}, io.EOF
		}
		r, cursor, ok := parseJournal(line)
		if !ok || (s.skip != "" && (cursor == s.skip || !s.found && sameMoment(cursor, s.skip))) {
			s.found = s.found || cursor == s.skip
			continue
		}
		// Every journal has a process of its own that writes it. One can still
		// write an entry that belongs before one of the other, and a page that is
		// past that one would never show it.
		if age := s.now().Sub(r.time); s.src.ownJournal && age > -time.Second && age < settle {
			if s.forward {
				return record{}, io.EOF
			}
			continue
		}
		if s.src.only != nil && !s.src.only(r.text) {
			r.skip = true
		}
		return r, nil
	}
}

// sameMoment reports that two journals have these entries in the same
// microsecond. journalctl looks for the place in the other journal by time
// alone, so what comes before the entry itself was shown with it.
func sameMoment(a, b string) bool {
	x, y := strings.Split(a, ";"), strings.Split(b, ";")
	return len(x) == len(cursorFields) && len(y) == len(cursorFields) && x[0] != y[0] && x[2] == y[2] && x[3] == y[3]
}

func (s *journalStream) close() {
	if !s.closed {
		s.closed = true
		_ = s.cmd.finish()
	}
}

// readLine returns the next line without its end, or nil for one that is longer
// than limit. size is what was read for it.
func readLine(r *bufio.Reader, limit int) (line []byte, size int, err error) {
	for {
		part, err := r.ReadSlice('\n')
		size += len(part)
		if size <= limit {
			line = append(line, part...)
		} else {
			line = nil
		}
		switch {
		case err == nil:
			if size > limit {
				return nil, size, nil
			}
			return line[:len(line)-1], size, nil
		case errors.Is(err, io.EOF) && len(line) > 0:
			return line, size, nil
		case !errors.Is(err, bufio.ErrBufferFull):
			return nil, size, err
		}
	}
}

type journalEntry struct {
	Cursor     string          `json:"__CURSOR"`
	Realtime   string          `json:"__REALTIME_TIMESTAMP"`
	Message    json.RawMessage `json:"MESSAGE"`
	Priority   json.RawMessage `json:"PRIORITY"`
	Identifier json.RawMessage `json:"SYSLOG_IDENTIFIER"`
	Command    json.RawMessage `json:"_COMM"`
	Unit       json.RawMessage `json:"_SYSTEMD_UNIT"`
	Transport  json.RawMessage `json:"_TRANSPORT"`
}

func parseJournal(line []byte) (record, string, bool) {
	var e journalEntry
	if json.Unmarshal(line, &e) != nil {
		return record{}, "", false
	}
	position, ok := encodeCursor(e.Cursor)
	micros, err := strconv.ParseInt(e.Realtime, 10, 64)
	if !ok || err != nil {
		return record{}, "", false
	}
	message := journalText(e.Message)
	unit, transport := journalText(e.Unit), journalText(e.Transport)
	r := record{id: position, time: time.UnixMicro(micros), before: position, after: position,
		lines: 1 + strings.Count(message, "\n"), level: levelInfo}
	if len(message) > maxRecord {
		message, _ = cutText(message, maxRecord)
	}
	r.text = clean(strings.TrimRight(message, "\n"))
	r.skip = r.text == "" || (transport == "audit" || transport == "kernel") && strings.Contains(r.text, "unit="+ownUnit)

	switch journalText(e.Priority) {
	case "0", "1", "2", "3":
		r.level = levelError
	case "4":
		r.level = levelWarning
	case "7":
		r.level = levelDebug
	}
	short := strings.TrimSuffix(unit, ".service")
	r.origin = clean(journalText(e.Identifier))
	if r.origin == "" {
		r.origin = clean(journalText(e.Command))
	}
	if r.origin == "" && transport == "kernel" {
		r.origin = transport
	}
	// Redgres is started through env, which then stands as the name.
	if short != "" && (r.origin == "" || r.origin == "env") {
		r.origin = clean(short)
	}
	if p, ok := parseUnit(unit, r.text); ok {
		r.level, r.text = p.level, p.text
	}
	return r, e.Cursor, true
}

// journalText reads a field: a string, an array of bytes when it is not UTF-8,
// or an array of those when the entry holds the field several times.
func journalText(raw json.RawMessage) string {
	if len(raw) == 0 {
		return ""
	}
	if raw[0] == '"' {
		var s string
		_ = json.Unmarshal(raw, &s)
		return s
	}
	if raw[0] != '[' {
		return ""
	}
	var bytes []byte
	if json.Unmarshal(raw, &bytes) == nil {
		return string(bytes)
	}
	var several []json.RawMessage
	if json.Unmarshal(raw, &several) != nil || len(several) == 0 {
		return ""
	}
	return journalText(several[0])
}

// A cursor looks like s=…;i=…;b=…;m=…;t=…;x=…, all hexadecimal.
var cursorFields = []string{"s=", "i=", "b=", "m=", "t=", "x="}

func encodeCursor(cursor string) (string, bool) {
	parts := strings.Split(cursor, ";")
	if len(parts) != len(cursorFields) {
		return "", false
	}
	for i, part := range parts {
		value, ok := strings.CutPrefix(part, cursorFields[i])
		if !ok || !isHex(value) {
			return "", false
		}
		parts[i] = value
	}
	return "j" + strings.Join(parts, "."), true
}

func decodeCursor(position string) (string, bool) {
	rest, ok := strings.CutPrefix(position, "j")
	parts := strings.Split(rest, ".")
	if !ok || len(parts) != len(cursorFields) {
		return "", false
	}
	for i, part := range parts {
		if !isHex(part) {
			return "", false
		}
		parts[i] = cursorFields[i] + part
	}
	return strings.Join(parts, ";"), true
}

func isHex(s string) bool {
	if s == "" || len(s) > 32 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if c := s[i]; (c < '0' || c > '9') && (c < 'a' || c > 'f') {
			return false
		}
	}
	return true
}
