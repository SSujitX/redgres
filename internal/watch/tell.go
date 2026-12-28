package watch

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/notify"
)

const (
	// lifeEvery is how often the watch service outside hears that this server lives.
	lifeEvery = 5 * time.Minute
	remind    = 24 * time.Hour
	// longestPause is between two attempts to bring a message to where it does not arrive.
	longestPause = time.Hour
)

// told is what one place knows about a check.
type told struct {
	Level Level  `json:"level"`
	Mark  string `json:"mark,omitempty"`
}

// delivery is how far one place is. Each has its own, so that one which does not answer
// gets what it missed later, as things are then, and nobody else gets it twice.
type delivery struct {
	Told     map[ID]told `json:"told,omitempty"`
	ListedAt time.Time   `json:"listed_at"` // when everything that is wrong was named last
	Kind     notify.Kind `json:"kind,omitempty"`

	LastAt   *time.Time `json:"last_at,omitempty"`   // the last one that arrived
	FailedAt *time.Time `json:"failed_at,omitempty"` // the last one, when it did not
	Failed   string     `json:"failed,omitempty"`    // a code of notify
	Tries    int        `json:"tries,omitempty"`
	Next     time.Time  `json:"next"`
}

// Delivery is what the page shows of it.
type Delivery struct {
	LastAt   *time.Time `json:"last_at"`
	FailedAt *time.Time `json:"failed_at"`
	Failed   string     `json:"failed"`
}

// Sender brings messages out. notify.Sender is the one that is used.
type Sender interface {
	Send(ctx context.Context, w notify.Way, m notify.Message) error
	Alive(ctx context.Context, l notify.Life, trouble bool) error
}

// Settings are what the owner chose.
type Settings struct {
	Server  string // the name of this server in the messages
	SignIns bool   // tell about sign-ins from a new address
	Ways    []notify.Way
	Life    *notify.Life
}

func (d *delivery) arrived(now time.Time) {
	d.LastAt, d.FailedAt, d.Failed, d.Tries, d.Next = &now, nil, "", 0, time.Time{}
}

func (d *delivery) missed(now time.Time, code string) {
	d.FailedAt, d.Failed = &now, code
	d.Tries = min(d.Tries+1, 100)
	d.Next = now.Add(min(longestPause, Every<<min(d.Tries-1, 6)))
	if code == string(notify.NoAnswer) { // it may have arrived, and not every few minutes again
		d.Next = now.Add(longestPause)
	}
}

// undelivered says that messages do not arrive somewhere. The other places are told, and
// Overview says it in any case.
func (s *state) undelivered() answer {
	a := answer{id: MessagesFail, is: good}
	var ways []string
	for _, d := range s.Ways {
		if d.Tries >= undeliveredTries && !slices.Contains(ways, string(d.Kind)) {
			ways = append(ways, string(d.Kind))
		}
	}
	if s.Life.Tries >= undeliveredTries {
		ways = append(ways, "life")
	}
	if len(ways) > 0 {
		slices.Sort(ways)
		a.is, a.level, a.params = bad, Look, Params{Ways: ways}
	}
	return a
}

