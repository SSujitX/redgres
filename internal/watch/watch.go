// Package watch knows when this server needs the owner (ADR-031). It holds the fixed
// list of checks, remembers since when something is wrong, and tells the owner once
// when it begins, once a day while it lasts and once when it is over.
//
// It asks nothing itself. The facts come through function values, so that it depends on
// no other part, and the mark at the top of the console, Overview and the messages all
// say what this one list says.
package watch

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"sync"
	"time"
)

// ID names one check. They are part of the API and of what a web address receives.
type ID string

const (
	RecordsDown      ID = "records_down"
	PostgresDown     ID = "postgres_down"
	PgBouncerDown    ID = "pgbouncer_down"
	RedisDown        ID = "redis_down"
	DiskDatabases    ID = "disk_databases"
	DiskBackups      ID = "disk_backups"
	DiskSystem       ID = "disk_system"
	RedisSave        ID = "redis_save"
	RedisFull        ID = "redis_full"
	Connections      ID = "connections"
	Locks            ID = "locks"
	Memory           ID = "memory"
	Backup           ID = "backup"
	Copy             ID = "copy"
	CertificateEnds  ID = "certificate"
	DomainToken      ID = "domain_token"
	ConsoleOpen      ID = "console_open"
	RestartNeeded    ID = "restart"
	UpdatesWait      ID = "updates"
	PgAdminDown      ID = "pgadmin_down"
	RedisInsightDown ID = "redis_insight_down"
	MessagesFail     ID = "messages"
	PasswordKnown    ID = "password_known"
	SignInsRefused   ID = "sign_ins_refused"
	BackupOutside    ID = "backup_outside"
	NewAddress       ID = "new_address"
)

type Level string

const (
	// Serious is something that does not work, or will not within hours. The watch
	// service outside hears of it too.
	Serious Level = "serious"
	Look    Level = "look"
	// Note is something that happened, or that the owner may have chosen. It is told once
	// and is no fault, so the mark at the top of the console does not count it.
	Note Level = "note"
)

// Params are the facts of a finding. A field that says nothing is left out.
type Params struct {
	Percent  int        `json:"percent,omitempty"` // free on a disk, or used of the rest
	Bytes    int64      `json:"bytes,omitempty"`   // free on a disk
	Holds    []string   `json:"holds,omitempty"`   // what is on the disk: databases, backups, system; or what a backup lacks: redis, records
	Used     int        `json:"used,omitempty"`
	Most     int        `json:"most,omitempty"`
	Count    int        `json:"count,omitempty"`
	Security int        `json:"security,omitempty"`
	Reason   string     `json:"reason,omitempty"`
	Account  string     `json:"account,omitempty"` // of this server, whose program has the port of a service
	Address  string     `json:"address,omitempty"`
	Database string     `json:"database,omitempty"` // for the console alone: a message names no database (ADR-031)
	User     string     `json:"user,omitempty"`     // of PostgreSQL, also for the console alone
	Days     int        `json:"days,omitempty"`     // so far back nobody signed in from the address
	At       *time.Time `json:"at,omitempty"`
	Ways     []string   `json:"ways,omitempty"`
}

// Finding is one thing that needs the owner.
type Finding struct {
	ID     ID        `json:"id"`
	Level  Level     `json:"level"`
	Since  time.Time `json:"since"`
	Params Params    `json:"params"`
}

// rule says when a check counts. Without looks one bad look is enough.
type rule struct {
	id       ID
	looks    int           // so many bad looks in a row
	patience time.Duration // and so long
	calm     time.Duration // how long it has to be good before it is over
	stays    bool          // in sight for that time, because it is about what happened
}

const (
	// Every is the distance between two looks.
	Every = time.Minute
	// threeLooks let a service restart without an alarm.
	threeLooks = 3
	settled    = 5 * time.Minute
	// Something that came back within wasBad comes and goes. Then it is over only when
	// it was good for steady.
	wasBad = 6 * time.Hour
	steady = time.Hour

	day = 24 * time.Hour
)

// rules is the fixed list, in the order in which the owner should read it.
var rules = []rule{
	{id: RecordsDown, looks: threeLooks, calm: settled},
	{id: PostgresDown, looks: threeLooks, calm: settled},
	{id: PgBouncerDown, looks: threeLooks, calm: settled},
	{id: RedisDown, looks: threeLooks, calm: settled},
	{id: ConsoleOpen},
	{id: DiskDatabases, looks: threeLooks, calm: settled},
	{id: DiskBackups, looks: threeLooks, calm: settled},
	{id: DiskSystem, looks: threeLooks, calm: settled},
	{id: RedisSave, looks: threeLooks, calm: settled},
	{id: RedisFull, looks: threeLooks, calm: settled},
	{id: Connections, looks: threeLooks, calm: settled},
	{id: Locks, looks: threeLooks, calm: settled},
	{id: Memory, calm: settled},
	{id: Backup},
	// A copy that fails is tried again after 5 minutes and after 30 more. Only then it counts.
	{id: Copy, patience: 45 * time.Minute},
	{id: CertificateEnds},
	{id: DomainToken},
	{id: RestartNeeded, patience: 3 * day},
	{id: UpdatesWait, patience: 14 * day},
	{id: PgAdminDown, looks: threeLooks, calm: settled},
	{id: RedisInsightDown, looks: threeLooks, calm: settled},
	{id: MessagesFail, calm: steady}, // a bad line lets one message through now and then
	{id: PasswordKnown, calm: day, stays: true},
	{id: SignInsRefused, calm: day, stays: true},
	{id: BackupOutside},
	{id: NewAddress},
}

