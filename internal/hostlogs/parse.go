package hostlogs

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// format reads the records of one program.
type format struct {
	// continues reports that a line belongs to the record before it.
	continues func(line []byte) bool
	parse     func(text string) parsed
}

type parsed struct {
	// time is zero when the text does not name one.
	time   time.Time
	level  string
	origin string
	text   string
	// follows marks a record that takes its level from the one before it, like
	// the DETAIL of an ERROR.
	follows bool
}

var (
	postgresFormat  = format{continues: func(line []byte) bool { return len(line) > 0 && line[0] == '\t' }, parse: parsePostgres}
	pgbouncerFormat = format{parse: parsePgBouncer}
	dpkgFormat      = format{parse: parseDpkg}
	// What a script of a package printed can take several lines.
	dnfFormat   = format{continues: func(line []byte) bool { return len(line) > 0 && line[0] != '2' }, parse: parseDnf}
	redisFormat = format{parse: parseRedis}
	toolFormat  = format{parse: parseTool}
)

// clean makes text from a log harmless to show: valid UTF-8, no terminal
// sequences, no control characters except line ends and tabs, and nothing that
// changes the direction of the text.
func clean(raw string) string {
	if !strings.ContainsFunc(raw, unwanted) {
		return raw
	}
	text := strings.ReplaceAll(strings.ToValidUTF8(raw, "\uFFFD"), "\r\n", "\n")
	if strings.ContainsRune(text, '\x1b') {
		text = terminalSequence.ReplaceAllString(text, "")
	}
	var b strings.Builder
	b.Grow(len(text))
	replaced := false
	for _, r := range text {
		if !unwanted(r) {
			b.WriteRune(r)
			replaced = false
		} else if !replaced { // a hole in a file is one mark, not thousands
			b.WriteRune('\uFFFD')
			replaced = true
		}
	}
	return b.String()
}

func unwanted(r rune) bool {
	switch {
	case r == '\n' || r == '\t':
		return false
	case r < 0x20, r >= 0x7f && r < 0xa0, r == utf8.RuneError:
		return true
	case r >= 0x202a && r <= 0x202e, r >= 0x2066 && r <= 0x2069, r == 0x200e, r == 0x200f, r == 0x2028, r == 0x2029:
		return true
	}
	return false
}

