package watch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/notify"
)

var begin = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)

// outside keeps what was sent, and can refuse it.
type outside struct {
	mu     sync.Mutex
	sent   []string // "way: title"
	whole  []notify.Message
	life   []bool
	refuse map[string]error
}

func (o *outside) Send(_ context.Context, w notify.Way, m notify.Message) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	if err := o.refuse[w.ID]; err != nil {
		return err
	}
	o.sent = append(o.sent, w.ID+": "+m.Title)
	o.whole = append(o.whole, m)
	return nil
}

func (o *outside) Alive(_ context.Context, _ notify.Life, trouble bool) error {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.life = append(o.life, trouble)
	return o.refuse["life"]
}

func (o *outside) take() []string {
	slices.Sort(o.sent)
	sent := o.sent
	o.sent, o.whole = nil, nil
	return sent
}

// server is one that the tests break.
type server struct {
	t        *testing.T
	w        *Watcher
	now      time.Time
	out      *outside
	settings Settings
	saved    []byte
	down     map[ID]bool
	disks    []Disk
}

func newServer(t *testing.T) *server {
	s := &server{
		t: t, now: begin, out: &outside{refuse: map[string]error{}}, down: map[ID]bool{},
		settings: Settings{Server: "web-1", SignIns: true, Ways: []notify.Way{{ID: "a", Kind: notify.Email}}},
		disks:    []Disk{{Holds: []string{HoldsDatabases, HoldsBackups, HoldsSystem}, FreeBytes: 50 << 30, Total: 100 << 30}},
	}
	s.restart()
	return s
}

// restart is what the console does after an update: only the file is left.
func (s *server) restart() {
	w, err := New(s.saved)
	if err != nil {
		s.t.Fatal(err)
	}
	ping := func(id ID) func(context.Context) error {
		return func(context.Context) error {
			if s.down[id] {
				return errors.New("canary")
			}
			return nil
		}
	}
	w.Facts = Facts{
		Postgres: ping(PostgresDown), PgBouncer: ping(PgBouncerDown), Redis: ping(RedisDown), PgAdmin: ping(PgAdminDown),
		Disks: func(context.Context) ([]Disk, error) { return s.disks, nil },
	}
	w.Save = func(raw []byte) error { s.saved = raw; return nil }
	s.w = w
}

func (s *server) minutes(n int) {
	for range n {
		s.w.Look(s.t.Context(), s.now)
		s.w.Tell(s.t.Context(), s.now, s.settings, s.out)
		s.now = s.now.Add(Every)
	}
}

func (s *server) told(want ...string) {
	s.t.Helper()
	if got := s.out.take(); fmt.Sprint(got) != fmt.Sprint(want) {
		s.t.Errorf("at %s told %q, want %q", s.now.Sub(begin), got, want)
	}
}

func (s *server) open(want ...ID) {
	s.t.Helper()
	got := []ID{}
	for _, f := range s.w.Findings(s.now, nil) {
		got = append(got, f.ID)
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		s.t.Errorf("open %v, want %v", got, want)
	}
}

func TestOnceAtTheStartOnceADayOnceAtTheEnd(t *testing.T) {
	s := newServer(t)
	s.minutes(5)
	s.told()

	// A restart of Redis is no alarm.
	s.down[RedisDown] = true
	s.minutes(2)
	s.down[RedisDown] = false
	s.minutes(10)
	s.told()
	s.open()

	s.down[RedisDown] = true
	since := s.now
	s.minutes(2)
	s.told()
	s.minutes(1)
	text := s.out.whole[0]
	s.told("a: web-1: Redis does not answer")
	s.open(RedisDown)
	want := "Redis does not answer, so caches, sessions and queues do not work.\nSince 28 December 2026, 12:17 UTC.\n" + wordsOf[RedisDown].help
	if text.Text != want || !text.Serious || text.Kind != notify.Trouble {
		t.Errorf("said %q", text.Text)
	}
	if found := s.w.Findings(s.now, nil)[0]; !found.Since.Equal(since) || found.Level != Serious {
		t.Errorf("found %+v", found)
	}

	// The console restarts in between, again and again, and nothing is told twice.
	for range 23 {
		s.minutes(60)
		s.restart()
	}
	s.told()
	s.minutes(60)
	kind := s.out.whole[0].Kind
	s.told("a: web-1: still: Redis does not answer")
	if kind != notify.Reminder {
		t.Errorf("a reminder is a %q", kind)
	}
	s.minutes(24 * 60)
	s.told("a: web-1: still: Redis does not answer")

	s.down[RedisDown] = false
	s.minutes(1)
	s.open() // the page says at once that it is over
	s.minutes(3)
	s.restart()
	s.told()
	s.minutes(3)
	over := s.out.whole[0]
	s.told("a: web-1: Redis answers again")
	if over.Kind != notify.Over || over.Serious || !over.Items[0].Over || over.Items[0].ID != "redis_down" {
		t.Errorf("said %+v", over)
	}
	s.minutes(48 * 60)
	s.told()
}

func TestSeveralAtOnceArePutTogether(t *testing.T) {
	s := newServer(t)
	s.down[PostgresDown], s.down[PgBouncerDown] = true, true
	s.disks[0].FreeBytes = 1 << 30
	s.minutes(3)
	message := s.out.whole[0]
	s.told("a: web-1: 3 things need a look")
	if n := strings.Count(message.Text, "Since "); n != 3 || len(message.Items) != 3 {
		t.Errorf("%d things in %q", n, message.Text)
	}
	s.down[PgBouncerDown] = false
	s.minutes(10)
	message = s.out.whole[0]
	s.told("a: web-1: PgBouncer answers again")
	if !strings.HasSuffix(message.Text, "2 other things still need a look. The page Overview of Redgres says what.") {
		t.Errorf("said %q", message.Text)
	}
	s.down[PostgresDown], s.disks[0].FreeBytes = false, 50<<30
	s.minutes(10)
	s.told("a: web-1: 2 things are fine again")
}

// A service that comes and goes all day is told at most twice over.
func TestNothingFlaps(t *testing.T) {
	s := newServer(t)
	for range 20 * 60 / 11 {
		s.down[RedisDown] = true
		s.minutes(4)
		s.down[RedisDown] = false
		s.minutes(7)
	}
	s.told("a: web-1: Redis answers again", "a: web-1: Redis does not answer", "a: web-1: Redis does not answer")
	s.minutes(61)
	s.told("a: web-1: Redis answers again")
}