// Tell sends what each place does not know yet, and the sign of life. It comes back when
// all of them answered or their time is over.
func (w *Watcher) Tell(ctx context.Context, now time.Time, settings Settings, sender Sender) {
	type task struct {
		way     notify.Way
		message notify.Message
		after   *delivery // what the place knows once this has arrived
	}
	var tasks []task
	here := time.UTC
	if w.Here != nil {
		here = w.Here()
	}
	w.mu.Lock()
	w.lost = 0
	for id := range w.state.Ways {
		if !slices.ContainsFunc(settings.Ways, func(way notify.Way) bool { return way.ID == id }) {
			delete(w.state.Ways, id)
		}
	}
	for _, way := range settings.Ways {
		d := w.state.Ways[way.ID]
		if d == nil {
			d = &delivery{}
			w.state.Ways[way.ID] = d
		}
		d.Kind = way.Kind
		if d.Next.After(now) && d.Next.Sub(now) <= longestPause { // a clock that was put back does not hold it for days
			continue
		}
		message, after, some := w.state.message(d, settings, now, here)
		if !some && d.Tries >= undeliveredTries {
			// What it missed is over, so nothing would ever show that it works again.
			message, some = backAgain(settings.Server, now.In(here)), true
		}
		if some {
			tasks = append(tasks, task{way, message, after})
		} else {
			d.Told, d.ListedAt = after.Told, after.ListedAt
		}
	}
	trouble := w.serious()
	life := settings.Life
	if life == nil {
		w.state.Life, w.lifed = delivery{}, time.Time{}
	} else if trouble && !life.TellsTrouble() {
		life = nil // the call stays away, and that is the alarm
	} else if since := now.Sub(w.lifed); since >= 0 && since < lifeEvery-Every/2 && trouble == w.lifeS {
		life = nil
	}
	w.keep()
	w.mu.Unlock()

	var wait sync.WaitGroup
	for _, one := range tasks {
		wait.Go(func() {
			err := sender.Send(ctx, one.way, one.message)
			w.mu.Lock()
			defer w.mu.Unlock()
			d := w.state.Ways[one.way.ID]
			if d == nil || err != nil && ctx.Err() != nil {
				return // the way is gone, or the console ends and the next run tells it
			}
			if err != nil {
				d.missed(now, notify.CodeOf(err))
				return
			}
			d.Told, d.ListedAt = one.after.Told, one.after.ListedAt
			d.arrived(now)
		})
	}
	if life != nil {
		wait.Go(func() {
			err := sender.Alive(ctx, *life, trouble)
			w.mu.Lock()
			defer w.mu.Unlock()
			if err != nil && ctx.Err() != nil {
				return
			}
			w.lifed, w.lifeS = now, trouble
			if err != nil {
				w.state.Life.missed(now, notify.CodeOf(err))
			} else {
				w.state.Life.arrived(now)
			}
		})
	}
	wait.Wait()
	w.mu.Lock()
	defer w.mu.Unlock()
	w.keep()
}

// Lost says in place of Tell that the settings cannot be read, so nobody can be told. What
// each place knows stays as it is, so that nothing is told twice once they can.
func (w *Watcher) Lost() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.lost = min(w.lost+1, threeLooks)
}

// serious reports whether something does not work. A watch service writes at each change
// of its state, so here trouble lasts until the check is over, as in the messages, and not
// until one look is good or better. The caller holds the lock.
func (w *Watcher) serious() bool {
	for _, e := range w.state.Entries {
		if e.Counts && e.Serious {
			return true
		}
	}
	return false
}

// Deliveries is how the last message to each place went, by the ID of the place, and the
// last sign of life.
func (w *Watcher) Deliveries() (ways map[string]Delivery, life Delivery) {
	w.mu.Lock()
	defer w.mu.Unlock()
	ways = map[string]Delivery{}
	for id, d := range w.state.Ways {
		ways[id] = Delivery{d.LastAt, d.FailedAt, d.Failed}
	}
	return ways, Delivery{w.state.Life.LastAt, w.state.Life.FailedAt, w.state.Life.Failed}
}

// Tested remembers how a test went. way is the ID of a place, or empty for the sign of
// life. A place that works again gets at the next look what it missed.
func (w *Watcher) Tested(way string, kind notify.Kind, now time.Time, failed string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	d := &w.state.Life
	if way == "" {
		w.lifed = time.Time{} // the test said that all is well, so the next look says what is true
	} else if d = w.state.Ways[way]; d == nil {
		d = &delivery{Kind: kind}
		w.state.Ways[way] = d
	}
	if failed == "" {
		d.arrived(now)
	} else {
		d.FailedAt, d.Failed = &now, failed
	}
	w.keep()
}

// Changed forgets the failures of a place whose settings are new.
func (w *Watcher) Changed(way string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	d := &w.state.Life
	if way != "" {
		d = w.state.Ways[way]
	} else {
		w.lifed = time.Time{}
	}
	if d != nil {
		d.FailedAt, d.Failed, d.Tries, d.Next, d.LastAt = nil, "", 0, time.Time{}, nil
	}
	w.keep()
}