// IDs is every check there is, in the order of the list.
func IDs() []ID {
	ids := make([]ID, len(rules))
	for i, r := range rules {
		ids[i] = r.id
	}
	return ids
}

type verdict int

const (
	unknown verdict = iota // nobody can tell now, so everything stays as it was
	good
	bad
	absent // this server does not have it
)

// answer is what one look says about one check.
type answer struct {
	id     ID
	is     verdict
	level  Level
	params Params
	mark   string // changes when the same check has something new to tell. Empty is nothing new.
}

// entry is what is remembered of a check that is not good.
type entry struct {
	Since     time.Time  `json:"since"`
	Looks     int        `json:"looks"`
	Counts    bool       `json:"counts"`
	Level     Level      `json:"level"`
	Params    Params     `json:"params"`
	Serious   bool       `json:"serious,omitempty"` // it was, at some look since it began
	Mark      string     `json:"mark,omitempty"`
	Marked    int        `json:"marked,omitempty"` // looks in a row with another mark
	GoodSince *time.Time `json:"good_since,omitempty"`
}

// state is all that has to outlive a restart of the console, so that nothing is told
// twice. It holds no secret.
type state struct {
	Entries map[ID]*entry        `json:"entries"`
	Over    map[ID]time.Time     `json:"over"` // when it was over last
	SignIns signIns              `json:"sign_ins"`
	Ways    map[string]*delivery `json:"ways"`
	Life    delivery             `json:"life"`
}

// Watcher looks and tells. Set the function values before the first look.
type Watcher struct {
	Facts Facts
	// Save keeps the state. When it cannot, the watcher goes on with what it knows.
	Save func([]byte) error
	// Here is the time of the server, for the messages.
	Here func() *time.Location

	mu    sync.Mutex
	state state
	saved string
	full  bool                 // the state could not be written in this look, so nobody tries again before the next
	asked map[string]time.Time // when a question was asked that is not asked each time
	busy  map[string]bool      // questions that have not come back yet
	lifed time.Time
	lifeS bool // what the last call said
	lost  int  // looks in a row without the settings
}

// New begins with the state of the last run, or anew when there is none or it cannot be
// read. The error is for the log.
func New(raw []byte) (*Watcher, error) {
	w := &Watcher{asked: map[string]time.Time{}, busy: map[string]bool{}}
	var err error
	if len(raw) > 0 {
		if err = json.Unmarshal(raw, &w.state); err != nil {
			w.state = state{}
		}
	}
	if w.state.Entries == nil {
		w.state.Entries = map[ID]*entry{}
	}
	if w.state.Over == nil {
		w.state.Over = map[ID]time.Time{}
	}
	if w.state.Ways == nil {
		w.state.Ways = map[string]*delivery{}
	}
	known := IDs()
	for id, e := range w.state.Entries {
		if e == nil || !slices.Contains(known, id) { // written by a newer version
			delete(w.state.Entries, id)
		}
	}
	for way, d := range w.state.Ways {
		if d == nil {
			delete(w.state.Ways, way)
			continue
		}
		for id := range d.Told {
			if !slices.Contains(known, id) {
				delete(d.Told, id)
			}
		}
	}
	return w, err
}

// take brings one answer into the state.
func (s *state) take(r rule, a answer, now time.Time) {
	e := s.Entries[r.id]
	switch a.is {
	case unknown:
	case absent:
		delete(s.Entries, r.id)
		delete(s.Over, r.id)
		for _, d := range s.Ways {
			delete(d.Told, r.id) // nothing was mended, so nobody is told that it was
		}
	case bad:
		if e == nil {
			e = &entry{Since: now}
			s.Entries[r.id] = e
		}
		e.Looks = min(e.Looks+1, threeLooks)
		if e.Since.After(now) { // the clock was put back, and the patience would last until it is there again
			e.Since = now
		}
		e.GoodSince, e.Level, e.Params = nil, a.level, a.params
		e.Serious = a.level == Serious || e.Counts && e.Serious
		switch {
		case !e.Counts:
			e.Mark = a.mark
		case a.mark == "" || a.mark == e.Mark:
			e.Marked = 0
		case e.Marked+1 < r.looks:
			e.Marked++
		default:
			e.Mark, e.Marked = a.mark, 0
			if r.looks > 0 {
				e.Since = now
			}
		}
		if e.Looks >= r.looks && now.Sub(e.Since) >= r.patience {
			e.Counts = true
		}
	case good:
		if e == nil {
			return
		}
		if !e.Counts {
			delete(s.Entries, r.id)
			return
		}
		e.Marked = 0
		if e.GoodSince == nil || e.GoodSince.After(now) {
			e.GoodSince = &now
		}
		calm := r.calm
		if last, before := s.Over[r.id]; before && r.calm > 0 && e.Since.Sub(last) < wasBad {
			calm = max(calm, steady)
		}
		if now.Sub(*e.GoodSince) >= calm {
			delete(s.Entries, r.id)
			s.Over[r.id] = now
		}
	}
}