func TestWorseIsToldOnce(t *testing.T) {
	s := newServer(t)
	s.disks[0].FreeBytes = 8 << 30
	s.minutes(3)
	s.told("a: web-1: the disk with the databases is nearly full")
	s.disks[0].FreeBytes = 4 << 30
	s.minutes(2)
	s.told("a: web-1: the disk with the databases is nearly full")
	for _, free := range []int64{8, 4, 8, 3} {
		s.disks[0].FreeBytes = free << 30
		s.minutes(5)
	}
	s.told()
}

func TestAPlaceThatDoesNotAnswer(t *testing.T) {
	s := newServer(t)
	s.settings.Ways = append(s.settings.Ways, notify.Way{ID: "b", Kind: notify.Slack})
	s.out.refuse["b"] = notify.NotFound
	s.down[RedisDown] = true
	s.minutes(10)
	s.told("a: web-1: Redis does not answer", "a: web-1: messages do not arrive")
	s.open(RedisDown, MessagesFail)
	ways, _ := s.w.Deliveries()
	if b := ways["b"]; b.Failed != string(notify.NotFound) || b.FailedAt == nil || b.LastAt != nil {
		t.Errorf("b went %+v", b)
	}
	if a := ways["a"]; a.Failed != "" || a.LastAt == nil {
		t.Errorf("a went %+v", a)
	}

	// It hears how things are when it answers again, and nobody hears it twice.
	s.down[RedisDown], s.down[PostgresDown] = false, true
	s.minutes(30)
	s.out.take()
	delete(s.out.refuse, "b")
	s.minutes(50)
	s.told("b: web-1: PostgreSQL does not answer")
	s.minutes(80)
	s.told("a: web-1: Messages arrive again")

	// One that is taken away and one that is new.
	s.settings.Ways = []notify.Way{{ID: "a", Kind: notify.Email}, {ID: "c", Kind: notify.Ntfy}}
	s.minutes(1)
	s.told("c: web-1: PostgreSQL does not answer")
	if ways, _ := s.w.Deliveries(); len(ways) != 2 {
		t.Errorf("remembered %v", ways)
	}
}

// What a place missed can be over before it answers again. Then nothing is left to tell
// there, and it still has to show that it works.
func TestAPlaceThatAnswersAgainLater(t *testing.T) {
	s := newServer(t)
	s.settings.Ways = append(s.settings.Ways, notify.Way{ID: "b", Kind: notify.Telegram})
	s.out.refuse["b"] = notify.NoConnection
	s.down[RedisDown] = true
	s.minutes(8)
	s.down[RedisDown] = false
	s.minutes(10)
	s.told("a: web-1: Redis answers again", "a: web-1: Redis does not answer", "a: web-1: messages do not arrive")
	s.minutes(3 * 60) // it is tried again all the time
	s.told()
	s.open(MessagesFail)
	delete(s.out.refuse, "b")
	s.minutes(60)
	message := s.out.whole[0]
	s.told("b: web-1: messages arrive here again")
	if message.Kind != notify.Over || !message.Items[0].Over || message.Items[0].ID != "messages" {
		t.Errorf("said %+v", message)
	}
	s.open()
	s.minutes(61)
	s.told("a: web-1: Messages arrive again")
	s.minutes(3 * 24 * 60)
	s.told()
	if ways, _ := s.w.Deliveries(); ways["b"].Failed != "" || ways["b"].LastAt == nil {
		t.Errorf("b went %+v", ways["b"])
	}
}

// A bad line takes one call of four. That is one message and a reminder a day, and no pair
// of messages at each turn.
func TestAPlaceThatAnswersNowAndThen(t *testing.T) {
	s := newServer(t)
	s.settings.Life = &notify.Life{Address: "https://watch.example.com/x"}
	calls := 0
	for range 24 * 60 {
		if len(s.out.life) != calls {
			calls = len(s.out.life)
		}
		delete(s.out.refuse, "life")
		if calls%4 != 3 {
			s.out.refuse["life"] = notify.TimedOut
		}
		s.minutes(1)
	}
	s.told("a: web-1: messages do not arrive")
	delete(s.out.refuse, "life")
	s.minutes(70)
	s.told("a: web-1: Messages arrive again")
}

// Settings that cannot be read for a moment make nobody forget anything, and when it lasts
// the page says that nobody is told.
func TestSettingsThatCannotBeRead(t *testing.T) {
	s := newServer(t)
	without := func(n int) {
		for range n {
			s.w.Look(s.t.Context(), s.now)
			s.w.Lost()
			s.now = s.now.Add(Every)
		}
	}
	s.down[RedisDown] = true
	s.minutes(5)
	s.told("a: web-1: Redis does not answer")
	without(1)
	s.minutes(5)
	s.told()
	s.open(RedisDown)
	without(4)
	s.open(RedisDown, MessagesFail)
	if found := s.w.Findings(s.now, nil)[1]; found.Params.Reason != SettingsLost || found.Level != Look {
		t.Errorf("found %+v", found)
	}
	s.settings.Ways = append(s.settings.Ways, notify.Way{ID: "b", Kind: notify.Ntfy})
	s.minutes(2)
	s.told("b: web-1: Redis does not answer")
	s.open(RedisDown)
	s.minutes(120)
	s.told()
}

// The console ends, as at every update, while the answer is on its way. The message is there.
func TestAStopWhileAMessageArrives(t *testing.T) {
	s := newServer(t)
	s.down[RedisDown] = true
	s.minutes(2)
	ctx, stop := context.WithCancel(t.Context())
	s.w.Look(ctx, s.now)
	s.w.Tell(ctx, s.now, s.settings, stopping{s.out, stop})
	s.restart()
	s.minutes(10)
	s.told("a: web-1: Redis does not answer")
}

// stopping ends the console when a message has arrived.
type stopping struct {
	*outside
	stop context.CancelFunc
}

func (o stopping) Send(ctx context.Context, w notify.Way, m notify.Message) error {
	defer o.stop()
	return o.outside.Send(ctx, w, m)
}

// The owner makes room on the disk and starts the console again before the next look. The
// message went out while the state could not be written, and its end has to follow.
func TestAStopAfterTheDiskWasFull(t *testing.T) {
	s := newServer(t)
	s.minutes(1)
	write := s.w.Save
	s.w.Save = func([]byte) error { return errors.New("no space left on device") }
	s.down[RedisDown] = true
	s.minutes(3)
	s.told("a: web-1: Redis does not answer")
	s.w.Save = write
	s.w.Stop()
	s.down[RedisDown] = false
	s.restart()
	s.minutes(10)
	s.told("a: web-1: Redis answers again")
}