// message puts together what a place does not know yet. after is what it knows then; it
// holds also without a message, for what needs none.
func (s *state) message(d *delivery, settings Settings, now time.Time, here *time.Location) (m notify.Message, after *delivery, some bool) {
	after = &delivery{Told: map[ID]told{}, ListedAt: d.ListedAt}
	var news, still, over []Finding
	notes := 0
	for _, r := range rules {
		e := s.Entries[r.id]
		before, knows := d.Told[r.id]
		if e == nil {
			if knows && before.Level != Note {
				over = append(over, Finding{ID: r.id})
			}
			continue
		}
		if !e.Counts {
			if knows { // it was over, and begins again before anybody could be told
				after.Told[r.id] = before
			}
			continue
		}
		state := told{e.Level, e.Mark}
		if before.Level == Serious {
			state.Level = Serious // it was told already how bad it can get
		}
		finding := Finding{r.id, e.Level, e.Since, e.Params}
		switch {
		case r.id == NewAddress && !settings.SignIns:
			after.Told[r.id] = state
		case !knows && e.GoodSince != nil && !r.stays:
			// It came and went while this place could not be reached. What stays in sight is told
			// all the same: somebody still has the password when he stops trying.
		case r.id == MessagesFail && e.Params.Reason == SettingsLost:
			// It was so until a moment ago. Now somebody can be told, so it is over.
			if knows {
				after.Told[r.id] = before
			}
		case r.id == MessagesFail && d.Tries > 0:
			// This is the place that could not be reached. A message that arrives there mends it.
		case !knows || before.Mark != state.Mark || before.Level != state.Level:
			after.Told[r.id] = state
			news = append(news, finding)
			if e.Level == Note {
				notes++
			}
		default:
			after.Told[r.id] = state
			if e.Level != Note && e.GoodSince == nil {
				still = append(still, finding)
			}
		}
	}
	nothingBefore := true
	for _, one := range d.Told {
		nothingBefore = nothingBefore && one.Level == Note
	}
	if nothingBefore || d.ListedAt.After(now) {
		after.ListedAt = now
	}
	due := len(still) > 0 && !nothingBefore && now.Sub(d.ListedAt) >= remind
	if len(news)+len(over) == 0 && !due {
		return notify.Message{}, after, false
	}
	if due {
		after.ListedAt = now
	}

	m = notify.Message{Kind: notify.Trouble, Server: settings.Server, At: now.In(here)}
	var paragraphs []string
	add := func(f Finding, isOver bool) {
		item := notify.Item{ID: string(f.ID), Level: string(f.Level), Since: f.Since.UTC(), Over: isOver}
		if isOver {
			item.Level, item.Since = string(d.Told[f.ID].Level), now.UTC()
			item.Text = wordsOf[f.ID].over
			paragraphs = append(paragraphs, item.Text)
		} else {
			item.Text, item.Help = Sentence(f, now), wordsFor(f).help
			paragraph := item.Text
			if line := when(f, now, here); line != "" {
				paragraph += "\n" + line
			}
			paragraphs = append(paragraphs, paragraph+"\n"+item.Help)
			m.Serious = m.Serious || f.Level == Serious
		}
		m.Items = append(m.Items, item)
	}
	for _, f := range news {
		add(f, false)
	}
	if due {
		for _, f := range still {
			add(f, false)
		}
	}
	for _, f := range over {
		add(f, true)
	}
	if n := len(still); n > 0 && !due {
		paragraphs = append(paragraphs, things(n, "other thing")+" still "+needs(n)+" a look. The page Overview of Redgres says what.")
	}
	m.Text = strings.Join(paragraphs, "\n\n")

	title := ""
	troubles := len(news) - notes
	switch {
	case len(news) == 1 && !due:
		title = titleOf(news[0])
	case len(news) > 0 && troubles == 0:
		title = things(len(news), "thing") + " to know"
	case len(news) > 0:
		n := len(news)
		if due {
			n += len(still)
		}
		title = things(n, "thing") + " " + needs(n) + " a look"
	case due:
		m.Kind = notify.Reminder
		if len(still) == 1 {
			title = "still: " + titleOf(still[0])
		} else {
			title = things(len(still), "thing") + " still need a look"
		}
	case len(over) == 1:
		first, _, _ := strings.Cut(wordsOf[over[0].ID].over, ". ")
		m.Kind, title = notify.Over, strings.TrimSuffix(first, ".")
	default:
		m.Kind, title = notify.Over, things(len(over), "thing")+" are fine again"
	}
	m.Title = settings.Server + ": " + title
	return m, after, true
}