// Look asks every question once and remembers the answers. A question that does not come
// back in time changes nothing, and is not asked again before it does.
func (w *Watcher) Look(ctx context.Context, now time.Time) {
	ctx, cancel := context.WithTimeout(ctx, lookTime)
	defer cancel()
	type result struct {
		name  string
		apply func(*state, time.Time) []answer
	}
	results := make(chan result, len(questions))
	waiting := 0
	w.mu.Lock()
	w.full = false
	for _, q := range questions {
		if w.busy[q.name] || q.every > 0 && now.Sub(w.asked[q.name]).Abs() < q.every {
			continue
		}
		w.busy[q.name], w.asked[q.name] = true, now
		waiting++
		after := w.state.SignIns.Last
		go func() {
			var apply func(*state, time.Time) []answer
			defer func() {
				_ = recover() // a fault in one check must not end the console
				w.mu.Lock()
				w.busy[q.name] = false
				w.mu.Unlock()
				results <- result{q.name, apply}
			}()
			apply = q.ask(ctx, &w.Facts, now, after)
		}()
	}
	w.mu.Unlock()

	var answers []func(*state, time.Time) []answer
collect:
	for range waiting {
		select {
		case r := <-results:
			if r.apply != nil {
				answers = append(answers, r.apply)
			}
		case <-ctx.Done():
			break collect
		}
	}

	w.mu.Lock()
	defer w.mu.Unlock()
	given := map[ID]answer{}
	for _, apply := range answers {
		for _, a := range apply(&w.state, now) {
			given[a.id] = a
		}
	}
	given[MessagesFail] = w.state.undelivered()
	if w.lost >= threeLooks {
		given[MessagesFail] = answer{id: MessagesFail, is: bad, level: Look, params: Params{Reason: SettingsLost}}
	}
	for _, r := range rules {
		w.state.take(r, given[r.id], now)
	}
	for id, at := range w.state.Over {
		if w.state.Entries[id] == nil && now.Sub(at) > wasBad {
			delete(w.state.Over, id)
		}
	}
	w.keep()
}

// keep saves the state when it changed. The caller holds the lock.
func (w *Watcher) keep() {
	raw, err := json.Marshal(w.state)
	if err != nil || w.Save == nil || w.full || string(raw) == w.saved {
		return
	}
	if w.Save(raw) == nil {
		w.saved = string(raw)
	} else {
		w.full = true
	}
}

// Stop keeps the state once more when the console ends. With a full disk it could not be
// written. If there is room again before the next look, the next run would otherwise not
// know of a message that went out, and never say that it is over.
func (w *Watcher) Stop() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.full = false
	w.keep()
}

// Findings is what needs the owner now. live is what somebody has just seen of the
// services: nil for one that answers, otherwise what is wrong with it. It goes before the
// last look, so that a page never calls a service well that it cannot reach.
func (w *Watcher) Findings(now time.Time, live map[ID]error) []Finding {
	w.mu.Lock()
	defer w.mu.Unlock()
	found := []Finding{}
	for _, r := range rules {
		e := w.state.Entries[r.id]
		err, seen := live[r.id]
		switch {
		case seen && err == nil:
		case seen:
			finding := Finding{ID: r.id, Level: levelOf(r.id), Since: now.UTC(), Params: Params{Reason: reasonOf(err), Account: holderOf(err)}}
			if e != nil {
				finding.Since = e.Since.UTC()
			}
			found = append(found, finding)
		case e != nil && e.Counts && (e.GoodSince == nil || r.stays):
			found = append(found, Finding{ID: r.id, Level: e.Level, Since: e.Since.UTC(), Params: e.Params})
		}
	}
	return found
}

// levelOf is how serious it is that something does not answer.
func levelOf(id ID) Level {
	if id == PgAdminDown || id == RedisInsightDown {
		return Look
	}
	return Serious
}

// ErrNotSetUp is what a fact returns about something that this server does not have.
var ErrNotSetUp = errors.New("not set up on this server")