var terminalSequence = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)?|[@-Z\\^_])`)

func cutText(text string, limit int) (string, bool) {
	if len(text) <= limit {
		return text, false
	}
	for limit > 0 && !utf8.RuneStart(text[limit]) {
		limit--
	}
	return text[:limit], true
}

// localTime reads the time of a server that logs in its own time zone. Programs
// name the zone only by its abbreviation, which decides between the two
// meanings of an hour that a clock change repeats.
func localTime(stamp, zone string) time.Time {
	t, err := time.ParseInLocation("2006-01-02 15:04:05", stamp, time.Local)
	if err != nil {
		return time.Time{}
	}
	switch zone {
	case "":
		return t
	case "UTC", "GMT":
		t, _ = time.ParseInLocation("2006-01-02 15:04:05", stamp, time.UTC)
		return t
	}
	if zone[0] == '+' || zone[0] == '-' {
		for _, layout := range []string{"-07", "-0700", "-07:00"} {
			if exact, err := time.Parse("2006-01-02 15:04:05"+layout, stamp+zone); err == nil {
				return exact
			}
		}
	}
	if name, _ := t.Zone(); name != zone {
		for _, shift := range []time.Duration{-time.Hour, time.Hour} {
			other := t.Add(shift)
			if name, _ := other.Zone(); name == zone && other.Format("15:04:05") == t.Format("15:04:05") {
				return other
			}
		}
	}
	return t
}

const stamp = `(\d{4}-\d\d-\d\d \d\d:\d\d:\d\d(?:\.\d{1,9})?)`

var (
	postgresHead = regexp.MustCompile(`(?s)^` + stamp + ` ([A-Za-z]{1,6}|[+-][\d:]{2,6})(?: \[\d+\])? ?(.*)$`)
	// The name of a role or database can hold anything, so the severity is what
	// ends the prefix.
	postgresRest = regexp.MustCompile(`(?s)^(?:([^\n]{0,200}?@[^\n]{0,200}?) |[^\n]{0,200}? |)(DEBUG[1-5]?|INFO|NOTICE|LOG|WARNING|ERROR|FATAL|PANIC|DETAIL|HINT|QUERY|CONTEXT|LOCATION|BACKTRACE|STATEMENT):  (.*)$`)

	pgbouncerHead = regexp.MustCompile(`(?s)^` + stamp + ` ([A-Za-z]{1,6}|[+-][\d:]{2,6}) \[\d+\] ([A-Z]+) (.*)$`)
	pgbouncerPeer = regexp.MustCompile(`^[CS]-0x[0-9a-f]+: ([^\n]{0,130}?)/([^\n]{0,130}?)@`)

	dpkgHead = regexp.MustCompile(`(?s)^` + stamp + ` (.*)$`)
	dnfHead  = regexp.MustCompile(`(?s)^(\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d[+-]\d{4}) ([A-Z]{1,12}) (.*)$`)

	redisHead   = regexp.MustCompile(`(?s)^\d+:([XCSM]) \d{1,2} [A-Z][a-z]{2} \d{4} \d\d:\d\d:\d\d\.\d{3} ([.\-*#]) (.*)$`)
	redisModule = regexp.MustCompile(`(?s)^<([A-Za-z0-9_.-]{1,40})> (.*)$`)
)

func parsePostgres(text string) parsed {
	head := postgresHead.FindStringSubmatch(text)
	if head == nil {
		return parsed{level: levelInfo, text: text}
	}
	p := parsed{time: localTime(head[1], head[2]), level: levelInfo, text: strings.ReplaceAll(head[3], "\n\t", "\n")}
	rest := postgresRest.FindStringSubmatch(p.text)
	if rest == nil {
		return p
	}
	p.origin, p.text = rest[1], rest[3]
	switch severity := rest[2]; severity {
	case "PANIC", "FATAL":
		p.level, p.text = levelError, severity+": "+rest[3]
	case "ERROR":
		p.level = levelError
	case "WARNING":
		p.level = levelWarning
	case "DETAIL", "HINT", "QUERY", "CONTEXT", "LOCATION", "BACKTRACE", "STATEMENT":
		p.follows, p.text = true, severity+": "+rest[3]
	default:
		if strings.HasPrefix(severity, "DEBUG") {
			p.level = levelDebug
		}
	}
	return p
}

func parsePgBouncer(text string) parsed {
	head := pgbouncerHead.FindStringSubmatch(text)
	if head == nil {
		return parsed{level: levelInfo, text: text}
	}
	p := parsed{time: localTime(head[1], head[2]), level: levelInfo, text: head[4]}
	switch head[3] {
	case "FATAL", "ERROR":
		p.level = levelError
	case "WARNING":
		p.level = levelWarning
	case "DEBUG", "NOISE":
		p.level = levelDebug
	}
	if peer := pgbouncerPeer.FindStringSubmatch(p.text); peer != nil && peer[1] != "(nodb)" && peer[2] != "(nouser)" {
		p.origin = peer[2] + "@" + peer[1]
	}
	return p
}

func parseDpkg(text string) parsed {
	head := dpkgHead.FindStringSubmatch(text)
	if head == nil {
		return parsed{level: levelInfo, origin: "dpkg", text: text}
	}
	return parsed{time: localTime(head[1], ""), level: levelInfo, origin: "dpkg", text: head[2]}
}

func parseDnf(text string) parsed {
	head := dnfHead.FindStringSubmatch(text)
	if head == nil {
		return parsed{level: levelInfo, origin: "dnf", text: text}
	}
	p := parsed{level: levelInfo, origin: "dnf", text: strings.TrimRight(head[3], "\n")}
	p.time, _ = time.Parse("2006-01-02T15:04:05-0700", head[1])
	switch head[2] {
	case "CRITICAL", "ERROR":
		p.level = levelError
	case "WARNING":
		p.level = levelWarning
	case "INFO": // every start of dnf, also when it changes nothing
		if strings.HasPrefix(p.text, "--- logging initialized") {
			p.level = levelDebug
		}
	}
	return p
}

func parseRedis(text string) parsed {
	head := redisHead.FindStringSubmatch(text)
	if head == nil {
		return parsed{level: levelInfo, origin: "redis", text: text}
	}
	p := parsed{level: levelInfo, origin: "redis", text: head[3]}
	switch head[1] {
	case "C":
		p.origin = "child"
	case "S":
		p.origin = "replica"
	case "X":
		p.origin = "sentinel"
	}
	switch head[2] {
	case "#":
		p.level = levelWarning
	case ".", "-":
		p.level = levelDebug
	}
	if module := redisModule.FindStringSubmatch(p.text); module != nil {
		p.origin, p.text = module[1], module[2]
	}
	return p
}

var (
	// [2026-12-23 10:00:00 +0000] [1] [INFO] Listening at: http://[::]:80
	gunicornHead = regexp.MustCompile(`(?s)^\[\d{4}-\d\d-\d\d \d\d:\d\d:\d\d [+-]\d{4}\] \[\d+\] \[([A-Z]+)\] (.*)$`)
	// 2026-12-23 10:00:00,123: ERROR	pgadmin:	message
	pgadminHead = regexp.MustCompile(`(?s)^\d{4}-\d\d-\d\d \d\d:\d\d:\d\d,\d{3}: ([A-Z]+)\s+([\w.]+):\s+(.*)$`)
	// ::ffff:172.18.0.1 - - [23/Dec/2026:10:00:00 +0000] "GET / HTTP/1.1" 200 …
	accessLine  = regexp.MustCompile(`^\S+ \S+ [^\n\[]{0,100}\[\d\d/[A-Z][a-z]{2}/\d{4}:[\d:]+ [+-]\d{4}\] "[^\n]*?" (\d{3}) `)
	anywhereBad = regexp.MustCompile(`^[^\n]{0,60}?\b(ERROR|error|FATAL|fatal|WARN|warn|WARNING|warning|DEBUG|debug|VERBOSE|verbose)\b`)
)

// parseTool reads pgAdmin and Redis Insight, which mix several formats.
func parseTool(text string) parsed {
	if p, ok := parseJSONLine(text); ok {
		return p
	}
	if head := gunicornHead.FindStringSubmatch(text); head != nil {
		return parsed{level: levelOf(head[1]), origin: "gunicorn", text: head[2]}
	}
	if head := pgadminHead.FindStringSubmatch(text); head != nil {
		return parsed{level: levelOf(head[1]), origin: head[2], text: head[3]}
	}
	if line := accessLine.FindStringSubmatch(text); line != nil {
		p := parsed{level: levelInfo, origin: "access", text: text}
		if line[1][0] == '5' {
			p.level = levelError
		}
		return p
	}
	p := parsed{level: levelInfo, text: text}
	if word := anywhereBad.FindStringSubmatch(text); word != nil {
		p.level = levelOf(word[1])
	}
	return p
}

func levelOf(word string) string {
	switch strings.ToLower(word) {
	case "error", "err", "fatal", "panic", "critical", "crit", "alert", "emerg", "ftl", "dpanic":
		return levelError
	case "warn", "warning", "wrn":
		return levelWarning
	case "debug", "dbg", "trace", "trc", "verbose", "silly":
		return levelDebug
	}
	return levelInfo
}

// parseJSONLine reads one JSON object in the way log/slog and most others write
// it. The attributes keep their order, which a map would lose.
func parseJSONLine(text string) (parsed, bool) {
	if !strings.HasPrefix(text, "{") {
		return parsed{}, false
	}
	dec := json.NewDecoder(strings.NewReader(text))
	dec.UseNumber()
	if _, err := dec.Token(); err != nil {
		return parsed{}, false
	}
	p := parsed{level: levelInfo}
	message, attributes := "", ""
	hasMessage := false
	for dec.More() {
		token, err := dec.Token()
		key, ok := token.(string)
		if err != nil || !ok {
			return parsed{}, false
		}
		var raw json.RawMessage
		if err := dec.Decode(&raw); err != nil {
			return parsed{}, false
		}
		value := string(raw)
		var s string
		if json.Unmarshal(raw, &s) == nil && raw[0] == '"' {
			value = s
		}
		switch key {
		case "time", "timestamp", "ts":
			continue
		case "level":
			p.level = levelOf(value)
			continue
		case "msg", "message":
			if !hasMessage {
				message, hasMessage = value, true
				continue
			}
		}
		if raw[0] == '"' && (value == "" || strings.ContainsAny(value, " \t\n\"'=")) {
			value = strconv.Quote(value)
		}
		attributes += " " + key + "=" + value
	}
	if token, err := dec.Token(); err != nil || token != json.Delim('}') || dec.More() || !hasMessage {
		return parsed{}, false
	}
	p.text = clean(message + attributes)
	return p, true
}

var (
	cloudflaredHead = regexp.MustCompile(`(?s)^\d{4}-\d\d-\d\dT[\d:.]+Z ([A-Z]{3}) (.*)$`)
	logfmtHead      = regexp.MustCompile(`(?s)^time="?[\dT:.+Z-]+"? level=([a-z]+) msg=("(?:[^"\\]|\\.)*"|\S*)(.*)$`)
)

// parseUnit reads what a unit wrote to the journal. It reports false when the
// text is in no format it knows, so that the priority of the journal counts.
func parseUnit(unit, text string) (parsed, bool) {
	switch unit {
	case "cloudflared-redgres.service":
		if head := cloudflaredHead.FindStringSubmatch(text); head != nil {
			return parsed{level: levelOf(head[1]), text: head[2]}, true
		}
	case "docker.service", "containerd.service":
		if head := logfmtHead.FindStringSubmatch(text); head != nil {
			message := head[2]
			if plain, err := strconv.Unquote(message); err == nil {
				message = clean(plain)
			}
			return parsed{level: levelOf(head[1]), text: message + head[3]}, true
		}
	default:
		if strings.HasPrefix(unit, "redgres") || strings.HasPrefix(unit, "cloudflared") {
			return parseJSONLine(text)
		}
	}
	return parsed{}, false
}