func things(n int, one string) string { return counted(n, one, one+"s") }

func counted(n int, one, many string) string {
	if n == 1 {
		many = one
	}
	return strconv.Itoa(n) + " " + many
}

func needs(n int) string {
	if n == 1 {
		return "needs"
	}
	return "need"
}

// when says since when something is wrong, or when it happened. The page has the same in
// FindingsList.tsx.
func when(f Finding, now time.Time, here *time.Location) string {
	at := f.Params.At
	switch {
	case f.ID == Backup && f.Params.Reason == BackupLate && at != nil:
		return "The last one is from " + moment(*at, here) + "." // it counts only half a day after it was due
	case f.ID == Copy && f.Params.Reason == CopyLate && at != nil:
		return "The last copy arrived on " + moment(*at, here) + "." // it counts only days after that
	case f.ID == CertificateEnds && at != nil: // the check begins three weeks before the end
		if at.After(now) {
			return "It runs out on " + moment(*at, here) + "."
		}
		return "It ran out on " + moment(*at, here) + "."
	case f.ID == UpdatesWait:
		return "There have been updates to install since " + moment(f.Since, here) + "."
	case f.ID == SignInsRefused && at != nil:
		return "The last one was on " + moment(*at, here) + "."
	case f.Level != Note && f.ID != PasswordKnown:
		return "Since " + moment(f.Since, here) + "."
	case at != nil:
		return "It was on " + moment(*at, here) + "."
	}
	return ""
}

func moment(at time.Time, here *time.Location) string {
	return at.In(here).Format("2 January 2006, 15:04 MST")
}

// backAgain is for a place where messages did not arrive for a while, and where nothing is
// left to tell.
func backAgain(server string, now time.Time) notify.Message {
	text := "Messages arrive here again. For a while they did not. What went wrong meanwhile is over, and the page Audit shows the sign-ins."
	return notify.Message{
		Kind: notify.Over, Server: server, At: now, Title: server + ": messages arrive here again", Text: text,
		Items: []notify.Item{{ID: string(MessagesFail), Level: string(Look), Since: now.UTC(), Over: true, Text: text}},
	}
}

// What can silence a place. It hears of each once more, with the settings from before.
const (
	WayRemoved = "removed"
	WayChanged = "changed"
	SignInsOff = "sign_ins_off"
)

// LastWord is that message. Whoever has the password of the owner could otherwise take away
// the place that would tell of him. by is the address of who did it, or empty.
func LastWord(server, what, by string, now time.Time) notify.Message {
	title, text := "this way was changed", "This way for messages about "+server+" was changed in Settings"
	switch what {
	case WayRemoved:
		title, text = "no more messages here", "Messages about "+server+" no longer come here. This way was removed in Settings"
	case SignInsOff:
		title, text = "sign-ins from a new address are not told any more", "Nobody is told any more when somebody signs in to "+server+" from a new address. That was turned off in Settings"
	}
	if by != "" {
		text += ", from the address " + by
	}
	text += "."
	if what == WayChanged {
		text += " This is the last message with the settings from before."
	}
	return notify.Message{
		Kind: notify.Changed, Server: server, At: now, Title: server + ": " + title,
		Text: text + "\nIf it was you, there is nothing to do. If not, change your password at once, in Settings.",
	}
}

// TestMessage is what the button sends.
func TestMessage(server string, now time.Time) notify.Message {
	return notify.Message{
		Kind: notify.Test, Server: server, At: now, Title: server + ": this is a test",
		Text: "This way works. When something is wrong with " + server + ", Redgres writes here.",
	}
}