// The server begins with a clock that is ahead, and it is put right a moment later.
func TestAClockThatWasPutBack(t *testing.T) {
	s := newServer(t)
	s.down[PostgresDown] = true
	s.now = begin.Add(6 * time.Hour)
	s.minutes(1)
	s.now = begin
	s.minutes(3)
	text := s.out.whole
	s.told("a: web-1: PostgreSQL does not answer")
	if len(text) != 1 || !strings.Contains(text[0].Text, "Since 28 December 2026, 12:00 UTC.") {
		t.Errorf("said %+v", text)
	}
}

// With a full disk the state cannot be written. The owner hears it all the same, once.
func TestStateThatCannotBeWritten(t *testing.T) {
	s := newServer(t)
	s.w.Save = func([]byte) error { return errors.New("no space left on device") }
	s.disks[0].FreeBytes = 0
	s.minutes(60)
	s.told("a: web-1: the disk with the databases is nearly full")
}

func TestAQuestionThatHangs(t *testing.T) {
	s := newServer(t)
	var asked atomic.Int32
	never := make(chan struct{})
	defer close(never)
	s.w.Facts.Connections = func(context.Context) (int, int, error) { asked.Add(1); <-never; return 0, 0, nil }
	s.w.Facts.Memory = func(context.Context) ([]Sample, error) { panic("canary") }
	s.down[RedisDown] = true
	for range 3 {
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		s.w.Look(ctx, s.now)
		cancel()
		s.now = s.now.Add(Every)
	}
	s.open(RedisDown)
	if n := asked.Load(); n != 1 {
		t.Errorf("asked %d times while the first answer was still missing", n)
	}
}

func TestLiveGoesFirst(t *testing.T) {
	s := newServer(t)
	s.down[PostgresDown] = true
	s.minutes(3)
	ids := func(live map[ID]error) (got []string) {
		for _, f := range s.w.Findings(s.now, live) {
			got = append(got, string(f.ID)+" "+string(f.Level)+f.Params.Reason)
		}
		return got
	}
	away := errors.New("canary")
	if got := ids(map[ID]error{PostgresDown: nil, RedisDown: away, PgAdminDown: away}); fmt.Sprint(got) != "[redis_down serious pgadmin_down look]" {
		t.Errorf("got %v", got)
	}
	if got := ids(map[ID]error{PostgresDown: away}); fmt.Sprint(got) != "[postgres_down serious]" {
		t.Errorf("got %v", got)
	}
	// The reason is the one of now, with an entry and without.
	if got := ids(map[ID]error{PostgresDown: refusal("starting"), PgBouncerDown: refusal("auth_failed")}); fmt.Sprint(got) != "[postgres_down seriousstarting pgbouncer_down seriousauth_failed]" {
		t.Errorf("got %v", got)
	}
}

// refusal is the answer of something that runs and lets nobody in.
type refusal string

func (refusal) Error() string          { return "canary" }
func (r refusal) StatusReason() string { return string(r) }

// A service that is full is not down, and a restart is the wrong advice.
func TestARefusalIsNoStop(t *testing.T) {
	for _, one := range []struct {
		id            ID
		reason        string
		title, advice string
	}{
		{PostgresDown, "too_many_connections", "all connections of PostgreSQL are in use", "the page Activity"},
		{PostgresDown, "locks_full", "PostgreSQL has no room for locks left", "the page Activity"},
		{PostgresDown, "starting", "PostgreSQL is starting or stopping", "do not restart"},
		{PostgresDown, "auth_failed", "PostgreSQL does not let Redgres in", "the page Logs"},
		{PostgresDown, "permission_denied", "PostgreSQL does not let Redgres in", "the page Logs"},
		{PostgresDown, "from the future", "PostgreSQL does not answer", "restart it there"},
		{PgBouncerDown, "too_many_connections", "all connections of PgBouncer are in use", "the page Activity"},
		{PgBouncerDown, "auth_failed", "PgBouncer does not let Redgres in", "the page Logs"},
		{PgBouncerDown, "permission_denied", "PgBouncer does not let Redgres in", "the page Logs"},
		{RedisDown, "too_many_connections", "all connections of Redis are in use", "restart of Redis"},
		{RedisDown, "starting", "Redis is starting", "do not restart"},
		{RedisDown, "busy", "Redis is busy with a script", "end the script"},
		{RedisDown, "auth_failed", "Redis does not let Redgres in", "/etc/redgres/redis.pass"},
		{PostgresDown, "other_program", "another program has the port of PostgreSQL", "sport = :5432"},
		{PgBouncerDown, "other_program", "another program has the port of PgBouncer", "sport = :6432"},
		{RedisDown, "other_program", "another program has the port of Redis", "sport = :6380"},
		// A number that this release does not take would keep the console from starting.
		{PostgresDown, "wrong_version", "another version of PostgreSQL runs than Redgres expects", "no setting helps"},
		{RedisDown, "wrong_version", "another version of Redis runs than Redgres expects", "no setting helps"},
	} {
		s := newServer(t)
		ask := func(context.Context) error { return fmt.Errorf("ping: %w", refusal(one.reason)) }
		switch one.id {
		case PostgresDown:
			s.w.Facts.Postgres = ask
		case PgBouncerDown:
			s.w.Facts.PgBouncer = ask
		default:
			s.w.Facts.Redis = ask
		}
		s.minutes(3)
		if len(s.out.whole) != 1 || !s.out.whole[0].Serious {
			t.Fatalf("%s %s: told %+v", one.id, one.reason, s.out.whole)
		}
		text := s.out.whole[0].Text
		if stopped := strings.Contains(text, "does not answer"); stopped != (one.reason == "from the future") || !strings.Contains(text, one.advice) || stopped != strings.Contains(text, "restart it there") {
			t.Errorf("%s %s: said %q", one.id, one.reason, text)
		}
		s.told("a: web-1: " + one.title)
		s.minutes(24 * 60)
		s.told("a: web-1: still: " + one.title)
	}
}

// The console names the website. A message goes to places outside of this server, and says
// no more than how much is taken.
func TestAMessageDoesNotNameWhoHoldsTheLocks(t *testing.T) {
	s := newServer(t)
	use := LockState{Percent: 80, Database: "shop", User: "app_shop"}
	s.w.Facts.Locks = func(context.Context) (LockState, error) { return use, nil }
	s.minutes(3)
	s.open(Locks)
	if found := s.w.Findings(s.now, nil)[0]; found.Level != Look || found.Params.Percent != 80 || found.Params.Database != "shop" || found.Params.User != "app_shop" {
		t.Errorf("found %+v", found)
	}
	use.Percent = 100
	s.minutes(1)
	if len(s.out.whole) != 2 || !s.out.whole[1].Serious {
		t.Fatalf("told %+v", s.out.whole)
	}
	for _, m := range s.out.whole {
		if all := m.Title + m.Text; strings.Contains(all, "shop") || !strings.Contains(all, "% used") || !strings.Contains(all, "the page Activity") {
			t.Errorf("said %q", all)
		}
	}
	s.out.take()
	use = LockState{}
	s.minutes(6)
	s.told("a: web-1: PostgreSQL has room for locks again")
}

