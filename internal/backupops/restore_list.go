package backupops

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"unicode"

	"github.com/SSujitX/redgres/internal/backupwork"
)

const (
	maxEntries = 2_000_000
	maxLine    = 1 << 20
)

// entry is one line of the table of contents of a dump, as pg_restore --list prints
// it. All of it is foreign text, also the kind. Nothing depends on it but what the
// owner reads: a wrong kind gives nobody a right.
type entry struct {
	id   int
	kind string
	rest string // schema or -, name, owner
}

// longKinds are the kinds of more than one word, longer ones first.
var longKinds = []string{
	"PUBLICATION TABLES IN SCHEMA", "TEXT SEARCH CONFIGURATION", "TEXT SEARCH DICTIONARY", "TEXT SEARCH TEMPLATE", "TEXT SEARCH PARSER",
	"MATERIALIZED VIEW DATA", "MATERIALIZED VIEW", "FOREIGN DATA WRAPPER", "FOREIGN TABLE", "DATABASE PROPERTIES", "PROCEDURAL LANGUAGE",
	"SUBSCRIPTION TABLE", "PUBLICATION TABLE", "OPERATOR FAMILY", "OPERATOR CLASS", "CHECK CONSTRAINT", "SEQUENCE OWNED BY", "FK CONSTRAINT",
	"STATISTICS DATA", "SECURITY LABEL", "EVENT TRIGGER", "ACCESS METHOD", "BLOB METADATA", "BLOB COMMENTS", "SEQUENCE SET", "USER MAPPING",
	"INDEX ATTACH", "TABLE ATTACH", "ROW SECURITY", "DEFAULT ACL", "SHELL TYPE", "TABLE DATA",
}

// maybeMissing are the kinds of which something can need more rights than a project
// has, while the rest of the database still works.
var maybeMissing = []string{
	"COMMENT", "SECURITY LABEL", "EVENT TRIGGER", "SUBSCRIPTION", "SUBSCRIPTION TABLE", "PUBLICATION", "PUBLICATION TABLE", "PUBLICATION TABLES IN SCHEMA",
	"FUNCTION", "PROCEDURE", "AGGREGATE", "CAST", "ACL", "DEFAULT ACL", "POLICY", "MATERIALIZED VIEW DATA", "STATISTICS DATA",
}

var entryLine = regexp.MustCompile(`^([0-9]{1,9}); [0-9]+ [0-9]+ (.+)$`)

func readList(r io.Reader) ([]entry, error) {
	var list []entry
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, maxLine)
	for lines.Scan() {
		m := entryLine.FindStringSubmatch(lines.Text())
		if m == nil {
			continue // a remark
		}
		id, _ := strconv.Atoi(m[1])
		kind, rest, _ := strings.Cut(m[2], " ")
		for _, long := range longKinds {
			if after, ok := strings.CutPrefix(m[2], long+" "); ok {
				kind, rest = long, after
				break
			}
		}
		if list = append(list, entry{id: id, kind: kind, rest: rest}); len(list) > maxEntries {
			return nil, failedf(backupwork.FailedRefused, "the dump lists more than %d things", maxEntries)
		}
	}
	if err := lines.Err(); err != nil {
		return nil, failedf(backupwork.FailedDamaged, "the list of the dump: %w", err)
	}
	// pg_restore takes an empty list for "nothing to do" and reports success.
	if len(list) == 0 {
		return nil, failedf(backupwork.FailedDamaged, "the dump lists nothing")
	}
	return list, nil
}

// extensionsIn are the names of the extensions in the dump.
func extensionsIn(list []entry) map[string]bool {
	names := map[string]bool{}
	for _, e := range list {
		if e.kind == "EXTENSION" {
			names[e.name()] = true
		}
	}
	return names
}

// name is what the owner reads of an entry: without the role that owned it, and with
// the schema when that is not public.
func (e entry) name() string {
	schema, tag, _ := strings.Cut(e.rest, " ")
	// Without an owner the line ends with a space.
	if i := strings.LastIndex(tag, " "); i > 0 {
		tag = tag[:i]
	}
	if schema != "-" && schema != "public" {
		tag += " in " + schema
	}
	return plain(tag)
}

