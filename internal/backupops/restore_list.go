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
	tablesOfSchema, "TEXT SEARCH CONFIGURATION", "TEXT SEARCH DICTIONARY", "TEXT SEARCH TEMPLATE", "TEXT SEARCH PARSER",
	"MATERIALIZED VIEW DATA", "MATERIALIZED VIEW", "FOREIGN DATA WRAPPER", "FOREIGN TABLE", "DATABASE PROPERTIES", "PROCEDURAL LANGUAGE",
	"SUBSCRIPTION TABLE", "PUBLICATION TABLE", "OPERATOR FAMILY", "OPERATOR CLASS", "CHECK CONSTRAINT", "SEQUENCE OWNED BY", "FK CONSTRAINT",
	"EXTENDED STATISTICS DATA", "STATISTICS DATA", "SECURITY LABEL", "EVENT TRIGGER", "ACCESS METHOD", "BLOB METADATA", "BLOB COMMENTS", "SEQUENCE SET", "USER MAPPING",
	"INDEX ATTACH", "TABLE ATTACH", "ROW SECURITY", "DEFAULT ACL", "SHELL TYPE", "TABLE DATA",
}

// maybeMissing are the kinds of which something can need more rights than a project
// has, while the rest of the database still works.
var maybeMissing = []string{
	"COMMENT", "SECURITY LABEL", "EVENT TRIGGER", "SUBSCRIPTION", "SUBSCRIPTION TABLE", "PUBLICATION", "PUBLICATION TABLE", tablesOfSchema,
	"FUNCTION", "PROCEDURE", "AGGREGATE", "CAST", "ACL", "DEFAULT ACL", "POLICY", "MATERIALIZED VIEW DATA", "STATISTICS DATA", "EXTENDED STATISTICS DATA",
}

// tablesOfSchema is an entry whose tag names the publication and then the schema.
const tablesOfSchema = "PUBLICATION TABLES IN SCHEMA"

var entryLine = regexp.MustCompile(`^([0-9]{1,9}); [0-9]+ [0-9]+ (.+)$`)

// madeBy begins the remark with the version of the server that a dump comes from.
const madeBy = ";     Dumped from database version: "

// readList also returns that version, or nothing when the dump does not say it.
func readList(r io.Reader) (list []entry, from string, err error) {
	lines := bufio.NewScanner(r)
	lines.Buffer(nil, maxLine)
	for lines.Scan() {
		m := entryLine.FindStringSubmatch(lines.Text())
		if m == nil { // a remark
			if version, ok := strings.CutPrefix(lines.Text(), madeBy); ok && from == "" {
				from, _, _ = strings.Cut(version, " ") // without the name of its package
			}
			continue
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
			return nil, "", failedf(backupwork.FailedRefused, "the dump lists more than %d things", maxEntries)
		}
	}
	if err := lines.Err(); err != nil {
		return nil, "", failedf(backupwork.FailedDamaged, "the list of the dump: %w", err)
	}
	return list, from, nil // empty for a database without anything in it
}