// Who was told of a refusal does not know that the service stopped after it. That is
// told once, however often the two take turns.
func TestARefusalThatBecomesAStopIsTold(t *testing.T) {
	s := newServer(t)
	stopped := errors.New("canary")
	var answer error = refusal("auth_failed")
	s.w.Facts.Postgres = func(context.Context) error { return answer }
	s.minutes(60)
	s.told("a: web-1: PostgreSQL does not let Redgres in")
	answer = stopped
	s.minutes(1)
	answer = refusal("auth_failed")
	s.minutes(1)
	answer = stopped
	s.minutes(2)
	s.told()
	since := s.now
	s.minutes(1)
	text := s.out.whole[0].Text
	s.told("a: web-1: PostgreSQL does not answer")
	if !strings.Contains(text, "Since "+moment(since, time.UTC)+".") || !strings.Contains(text, "restart it there") {
		t.Errorf("said %q", text)
	}
	for range 10 {
		answer = refusal("starting")
		s.minutes(4)
		answer = stopped
		s.minutes(4)
	}
	s.told()
	answer = nil
	s.minutes(6)
	s.told("a: web-1: PostgreSQL answers again")
}

type takenBy string

func (takenBy) Error() string        { return "canary" }
func (takenBy) StatusReason() string { return "other_program" }
func (a takenBy) HeldBy() string     { return string(a) }

// While Redis does not run another account can take its port. Who knows of the stop hears of
// that too, and which account it is.
func TestATakenPortIsToldAfterAStop(t *testing.T) {
	s := newServer(t)
	answer := errors.New("canary")
	s.w.Facts.Redis = func(context.Context) error { return answer }
	s.minutes(10)
	s.told("a: web-1: Redis does not answer")
	answer = takenBy("www-data")
	s.minutes(3)
	text := s.out.whole[0].Text
	s.told("a: web-1: another program has the port of Redis")
	if !strings.Contains(text, "the account www-data.") {
		t.Errorf("said %q", text)
	}
	if found := s.w.Findings(s.now, map[ID]error{RedisDown: takenBy("nobody")}); len(found) != 1 || found[0].Params.Account != "nobody" {
		t.Errorf("found %+v", found)
	}
	answer = nil
	s.minutes(6)
	s.told("a: web-1: Redis answers again")
}

// The page Updates and clean-up cannot restart the two tools, and a domain that was set up
// by hand has no sign-in of Cloudflare.
func TestAdviceFitsWhatThereIs(t *testing.T) {
	for id, command := range map[ID]string{PgAdminDown: "docker restart redgres-pgadmin", RedisInsightDown: "docker restart redgres-redisinsight"} {
		if help := wordsOf[id].help; !strings.HasSuffix(help, command) || strings.Contains(help, "Updates") {
			t.Errorf("%s: %q", id, help)
		}
	}
	open := wordsOf[ConsoleOpen]
	if all := open.text(Params{}, begin) + open.help + open.over; strings.Contains(all, "Cloudflare") {
		t.Errorf("%q", all)
	}
}

// After a restart of the console nobody has answered yet. What was wrong stays so.
func TestNotKnownIsNoAllClear(t *testing.T) {
	s := newServer(t)
	domain := DomainState{Open: true, TokenRefused: true, CertificateUntil: begin.Add(10 * day), CertificateEnding: true}
	ask := func(context.Context) (DomainState, error) { return domain, nil }
	s.w.Facts.Domain = ask
	s.minutes(1)
	s.told("a: web-1: 3 things need a look")
	s.restart()
	s.w.Facts.Domain = ask
	domain = DomainState{DoorUnknown: true, TokenUnknown: true, CertificateUnknown: true}
	s.minutes(5)
	s.told()
	s.open(ConsoleOpen, CertificateEnds, DomainToken)
	domain = DomainState{TokenUnknown: true, CertificateUntil: begin.Add(80 * day)}
	s.minutes(1)
	s.told("a: web-1: 2 things are fine again")
	s.open(DomainToken)
}

func TestSignOfLife(t *testing.T) {
	s := newServer(t)
	s.settings.Ways, s.settings.Life = nil, &notify.Life{Address: "https://hc-ping.com/x"}
	s.minutes(11)
	if fmt.Sprint(s.out.life) != "[false false false]" {
		t.Errorf("called %v in 11 minutes", s.out.life)
	}
	s.out.life = nil
	s.disks[0].FreeBytes = 8 << 30 // a look is no failure
	s.minutes(5)
	s.down[PostgresDown] = true
	s.minutes(3)
	if n := len(s.out.life); !s.out.life[n-1] || slices.Contains(s.out.life[:n-1], true) {
		t.Errorf("trouble was called %v", s.out.life)
	}
	s.down[PostgresDown], s.out.life = false, nil
	s.minutes(5) // it is over when the message says so
	if slices.Contains(s.out.life, false) {
		t.Errorf("before the trouble was over called %v", s.out.life)
	}
	s.out.life = nil
	s.minutes(1)
	if fmt.Sprint(s.out.life) != "[false]" {
		t.Errorf("after the trouble called %v", s.out.life)
	}

	// A service without a word for trouble misses the call.
	s.settings.Life = &notify.Life{Address: "https://watch.example.com/x"}
	s.minutes(10)
	s.down[PostgresDown] = true
	s.minutes(3)
	s.out.life = nil
	s.minutes(20)
	if len(s.out.life) != 0 {
		t.Errorf("called %v", s.out.life)
	}
	s.down[PostgresDown] = false
	s.minutes(61) // the second time within six hours
	if len(s.out.life) == 0 || slices.Contains(s.out.life, true) {
		t.Errorf("after the trouble called %v", s.out.life)
	}
	s.out.refuse["life"] = notify.TimedOut
	s.minutes(20)
	if _, life := s.w.Deliveries(); life.Failed != string(notify.TimedOut) || life.LastAt == nil {
		t.Errorf("life went %+v", life)
	}
	s.open(DiskDatabases, MessagesFail)
}