// plain makes foreign text fit for a page and a log.
func plain(text string) string {
	runes := []rune(strings.Map(func(r rune) rune {
		if !unicode.IsPrint(r) {
			return ' '
		}
		return r
	}, strings.ToValidUTF8(text, "?")))
	return strings.TrimSpace(string(runes[:min(len(runes), 200)]))
}

// choose takes out what the rehearsal could not restore. schemas are those that the
// job made for an extension. owner is the project: the job sets its default rights
// itself, so they are not missing.
func choose(list []entry, refused map[int]bool, schemas map[string]bool, owner string) (use []int, left []backupwork.Left, err error) {
	known := 0
	var empty []string // publications that would stay without what they publish
	for _, e := range list {
		if !refused[e.id] {
			continue
		}
		known++
		switch {
		case e.kind == "EXTENSION":
			return nil, nil, noExtension(e.name(), errors.New("the dump needs it"))
		case e.kind == "SCHEMA" && schemas[e.name()]:
		case !slices.Contains(maybeMissing, e.kind):
			return nil, nil, &restoreError{code: backupwork.FailedRefused, detail: plain(e.kind + " " + e.name()), err: fmt.Errorf("a login without rights cannot restore %s %q", e.kind, e.name())}
		case e.kind == "PUBLICATION TABLES IN SCHEMA":
			name := e.name()
			empty = append(empty, name[:max(0, strings.LastIndex(name, " "))])
		}
	}
	if known < len(refused) {
		return nil, nil, failedf(backupwork.FailedRefused, "the rehearsal complained about something that is not in the list of the dump")
	}
	for _, e := range list {
		_, tag, _ := strings.Cut(e.rest, " ")
		if !refused[e.id] && !slices.ContainsFunc(empty, func(publication string) bool {
			return e.kind == "PUBLICATION" && e.name() == publication || e.kind == "PUBLICATION TABLE" && strings.HasPrefix(tag, publication+" ")
		}) {
			use = append(use, e.id)
			continue
		}
		there := e.kind == "SCHEMA" || e.kind == "COMMENT" && strings.HasPrefix(tag, "EXTENSION ") || e.kind == "DEFAULT ACL" && strings.HasSuffix(tag, " "+owner)
		if !there {
			left = append(left, backupwork.Left{Kind: e.kind, Name: e.name()})
		}
	}
	if len(use) == 0 {
		return nil, nil, failedf(backupwork.FailedRefused, "nothing of the dump can be restored")
	}
	return use, left, nil
}

func noExtension(name string, err error) error {
	return &restoreError{code: backupwork.FailedExtension, detail: plain(name), err: fmt.Errorf("extension %q: %w", name, err)}
}

// listFile is what pg_restore --use-list reads: the numbers, in the order of the dump.
func listFile(use []int) []byte {
	var out bytes.Buffer
	for _, id := range use {
		fmt.Fprintf(&out, "%d;\n", id)
	}
	return out.Bytes()
}

// refusals reads what pg_restore --verbose says and keeps the numbers of the entries
// after which an error came. Code in the dump can write the same line. Then something
// is left out and named, or the dump is refused.
type refusals struct {
	tailBuffer
	line []byte
	ids  map[int]bool
}

const refusedLine = "pg_restore: from TOC entry "

func (r *refusals) Write(p []byte) (int, error) {
	_, _ = r.tailBuffer.Write(p)
	for rest := p; len(rest) > 0; {
		part, after, whole := bytes.Cut(rest, []byte("\n"))
		r.line = append(r.line, part[:min(len(part), max(0, 100-len(r.line)))]...)
		if rest = after; !whole {
			break
		}
		if number, ok := strings.CutPrefix(string(r.line), refusedLine); ok {
			number, _, _ = strings.Cut(number, ";")
			if id, err := strconv.Atoi(number); err == nil && len(r.ids) <= maxEntries {
				if r.ids == nil {
					r.ids = map[int]bool{}
				}
				r.ids[id] = true
			}
		}
		r.line = r.line[:0]
	}
	return len(p), nil
}