// lacking refuses a dump with extensions that cannot be made here: their files are missing,
// or only a superuser can make them and nobody said yes. Without this look each would end
// the restore alone, one after the other. here says of each extension of this server
// whether only a superuser can make it.
func lacking(list []entry, here map[string]bool, approved []backupwork.Extension) error {
	known := map[string]bool{}
	for name, super := range here {
		known[plain(name)] = super
	}
	var missing, refused []string
	for _, e := range list {
		if e.kind != "EXTENSION" {
			continue
		}
		name := e.name()
		super, there := known[name]
		switch {
		case !there:
			missing = append(missing, name)
		case super && !slices.ContainsFunc(approved, func(x backupwork.Extension) bool { return plain(x.Name) == name }):
			refused = append(refused, name)
		}
	}
	switch {
	case len(missing) > 0 && len(refused) > 0:
		return noExtensions(append(missing, refused...), fmt.Errorf("the first %d are %w, and only a superuser can make the others", len(missing), errNotInstalled))
	case len(missing) > 0:
		return noExtensions(missing, errNotInstalled)
	case len(refused) > 0:
		return noExtensions(refused, errNotAllowed)
	}
	return nil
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
	if schema != "-" && schema != "public" && e.kind != tablesOfSchema {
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
	var empty []string   // publications that would stay without what they publish
	var missing []string // extensions
	for _, e := range list {
		if !refused[e.id] {
			continue
		}
		known++
		switch {
		case e.kind == "EXTENSION":
			missing = append(missing, e.name())
		case len(missing) > 0: // it may only need one of them
		case e.kind == "SCHEMA" && schemas[e.name()]:
		case !slices.Contains(maybeMissing, e.kind):
			return nil, nil, &restoreError{code: backupwork.FailedRefused, detail: plain(e.kind + " " + e.name()), err: fmt.Errorf("a login without rights cannot restore %s %q", e.kind, e.name())}
		case e.kind == tablesOfSchema:
			schema, tag, _ := strings.Cut(e.rest, " ")
			if end := strings.LastIndex(tag, " "+schema+" "); end > 0 {
				empty = append(empty, tag[:end])
			}
		}
	}
	if len(missing) > 0 {
		return nil, nil, noExtensions(missing, errors.New("the dump needs it"))
	}
	if known < len(refused) {
		return nil, nil, failedf(backupwork.FailedRefused, "the rehearsal complained about something that is not in the list of the dump")
	}
	for _, e := range list {
		_, tag, _ := strings.Cut(e.rest, " ")
		if !refused[e.id] && !slices.ContainsFunc(empty, func(publication string) bool {
			return e.kind == "PUBLICATION" && e.name() == plain(publication) || e.kind == "PUBLICATION TABLE" && strings.HasPrefix(tag, publication+" ")
		}) {
			use = append(use, e.id)
			continue
		}
		there := e.kind == "SCHEMA" || e.kind == "COMMENT" && strings.HasPrefix(tag, "EXTENSION ") || e.kind == "DEFAULT ACL" && strings.HasSuffix(tag, " "+owner)
		if !there {
			left = append(left, backupwork.Left{Kind: e.kind, Name: e.name()})
		}
	}
	return use, left, nil
}

// rowsOf finds the entries with rows, or the number of a sequence, for the tables that
// are marked. A table stands there with its schema and a space after each. The line does
// not say where its name ends, so the others whose names begin the same have to be there
// as well.
func rowsOf(list []entry, tables map[string]bool) (rows []entry) {
	for _, e := range list {
		if e.kind != "TABLE DATA" && e.kind != "SEQUENCE SET" {
			continue
		}
		longest := ""
		for name := range tables {
			if len(name) > len(longest) && strings.HasPrefix(e.rest, name) {
				longest = name
			}
		}
		if tables[longest] {
			rows = append(rows, e)
		}
	}
	return rows
}

// listFile is what pg_restore --use-list reads: the numbers, in the order of the dump.
func listFile(use []int) []byte {
	var out bytes.Buffer
	for _, id := range use {
		fmt.Fprintf(&out, "%d;\n", id)
	}
	return out.Bytes()
}

// beginning keeps the first part of what pg_restore writes as SQL. The rows of a table
// follow a statement of their own, and a line with only \. ends them.
type beginning struct{ data []byte }

func (b *beginning) Write(p []byte) (int, error) {
	b.data = append(b.data, p[:min(len(p), maxLine-len(b.data))]...)
	return len(p), nil
}

// hasRows says no only when it is certain. A sequence has something when somebody took a
// number from it.
func (b *beginning) hasRows() bool {
	if _, rows, found := bytes.Cut(b.data, []byte(" FROM stdin;\n")); found {
		return !bytes.HasPrefix(rows, []byte("\\.\n"))
	}
	return !bytes.Contains(b.data, []byte("', 1, false);\n"))
}

// refusals reads what pg_restore --verbose says and keeps the numbers of the entries
// after which an error came. Code in the dump can write the same line. Then something
// is left out and named, or the dump is refused.
//
// When the session ends, pg_restore goes on, and all entries after that fail as well. So
// cut says that the numbers mean nothing. Code in the dump can write that too, or end its
// own session: then the restore fails after the same number of tries.
//
// old says that the dump begins with a setting that PostgreSQL 19 refuses, because its
// database has it. pg_restore goes on after that as well, and would read every backslash
// in the dump wrongly.
type refusals struct {
	tailBuffer
	line []byte
	ids  map[int]bool
	cut  bool
	old  bool
}

const (
	refusedLine = "pg_restore: from TOC entry "
	errorLine   = "pg_restore: error: "
	oldLine     = "Command was: SET standard_conforming_strings = off;"
	maxSaid     = 300 // of a line, enough for the name of a table and what follows it
)

// noSession is how libpq says that its session is over. The words stand at the end of a
// line, or alone when PostgreSQL gave a reason before.
var noSession = []string{"server closed the connection unexpectedly", "no connection to the server"}

func (r *refusals) Write(p []byte) (int, error) {
	_, _ = r.tailBuffer.Write(p)
	for rest := p; len(rest) > 0; {
		part, after, whole := bytes.Cut(rest, []byte("\n"))
		r.line = append(r.line, part[:min(len(part), max(0, maxSaid-len(r.line)))]...)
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
		r.old = r.old || string(r.line) == oldLine
		for _, words := range noSession {
			if line, ok := bytes.CutSuffix(r.line, []byte(words)); ok && (len(line) == 0 || bytes.HasPrefix(line, []byte(errorLine))) {
				r.cut = true
			}
		}
		r.line = r.line[:0]
	}
	return len(p), nil
}