// The watch service writes to the owner at each change, so it hears no more of them than
// the messages have.
func TestTheWatchServiceDoesNotFlap(t *testing.T) {
	changes := func(life []bool) (n int) {
		for i := 1; i < len(life); i++ {
			if life[i] != life[i-1] {
				n++
			}
		}
		return n
	}
	begun := func() *server {
		s := newServer(t)
		s.settings.Life = &notify.Life{Address: "https://hc-ping.com/x"}
		s.minutes(1)
		return s
	}

	s := begun()
	used := 0
	s.w.Facts.Connections = func(context.Context) (int, int, error) { used = 96 + 98 - max(used, 96); return used, 100, nil }
	s.minutes(60)
	if n := changes(s.out.life); n != 1 {
		t.Errorf("connections between 96 and 98 of 100: %d changes in an hour", n)
	}

	s = begun()
	s.down[RedisDown] = true
	s.minutes(5)
	for range 30 {
		s.down[RedisDown] = !s.down[RedisDown]
		s.minutes(2)
	}
	if n := changes(s.out.life); n != 1 {
		t.Errorf("Redis two minutes on and two off: %d changes in an hour", n)
	}
	s.down[RedisDown] = false
	s.minutes(10)
	if n := changes(s.out.life); n != 2 {
		t.Errorf("after the end: %d changes", n)
	}
}

func TestLastWord(t *testing.T) {
	const help = "\nIf it was you, there is nothing to do. If not, change your password at once, in Settings."
	for _, test := range [][4]string{
		{WayRemoved, "203.0.113.9", "web-1: no more messages here", "Messages about web-1 no longer come here. This way was removed in Settings, from the address 203.0.113.9." + help},
		{WayChanged, "203.0.113.9", "web-1: this way was changed", "This way for messages about web-1 was changed in Settings, from the address 203.0.113.9. This is the last message with the settings from before." + help},
		{SignInsOff, "", "web-1: sign-ins from a new address are not told any more", "Nobody is told any more when somebody signs in to web-1 from a new address. That was turned off in Settings." + help},
	} {
		if m := LastWord("web-1", test[0], test[1], begin); m.Title != test[2] || m.Text != test[3] || m.Kind != notify.Changed || m.Server != "web-1" {
			t.Errorf("%s: said %+v", test[0], m)
		}
	}
}

func judged(answers []answer) string {
	var out []string
	for _, a := range answers {
		word := map[verdict]string{unknown: "unknown", good: "good", bad: string(a.level), absent: "absent"}[a.is]
		if a.params.Reason != "" {
			word += " " + a.params.Reason
		}
		out = append(out, string(a.id)+"="+word)
	}
	return strings.Join(out, " ")
}

func TestLimits(t *testing.T) {
	at := func(d time.Duration) *time.Time { moment := begin.Add(d); return &moment }
	disk := func(free, total int64, holds ...string) Disk {
		return Disk{Holds: holds, FreeBytes: free, Total: total}
	}
	samples := func(from time.Duration, percent ...float64) (list []Sample) {
		for i, p := range percent {
			list = append(list, Sample{begin.Add(from + time.Duration(i)*time.Minute), p})
		}
		return list
	}
	full := []float64{95, 95, 95, 95, 95, 95, 95, 95, 95, 90, 95}
	peak := append(slices.Clone(full[:9]), 40, 95)
	for _, test := range []struct {
		name string
		got  []answer
		want string
	}{
		{"connections", judgeConnections([2]int{89, 100}, begin), "connections=good"},
		{"many connections", judgeConnections([2]int{90, 100}, begin), "connections=look"},
		{"nearly all connections", judgeConnections([2]int{97, 100}, begin), "connections=serious"},
		{"no limit known", judgeConnections([2]int{97, 0}, begin), ""},

		{"locks", judgeLocks(LockState{Percent: 74, Database: "shop", User: "app_shop"}, begin), "locks=good"},
		{"many locks", judgeLocks(LockState{Percent: 75}, begin), "locks=look"},
		{"nearly all locks", judgeLocks(LockState{Percent: 90}, begin), "locks=serious"},

		{"redis", judgeRedis(RedisState{Used: 89, Most: 100, Policy: "noeviction"}, begin), "redis_full=good redis_save=good"},
		{"full redis", judgeRedis(RedisState{Used: 90, Most: 100, Policy: "noeviction", CannotSave: true}, begin), "redis_full=look redis_save=serious"},
		{"full cache", judgeRedis(RedisState{Used: 100, Most: 100, Policy: "allkeys-lru"}, begin), "redis_full=good redis_save=good"},
		{"no limit", judgeRedis(RedisState{Used: 100}, begin), "redis_full=good redis_save=good"},

		{"one disk", judgeDisks([]Disk{disk(10<<30, 100<<30, HoldsSystem, HoldsBackups, HoldsDatabases)}, begin), "disk_databases=good disk_backups=absent disk_system=absent"},
		{"under a tenth", judgeDisks([]Disk{disk(99<<30, 1000<<30, HoldsDatabases)}, begin), "disk_databases=look disk_backups=absent disk_system=absent"},
		{"under a twentieth", judgeDisks([]Disk{disk(49<<30, 1000<<30, HoldsDatabases)}, begin), "disk_databases=serious disk_backups=absent disk_system=absent"},
		{"under 2 GB of 10", judgeDisks([]Disk{disk(2<<30-1, 10<<30, HoldsSystem)}, begin), "disk_databases=absent disk_backups=absent disk_system=look"},
		{"three disks", judgeDisks([]Disk{disk(50<<30, 100<<30, HoldsSystem), disk(1<<30, 100<<30, HoldsDatabases), disk(8<<30, 100<<30, HoldsBackups)}, begin), "disk_databases=serious disk_backups=look disk_system=good"},
		{"no disk is known", judgeDisks(nil, begin), "disk_databases=absent disk_backups=absent disk_system=absent"},

		{"memory", judgeMemory(samples(-10*time.Minute, full...), begin), "memory=look"},
		{"memory with a pause", judgeMemory(samples(-10*time.Minute, peak...), begin), "memory=good"},
		{"memory not long enough", judgeMemory(samples(-6*time.Minute, full[:7]...), begin), ""},
		{"no memory known", judgeMemory(nil, begin), ""},

		{"backup", judgeBackup(BackupState{NewestAt: at(-time.Hour)}, begin), "backup=good backup_outside=good"},
		{"failed", judgeBackup(BackupState{Failed: "disk_full"}, begin), "backup=look failed backup_outside=good"},
		{"incomplete", judgeBackup(BackupState{Incomplete: 1, Failed: "disk_full"}, begin), "backup=look incomplete backup_outside=good"},
		{"without Redis", judgeBackup(BackupState{Without: []string{"redis"}, Untested: true}, begin), "backup=look incomplete backup_outside=good"},
		{"not tested", judgeBackup(BackupState{Untested: true}, begin), "backup=note untested backup_outside=good"},
		{"a test that failed", judgeBackup(BackupState{TestFailed: true, Untested: true}, begin), "backup=look test_failed backup_outside=good"},
		{"a test that failed, and no backup", judgeBackup(BackupState{TestFailed: true, Failed: "disk_full"}, begin), "backup=look failed backup_outside=good"},
		{"one is made", judgeBackup(BackupState{Running: true}, begin), ""},
		{"late, and one is made", judgeBackup(BackupState{Running: true, Overdue: true, NewestAt: at(-40 * time.Hour)}, begin), "backup=look late backup_outside=good"},
		{"none", judgeBackup(BackupState{Overdue: true}, begin), "backup=look none backup_outside=good"},
		{"made by hand", judgeBackup(BackupState{Outside: 2}, begin), "backup=good backup_outside=note"},

		{"copy", judgeCopy(CopyState{Place: true, GoodAt: at(-29 * time.Hour)}, begin), "copy=good"},
		{"no copy", judgeCopy(CopyState{Place: true, Late: true, GoodAt: at(-49 * time.Hour)}, begin), "copy=look late"},
		{"failed copy", judgeCopy(CopyState{Place: true, Late: true, Failed: "sign_in"}, begin), "copy=look failed"},
		{"the next copy after a failed one", judgeCopy(CopyState{Place: true, Running: true, Failed: "no_connection"}, begin), ""},
		{"the next copy, and none for long", judgeCopy(CopyState{Place: true, Running: true, Late: true, Failed: "no_connection", GoodAt: at(-200 * time.Hour)}, begin), "copy=look failed"},
		{"the next copy after a good one", judgeCopy(CopyState{Place: true, Running: true, GoodAt: at(-24 * time.Hour)}, begin), "copy=good"},
		{"the first copy", judgeCopy(CopyState{Place: true, Running: true, Late: true}, begin), ""},
		{"no place for copies", judgeCopy(CopyState{Late: true}, begin), "copy=note none"},

		{"domain", judgeDomain(DomainState{CertificateUntil: begin.Add(22 * day)}, begin), "console_open=good certificate=good domain_token=good"},
		{"no certificate", judgeDomain(DomainState{}, begin), "console_open=good certificate=absent domain_token=good"},
		{"14 days", judgeDomain(DomainState{CertificateUntil: begin.Add(14 * day), CertificateEnding: true}, begin), "console_open=good certificate=look domain_token=good"},
		{"3 days", judgeDomain(DomainState{CertificateUntil: begin.Add(3 * day), CertificateEnding: true}, begin), "console_open=good certificate=serious domain_token=good"},
		{"over", judgeDomain(DomainState{CertificateUntil: begin.Add(-day), CertificateEnding: true}, begin), "console_open=good certificate=serious domain_token=good"},
		{"a certificate for another name", judgeDomain(DomainState{CertificateWrong: "other"}, begin), "console_open=good certificate=serious other domain_token=good"},
		{"no encryption", judgeDomain(DomainState{CertificateWrong: "no_tls"}, begin), "console_open=good certificate=serious no_tls domain_token=good"},
		{"nobody has answered", judgeDomain(DomainState{DoorUnknown: true, TokenUnknown: true, CertificateUnknown: true}, begin), "console_open=unknown certificate=unknown domain_token=unknown"},
		{"open to everybody", judgeDomain(DomainState{Open: true, TokenRefused: true}, begin), "console_open=serious certificate=absent domain_token=look"},

		{"updates", judgeUpdates(UpdateState{At: begin, Waiting: 2, Restart: true}, begin), "restart=look updates=look"},
		{"nothing waits", judgeUpdates(UpdateState{At: begin}, begin), "restart=good updates=good"},
		{"nobody looked for days", judgeUpdates(UpdateState{At: begin.Add(-4 * day), Waiting: 2}, begin), ""},
	} {
		if got := judged(test.got); got != test.want {
			t.Errorf("%s: %q, want %q", test.name, got, test.want)
		}
	}
}

