// Package hostlogs reads the logs of this server for the console (ADR-016).
//
// The web process asks with a Client; the root helper `redgres logs serve`
// answers with a Helper. The helper checks every request again: the web process
// can choose a source from the list below and nothing else about where the text
// comes from.
package hostlogs

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	DefaultLimit = 200
	MaxLimit     = 500
	// MaxQuery is in characters, not bytes.
	MaxQuery = 200

	// maxAnswer bounds the JSON of the entries in one answer.
	maxAnswer = 1<<20 - 4<<10
	// maxText is where the text of an entry is cut.
	maxText = 8 << 10
	// maxRecord is how much of one record is looked at. Secrets are hidden in all
	// of it before it is cut to maxText.
	maxRecord = 256 << 10
	maxOrigin = 128
)

// Bounds of one look at a log.
const (
	maxLines = 50_000
	maxBytes = 32 << 20
	maxTime  = 8 * time.Second
)

// settle is how old the end of a log must be before it is shown. A writer may
// still be in the middle of a record, and two streams of a container may still
// change places. What is held back comes with the next poll.
const settle = 250 * time.Millisecond

var (
	ErrUnknownSource = errors.New("unknown log source")
	ErrBadPosition   = errors.New("log position is not valid")
	ErrBadRequest    = errors.New("log request is not valid")
)

// Source is one log of this server.
type Source struct {
	ID        string `json:"id"`
	Available bool   `json:"available"`
	// Origin names the file, unit or container.
	Origin string `json:"origin"`
}

type Entry struct {
	ID     string `json:"id"`
	Time   string `json:"time"`
	Level  string `json:"level"`
	Origin string `json:"origin"`
	Text   string `json:"text"`
	Cut    bool   `json:"cut"`
}

type Page struct {
	Entries []Entry `json:"entries"`
	Older   string  `json:"older"`
	Newest  string  `json:"newest"`
	Partial bool    `json:"partial"`
}

// Query selects one page of one source. Before and After exclude each other.
type Query struct {
	Source string `json:"source,omitempty"`
	Limit  int    `json:"limit,omitempty"`
	Level  string `json:"level,omitempty"`
	Search string `json:"q,omitempty"`
	Since  string `json:"since,omitempty"`
	Before string `json:"before,omitempty"`
	After  string `json:"after,omitempty"`
}

const (
	levelError   = "error"
	levelWarning = "warning"
	levelInfo    = "info"
	levelDebug   = "debug"
)

// levels are ordered from worst to least.
var levels = []string{levelError, levelWarning, levelInfo, levelDebug}

var sinceWindows = map[string]time.Duration{
	"15m": 15 * time.Minute, "1h": time.Hour, "24h": 24 * time.Hour, "7d": 7 * 24 * time.Hour,
}

var positionShape = regexp.MustCompile(`^[a-z][0-9a-f.]{1,199}$`)

// Check returns the name of the first parameter that is not valid, or "".
func (q Query) Check() string {
	switch {
	case q.Limit < 1 || q.Limit > MaxLimit:
		return "limit"
	case q.Level != "" && !slices.Contains(levels, q.Level):
		return "level"
	case !utf8.ValidString(q.Search) || utf8.RuneCountInString(q.Search) > MaxQuery || strings.ContainsFunc(q.Search, unicode.IsControl):
		return "q"
	case q.Since != "" && sinceWindows[q.Since] == 0:
		return "since"
	case q.Before != "" && (q.After != "" || !positionShape.MatchString(q.Before)):
		return "before"
	case q.After != "" && !positionShape.MatchString(q.After):
		return "after"
	}
	return ""
}

type sourceKind int

const (
	fromJournal sourceKind = iota
	fromFile
	fromContainer
)

// source says where a log comes from. All of it is fixed here.
type source struct {
	id   string
	kind sourceKind
	// units are the systemd units of a journal source.
	units []string
	// match are further journalctl arguments.
	match []string
	// ownJournal adds the journal of redgres.service to that of the system. The
	// other one holds what systemd says about the service, and what the service
	// wrote before it had a journal of its own.
	ownJournal bool
	// needs are programs of which a journal source needs one.
	needs []string
	// only drops records of a journal source that belong to another one.
	only func(text string) bool
	// container is the name of a container.
	container string
	// file returns the path of a log file, or "" when there is none.
	file func(h *Helper) string
	// format reads the lines of a file or container.
	format format
	// rhel stands in for this source on AlmaLinux. It takes over id and kind.
	rhel *source
}

var sources = []source{
	{id: "redgres", units: []string{"redgres.service", "redgres-ports.service"}, ownJournal: true},
	{id: "backup", units: []string{"redgres-backup.service", "redgres-backup-due.service", "redgres-restore.service", "redgres-copies.service"}},
	{id: "terminal", units: []string{"redgres-terminal.service"}},
	{id: "tunnel", units: []string{"cloudflared-redgres.service"}},
	{id: "certificates", units: []string{"redgres-tls-issue.service", "certbot.service"},
		rhel: &source{units: []string{"redgres-tls-issue.service", "certbot-renew.service"}}},
	{id: "postgres", kind: fromFile, file: (*Helper).postgresLog, format: postgresFormat},
	{id: "pgbouncer", kind: fromFile, file: func(h *Helper) string { return h.root + "/var/log/postgresql/pgbouncer.log" }, format: pgbouncerFormat},
	{id: "redis", kind: fromContainer, container: "redgres-redis", format: redisFormat},
	{id: "pgadmin", kind: fromContainer, container: "redgres-pgadmin", format: toolFormat},
	{id: "redisinsight", kind: fromContainer, container: "redgres-redisinsight", format: toolFormat},
	{id: "system", ownJournal: true},
	// Not --dmesg: that would show only the current boot.
	{id: "kernel", match: []string{"_TRANSPORT=kernel"}},
	{id: "sign-ins", match: []string{"SYSLOG_FACILITY=4", "SYSLOG_FACILITY=10"}},
	{id: "firewall", match: []string{"_TRANSPORT=kernel"}, needs: []string{"/usr/sbin/ufw", "/usr/bin/firewall-cmd"}, only: blockedByFirewall},
	{id: "packages", kind: fromFile, file: func(h *Helper) string { return h.root + "/var/log/dpkg.log" }, format: dpkgFormat,
		rhel: &source{file: func(h *Helper) string { return h.root + "/var/log/dnf.rpm.log" }, format: dnfFormat}},
	{id: "docker", units: []string{"docker.service"}},
}

// Known reports whether id names a source.
func Known(id string) bool {
	return findSource(id) != nil
}

func findSource(id string) *source {
	for i := range sources {
		if sources[i].id == id {
			return &sources[i]
		}
	}
	return nil
}

// firewalld writes such lines only when it is told to (LogDenied).
var refusedByFirewalld = regexp.MustCompile(`^(?:filter_[A-Za-z0-9_-]{1,60}|FINAL|STATE_INVALID|rpfilter|RFC3964_IPv4)_(?:DROP|REJECT): `)

func blockedByFirewall(text string) bool {
	return strings.HasPrefix(text, "[UFW ") && strings.Contains(text[:min(len(text), 40)], "BLOCK]") || refusedByFirewalld.MatchString(text)
}