func TestUpdatesWaitTwoWeeks(t *testing.T) {
	s := newServer(t)
	waiting := UpdateState{Waiting: 5, Security: 1, Restart: true}
	s.w.Facts.Updates = func(context.Context) (UpdateState, error) { waiting.At = s.now; return waiting, nil }
	hours := func(n int) {
		for range n {
			s.minutes(1)
			s.now = s.now.Add(time.Hour - Every)
		}
	}
	hours(3 * 24)
	s.told()
	hours(1)
	s.told("a: web-1: the server needs a restart")
	waiting.Restart = false
	hours(1)
	s.told("a: web-1: The server has restarted, and the updates are in use")
	hours(11*24 - 2)
	s.told()
	waiting.Waiting, waiting.Security = 41, 3 // the five are installed, and these came out today
	hours(1)
	if text := s.out.whole[0].Text; !strings.HasPrefix(text, "41 updates are waiting, 3 of them for security.\nThere have been updates to install since 28 December 2026, 12:00 UTC.\nWhat to do: ") {
		t.Errorf("said %q", text)
	}
	s.told("a: web-1: updates are waiting")
	waiting.Waiting = 0
	hours(1)
	s.told("a: web-1: The updates are installed")
	waiting.Waiting = 1
	hours(13 * 24)
	s.told()
}

func TestSignIns(t *testing.T) {
	s := newServer(t)
	log := []SignIn{{ID: 7, At: begin.Add(-time.Hour), Address: "192.0.2.1", OK: true, New: true}}
	s.w.Facts.SignIns = func(_ context.Context, after int64) (list []SignIn, newest int64, err error) {
		for _, one := range log {
			if one.ID > after {
				list = append(list, one)
			}
			newest = one.ID
		}
		return list, newest, nil
	}
	add := func(address string, ok, isNew bool) {
		log = append(log, SignIn{ID: log[len(log)-1].ID + 1, At: s.now, Address: address, OK: ok, New: isNew, Days: 30})
	}
	s.minutes(2)
	s.told() // what was before the first look is no news

	add("192.0.2.1", true, false)
	add("203.0.113.9", true, true)
	s.minutes(1)
	text := s.out.whole[0]
	s.told("a: web-1: a sign-in from a new address")
	if want := "Somebody signed in to the console from 203.0.113.9, which was not seen in the last 30 days.\nIt was on 28 December 2026, 12:02 UTC.\n" + wordsOf[NewAddress].help; text.Text != want || text.Serious {
		t.Errorf("said %q", text.Text)
	}
	if found := s.w.Findings(s.now, nil); len(found) != 1 || found[0].Level != Note {
		t.Errorf("found %+v", found)
	}
	s.minutes(5)
	add("2001:db8::1", true, true)
	s.minutes(1)
	s.told("a: web-1: a sign-in from a new address")
	s.minutes(25 * 60) // no reminder, and no word when it is long ago
	s.told()
	s.open()

	for range 9 {
		add("198.51.100.1", false, false)
	}
	s.minutes(1)
	s.told()
	add("198.51.100.1", false, false)
	s.minutes(1)
	if text := s.out.whole[0].Text; !strings.HasPrefix(text, "10 sign-ins to the console were refused within one hour.\nThe last one was on 29 December 2026, 13:10 UTC.\nWhat to do: ") {
		t.Errorf("said %q", text)
	}
	s.told("a: web-1: many refused sign-ins")
	// Whoever goes on more slowly is below the limit. Nobody is told that it has ended.
	for range 26 * 4 {
		add("198.51.100.1", false, false)
		s.minutes(15)
	}
	over := s.out.whole[0].Text
	s.told("a: web-1: For a day, fewer than ten sign-ins an hour were refused")
	if over != wordsOf[SignInsRefused].over || !strings.Contains(over, "whether somebody still tries") {
		t.Errorf("said %q", over)
	}

	s.settings.SignIns = false
	add("203.0.113.77", true, true)
	s.minutes(3)
	s.told()
	s.settings.SignIns = true
	s.minutes(3)
	s.told()
}

// Whoever stops at the code has the password. A slip of the owner, who then gets in, is
// no message, and a guesser is one.
func TestSomebodyHasThePassword(t *testing.T) {
	s := newServer(t)
	var log []SignIn
	read := func(_ context.Context, after int64) ([]SignIn, int64, error) {
		return log[min(int(after), len(log)):], int64(len(log)), nil
	}
	s.w.Facts.SignIns = read
	add := func(one SignIn) {
		one.ID, one.At = int64(len(log)+1), s.now
		log = append(log, one)
	}
	at := func(address string) SignIn { return SignIn{Address: address, Code: true} }
	add(SignIn{Address: "192.0.2.1", OK: true})
	s.minutes(1)

	add(at("192.0.2.1"))
	s.minutes(3)
	add(SignIn{Address: "192.0.2.1", OK: true})
	s.minutes(30)
	s.told()
	s.open()

	add(at("203.0.113.9"))
	s.minutes(1)
	add(SignIn{Address: "192.0.2.1", OK: true}) // the owner, and not from there
	s.minutes(4)
	s.told()
	s.minutes(1)
	text := s.out.whole[0]
	s.told("a: web-1: somebody has your password")
	if want := "Somebody typed your right password and did not get past the code.\nIt was on 28 December 2026, 12:34 UTC.\n" + wordsOf[PasswordKnown].help; text.Text != want || text.Serious {
		t.Errorf("said %q", text.Text)
	}
	if found := s.w.Findings(s.now, nil); len(found) != 1 || found[0].Level != Look || found[0].Params.Address != "203.0.113.9" || found[0].Params.Count != 1 {
		t.Errorf("found %+v", found)
	}
	for range 8 { // four an hour is what the brake lets through
		s.minutes(15)
		add(at("203.0.113.9"))
	}
	s.minutes(20)
	s.restart()
	s.w.Facts.SignIns = read
	s.minutes(23 * 60)
	s.told()
	s.open(PasswordKnown)
	s.minutes(3 * 60)
	s.told("a: web-1: Nobody was stopped at the code for a day")
	s.open()
}

// The mail server is away for the two hours in which it happens. That nobody tries any more
// does not mean that he forgot the password.
func TestSomebodyHasThePasswordWhileAPlaceIsAway(t *testing.T) {
	s := newServer(t)
	log := []SignIn{{ID: 1, At: begin, Address: "192.0.2.1", OK: true}}
	s.w.Facts.SignIns = func(_ context.Context, after int64) ([]SignIn, int64, error) {
		return log[min(int(after), len(log)):], int64(len(log)), nil
	}
	s.out.refuse["a"] = notify.NoConnection
	s.minutes(1)
	log = append(log, SignIn{ID: 2, At: s.now, Address: "203.0.113.9", Code: true})
	s.minutes(2 * 60)
	s.told()
	s.open(MessagesFail, PasswordKnown)
	delete(s.out.refuse, "a")
	s.minutes(61)
	text := s.out.whole[0].Text
	s.told("a: web-1: somebody has your password")
	if !strings.Contains(text, "\nIt was on 28 December 2026, 12:01 UTC.\n") {
		t.Errorf("said %q", text)
	}
	s.minutes(24 * 60)
	s.told("a: web-1: Nobody was stopped at the code for a day")
}

// A certificate is told three weeks before its end, and a copy days after the last one. The
// day on which that began is not the one that the owner has to know.
func TestACertificateAndALateCopyNameTheirDay(t *testing.T) {
	s := newServer(t)
	end, last := begin.Add(2*day), begin.Add(-8*day)
	s.w.Facts.Domain = func(context.Context) (DomainState, error) {
		return DomainState{CertificateUntil: end, CertificateEnding: true}, nil
	}
	s.w.Facts.Copy = func(context.Context) (CopyState, error) {
		return CopyState{Place: true, Late: true, GoodAt: &last}, nil
	}
	said := func(want ...string) {
		t.Helper()
		text := s.out.whole[len(s.out.whole)-1].Text
		for _, one := range want {
			if !strings.Contains(text, one) {
				t.Errorf("said %q, want %q", text, one)
			}
		}
		if strings.Contains(text, "Since ") {
			t.Errorf("said %q", text)
		}
	}
	s.minutes(1)
	said("no newer one is in use. Programs that check it then refuse to connect.\nIt runs out on 30 December 2026, 12:00 UTC.\n")
	s.minutes(60)
	said("The newest backups have no copy outside of this server.\nThe last copy arrived on 20 December 2026, 12:00 UTC.\n")
	s.minutes(3 * 24 * 60)
	said("The certificate of the databases has run out. Programs that check it refuse to connect.\nIt ran out on 30 December 2026, 12:00 UTC.\n", "The last copy arrived on 20 December 2026, 12:00 UTC.")
}

// The day on which the last backup was made decides what an owner restores. A check counts
// only later than that.
func TestALateBackupNamesTheLastOne(t *testing.T) {
	s := newServer(t)
	last := begin.Add(-36 * time.Hour)
	s.w.Facts.Backup = func(context.Context) (BackupState, error) { return BackupState{Overdue: true, NewestAt: &last}, nil }
	s.minutes(1)
	if text := s.out.whole[0].Text; !strings.HasPrefix(text, "There has been no backup for 36 hours.\nThe last one is from 27 December 2026, 00:00 UTC.\nWhat to do: ") {
		t.Errorf("said %q", text)
	}
	s.told("a: web-1: there is no new backup")
	s.minutes(24 * 60)
	if text := s.out.whole[0].Text; !strings.HasPrefix(text, "There has been no backup for 2 days.\nThe last one is from 27 December 2026, 00:00 UTC.\n") {
		t.Errorf("said %q", text)
	}
}

// Somebody who goes on and on does not hide behind the newest tries.
func TestSomebodyWithThePasswordGoesOnAndOn(t *testing.T) {
	s := newServer(t)
	id := int64(1)
	s.w.Facts.SignIns = func(context.Context, int64) (list []SignIn, newest int64, err error) {
		for range 12 { // more than 64 in five minutes are not remembered by the sign-in
			id++
			list = append(list, SignIn{ID: id, At: s.now, Address: "203.0.113.9", Code: true})
		}
		return list, id, nil
	}
	s.minutes(6)
	s.told("a: web-1: many refused sign-ins")
	s.minutes(1)
	s.told("a: web-1: somebody has your password")
	s.minutes(3 * 60)
	s.told()
	s.open(PasswordKnown, SignInsRefused)
}

// The owner heard that there is no copy, and sets up a place. While the first one is on its
// way nobody needs to hear the same again.
func TestTheFirstCopyIsOnItsWay(t *testing.T) {
	s := newServer(t)
	copied := CopyState{Late: true}
	s.w.Facts.Copy = func(context.Context) (CopyState, error) { return copied, nil }
	s.minutes(60)
	s.told("a: web-1: the backups have no copy outside of this server")
	copied = CopyState{Place: true, Late: true, Running: true}
	s.minutes(60)
	s.told()
	copied = CopyState{Place: true, GoodAt: &s.now}
	s.minutes(1)
	s.told()
	s.open()
}

// A copy that a short trouble or an update has ended is made some minutes later.
func TestACopyThatIsTriedAgain(t *testing.T) {
	s := newServer(t)
	var copied CopyState
	s.w.Facts.Copy = func(context.Context) (CopyState, error) { return copied, nil }
	bad, next, well := CopyState{Place: true, Failed: "no_connection"}, CopyState{Place: true, Failed: "no_connection", Running: true}, CopyState{Place: true}
	during := func(minutes int, now CopyState) { copied = now; s.minutes(minutes) }

	during(5, bad)
	during(1, next)
	during(10, well)
	s.told()
	s.open()

	// The storage is away, and a backup every hour begins with a new first try.
	for range 4 {
		during(1, next)
		during(5, bad)
		during(1, next)
		during(30, bad)
		during(1, next)
		during(22, bad)
	}
	s.told("a: web-1: the backups have no copy outside of this server")
	during(30, next) // it takes long, and nobody knows yet
	s.told()
	s.open(Copy)
	during(1, well)
	s.told("a: web-1: The newest backup has a copy outside of this server again")
}

// With several backups a day the next one is not tested. That is no all-clear.
func TestARestoreTestThatFailed(t *testing.T) {
	s := newServer(t)
	backup := BackupState{Incomplete: 1, Failed: "restore_test_failed", TestFailed: true}
	s.w.Facts.Backup = func(context.Context) (BackupState, error) { return backup, nil }
	s.minutes(60)
	s.told("a: web-1: the last backup is not complete")
	backup = BackupState{TestFailed: true}
	s.minutes(22 * 60)
	s.told()
	s.open(Backup)
	s.minutes(2 * 60)
	s.told("a: web-1: still: the last restore test failed")
	backup = BackupState{}
	s.minutes(1)
	s.told("a: web-1: The backups work again")
}

// The title names the thing, and never another one.
func TestTitles(t *testing.T) {
	var findings []Finding
	for _, id := range IDs() {
		if id != Backup {
			findings = append(findings, Finding{ID: id})
		}
	}
	for _, reason := range []string{BackupNone, BackupLate, BackupIncomplete, BackupUntested, BackupFailed, BackupTestFailed} {
		findings = append(findings, Finding{ID: Backup, Params: Params{Reason: reason}})
	}
	seen := map[string]bool{}
	for _, f := range findings {
		title := short(f)
		if title == "" || title == "something needs a look" || seen[title] {
			t.Errorf("%s %s has the title %q", f.ID, f.Params.Reason, title)
		}
		seen[title] = true
	}
	if got := short(Finding{ID: Backup, Params: Params{Reason: BackupUntested}}); got != "the last backup was not tested" {
		t.Errorf("a server without room for the test is told %q", got)
	}
}

func TestStateOfAnotherVersion(t *testing.T) {
	w, err := New([]byte(`{"entries":{"from_the_future":{"counts":true},"redis_down":{"counts":true,"looks":3,"level":"serious"},"postgres_down":null},"ways":{"a":{"told":{"from_the_future":{"level":"look"}}},"b":null}}`))
	if err != nil {
		t.Fatal(err)
	}
	if found := w.Findings(begin, nil); len(found) != 1 || found[0].ID != RedisDown {
		t.Errorf("found %+v", found)
	}
	if w, err := New([]byte(`{"entries":7}`)); err == nil || len(w.Findings(begin, nil)) != 0 {
		t.Errorf("a broken state: %v", err)
	}
}

func TestSentences(t *testing.T) {
	raw, err := os.ReadFile("testdata/sentences.json")
	if err != nil {
		t.Fatal(err)
	}
	var file struct {
		Now       time.Time
		Sentences []struct {
			ID     ID
			Params Params
			Text   string
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	shown, reasons := map[ID]bool{}, map[string]bool{}
	for _, one := range file.Sentences {
		shown[one.ID], reasons[string(one.ID)+" "+one.Params.Reason] = true, true
		finding := Finding{ID: one.ID, Params: one.Params}
		if got := Sentence(finding, file.Now); got != one.Text {
			t.Errorf("%s: %q, want %q", one.ID, got, one.Text)
		}
		if w := wordsFor(finding); w.help == "" || w.because == nil && wordsOf[one.ID].because != nil && w.short == "" {
			t.Errorf("%s with %q lacks words", one.ID, one.Params.Reason)
		}
		if short(finding) == "" {
			t.Errorf("%s has no title", one.ID)
		}
	}
	for _, id := range IDs() {
		w, known := wordsOf[id]
		for reason := range w.because {
			if !reasons[string(id)+" "+reason] {
				t.Errorf("%s with %q is not in the file", id, reason)
			}
		}
		if !known || !shown[id] || w.help == "" || (w.over == "") != (id == NewAddress) {
			t.Errorf("%s lacks words", id)
		}
	}
	if len(wordsOf) != len(rules) {
		t.Errorf("%d words for %d checks", len(wordsOf), len(rules))
	}
}
