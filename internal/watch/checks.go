package watch

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"time"
)

// lookTime bounds one look. The questions are asked at the same time.
const lookTime = 20 * time.Second

// The limits. The owner sets none of them.
const (
	lowDiskPercent   = 10
	lowDiskBytes     = 2 << 30
	fullDiskPercent  = 5
	manyConnections  = 90 // percent, as on the page Activity
	allConnections   = 97
	manyLocks        = 75 // percent; the page Activity names who holds them from 50 on
	allLocks         = 90
	fullMemory       = 90 // percent
	memoryTime       = 10 * time.Minute
	fullRedis        = 90 // percent
	certificateSoon  = 3
	careStateLife    = 3 * day // the job looks once a day
	refusedSignIns   = 10
	refusedWithin    = time.Hour
	newAddressLife   = day
	codeTime         = 5 * time.Minute // for a good code after a wrong one, as auth.CodeTime
	maxRefused       = 200
	maxNewAddresses  = 20
	undeliveredTries = 3
	BackupLate       = "late"
	BackupNone       = "none"
	BackupIncomplete = "incomplete"
	BackupUntested   = "untested"
	BackupFailed     = "failed"
	BackupTestFailed = "test_failed"
	CopyFailed       = "failed"
	CopyLate         = "late"
	CopyNone         = "none"
	SettingsLost     = "settings"
	policyNoEviction = "noeviction"
	HoldsDatabases   = "databases"
	HoldsBackups     = "backups"
	HoldsSystem      = "system"
	markNewAddress   = "sign-in "
	markStopped      = "stopped"
	markOther        = "other program"
)

// Facts are the questions. One that is nil has no answer here, and an error means that
// nobody can tell now, except for the services: they do not answer then.
type Facts struct {
	Records, Postgres, PgBouncer, Redis, PgAdmin, RedisInsight func(ctx context.Context) error

	// Connections of PostgreSQL. most is what websites can have, without the reserved ones.
	Connections func(ctx context.Context) (used, most int, err error)
	Locks       func(ctx context.Context) (LockState, error)
	RedisState  func(ctx context.Context) (RedisState, error)
	Disks       func(ctx context.Context) ([]Disk, error)
	Memory      func(ctx context.Context) ([]Sample, error)
	Backup      func(ctx context.Context) (BackupState, error)
	Copy        func(ctx context.Context) (CopyState, error)
	Domain      func(ctx context.Context) (DomainState, error)
	Updates     func(ctx context.Context) (UpdateState, error)
	// SignIns are the ones after an entry of the audit log, oldest first, and the newest
	// entry there is. Without an entry yet, after is 0 and only the newest one counts.
	SignIns func(ctx context.Context, after int64) (list []SignIn, newest int64, err error)
}

// LockState is how much of the room is taken that PostgreSQL has for the locks of all
// databases together, and who holds the most.
type LockState struct {
	Percent        int
	Database, User string
}

type RedisState struct {
	Used, Most int64 // bytes; Most is 0 without a limit
	Policy     string
	CannotSave bool
}

// Disk is one that holds something the server cannot do without.
type Disk struct {
	Holds            []string
	FreeBytes, Total int64
}

// Sample is the used memory of one moment, in percent.
type Sample struct {
	At      time.Time
	Percent float64
}

type BackupState struct {
	Running    bool
	Overdue    bool
	NewestAt   *time.Time
	Incomplete int      // databases without a good dump in the newest one
	Without    []string // what else it has no good copy of: redis, records
	Untested   bool     // there was too little room or memory for its test
	Failed     string   // code of the last run
	TestFailed bool     // the last restore test, also when newer backups had none
	Outside    int      // databases that somebody made by hand, which its file is without
}

type CopyState struct {
	Place   bool // there is one where copies go
	Running bool // one is on its way
	Failed  string
	Late    bool       // the newest backup outside of this server is too old
	GoodAt  *time.Time // the last copy that arrived
}

// DomainState is what the last look at the domain found.
type DomainState struct {
	Open              bool      // the console answers without another sign-in in front of it
	TokenRefused      bool      // so the next renewal fails
	CertificateUntil  time.Time // of the one that the databases show, or zero
	CertificateEnding bool      // a newer one should be in use long ago
	CertificateWrong  string    // why programs refuse the one that is shown: other, no_tls
	// Nobody has answered since the start of the console, so nothing is known about it.
	DoorUnknown, TokenUnknown, CertificateUnknown bool
}

type UpdateState struct {
	At                time.Time // when somebody looked for them
	Waiting, Security int
	Restart           bool
}

type SignIn struct {
	ID      int64
	At      time.Time
	Address string
	OK      bool
	// Code says that the password was right and no good code followed.
	Code bool
	// New says that nobody signed in from there for so many days.
	New  bool
	Days int
}

// signIns is what is remembered of them between two looks.
type signIns struct {
	Last    int64       `json:"last"`
	Begun   bool        `json:"begun"`
	Refused []time.Time `json:"refused,omitempty"`
	New     []newSignIn `json:"new,omitempty"`
	// Known are those who had the right password and stopped at the code.
	Known []newSignIn `json:"known,omitempty"`
}

type newSignIn struct {
	ID      int64     `json:"id"`
	At      time.Time `json:"at"`
	Address string    `json:"address"`
	Days    int       `json:"days,omitempty"`
}

// question asks for one fact, which can answer several checks. The function that it
// returns runs under the lock. Nil means that nobody can tell.
type question struct {
	name  string
	every time.Duration // 0 is at each look
	ask   func(ctx context.Context, f *Facts, now time.Time, after int64) func(*state, time.Time) []answer
}

var questions = []question{
	service("records", RecordsDown, func(f *Facts) func(context.Context) error { return f.Records }),
	service("postgres", PostgresDown, func(f *Facts) func(context.Context) error { return f.Postgres }),
	service("pgbouncer", PgBouncerDown, func(f *Facts) func(context.Context) error { return f.PgBouncer }),
	service("redis", RedisDown, func(f *Facts) func(context.Context) error { return f.Redis }),
	service("pgadmin", PgAdminDown, func(f *Facts) func(context.Context) error { return f.PgAdmin }),
	service("redis_insight", RedisInsightDown, func(f *Facts) func(context.Context) error { return f.RedisInsight }),
	fact("connections", 0, func(f *Facts) func(context.Context) ([2]int, error) {
		if f.Connections == nil {
			return nil
		}
		return func(ctx context.Context) ([2]int, error) {
			used, most, err := f.Connections(ctx)
			return [2]int{used, most}, err
		}
	}, judgeConnections, Connections),
	fact("locks", 0, func(f *Facts) func(context.Context) (LockState, error) { return f.Locks }, judgeLocks, Locks),
	fact("redis_state", 0, func(f *Facts) func(context.Context) (RedisState, error) { return f.RedisState }, judgeRedis, RedisFull, RedisSave),
	fact("disks", 0, func(f *Facts) func(context.Context) ([]Disk, error) { return f.Disks }, judgeDisks, DiskDatabases, DiskBackups, DiskSystem),
	fact("memory", 0, func(f *Facts) func(context.Context) ([]Sample, error) { return f.Memory }, judgeMemory, Memory),
	fact("backup", 0, func(f *Facts) func(context.Context) (BackupState, error) { return f.Backup }, judgeBackup, Backup, BackupOutside),
	fact("copy", 0, func(f *Facts) func(context.Context) (CopyState, error) { return f.Copy }, judgeCopy, Copy),
	fact("domain", 0, func(f *Facts) func(context.Context) (DomainState, error) { return f.Domain }, judgeDomain, ConsoleOpen, CertificateEnds, DomainToken),
	fact("updates", 0, func(f *Facts) func(context.Context) (UpdateState, error) { return f.Updates }, judgeUpdates, RestartNeeded, UpdatesWait),
	{name: "sign_ins", ask: askSignIns},
}

// reasonOf is why something that runs let nobody in (platform.Refusal), or empty.
func reasonOf(err error) string {
	var refusal interface{ StatusReason() string }
	if errors.As(err, &refusal) {
		return refusal.StatusReason()
	}
	return ""
}

// holderOf is the account of this server that another program with the port of the service
// runs as.
func holderOf(err error) string {
	var held interface{ HeldBy() string }
	if errors.As(err, &held) {
		return held.HeldBy()
	}
	return ""
}

// service asks whether something answers.
func service(name string, id ID, of func(*Facts) func(context.Context) error) question {
	return question{name: name, ask: func(ctx context.Context, f *Facts, _ time.Time, _ int64) func(*state, time.Time) []answer {
		ping := of(f)
		if ping == nil {
			return nil
		}
		a := answer{id: id, is: good}
		if err := ping(ctx); errors.Is(err, ErrNotSetUp) {
			a.is = absent
		} else if err != nil {
			a.is, a.level, a.params = bad, levelOf(id), Params{Reason: reasonOf(err), Account: holderOf(err)}
			switch a.params.Reason {
			case "":
				a.mark = markStopped // worse than a refusal, so it is told also after one
			case reasonOther:
				a.mark = markOther // somebody may be after passwords, so it is told also after a stop
			}
		}
		return func(*state, time.Time) []answer { return []answer{a} }
	}}
}

// fact asks for a number or a state and lets judge say what it means. ids are the checks
// that go away when this server does not have it.
func fact[T any](name string, every time.Duration, of func(*Facts) func(context.Context) (T, error), judge func(T, time.Time) []answer, ids ...ID) question {
	return question{name: name, every: every, ask: func(ctx context.Context, f *Facts, now time.Time, _ int64) func(*state, time.Time) []answer {
		read := of(f)
		if read == nil {
			return nil
		}
		value, err := read(ctx)
		var answers []answer
		switch {
		case errors.Is(err, ErrNotSetUp):
			for _, id := range ids {
				answers = append(answers, answer{id: id, is: absent})
			}
		case err != nil:
			return nil
		default:
			answers = judge(value, now)
		}
		return func(*state, time.Time) []answer { return answers }
	}}
}

func judgeConnections(n [2]int, _ time.Time) []answer {
	used, most := n[0], n[1]
	if most <= 0 {
		return nil
	}
	percent := used * 100 / most
	a := answer{id: Connections, is: good}
	if percent >= manyConnections {
		a.is, a.level, a.params = bad, Look, Params{Percent: percent, Used: used, Most: most}
		if percent >= allConnections {
			a.level = Serious
		}
	}
	return []answer{a}
}

func judgeLocks(l LockState, _ time.Time) []answer {
	a := answer{id: Locks, is: good}
	if l.Percent >= manyLocks {
		a.is, a.level, a.params = bad, Look, Params{Percent: min(l.Percent, 100), Database: l.Database, User: l.User}
		if l.Percent >= allLocks {
			a.level = Serious
		}
	}
	return []answer{a}
}

// judgeRedis does not mind a full Redis that makes room by itself: a cache is meant to be
// full. One that refuses to store more is a fault.
func judgeRedis(r RedisState, _ time.Time) []answer {
	full, save := answer{id: RedisFull, is: good}, answer{id: RedisSave, is: good}
	if r.Most > 0 && (r.Policy == policyNoEviction || r.Policy == "") {
		if percent := int(r.Used * 100 / r.Most); percent >= fullRedis {
			full.is, full.level, full.params = bad, Look, Params{Percent: min(percent, 100)}
		}
	}
	if r.CannotSave {
		save.is, save.level = bad, Serious
	}
	return []answer{full, save}
}

// judgeDisks says something about each disk once, under the name of the most important
// thing on it.
func judgeDisks(disks []Disk, _ time.Time) []answer {
	named := []struct {
		id    ID
		holds string
	}{{DiskDatabases, HoldsDatabases}, {DiskBackups, HoldsBackups}, {DiskSystem, HoldsSystem}}
	answers := make([]answer, 0, len(named))
	done := map[int]bool{}
	for _, name := range named {
		at := slices.IndexFunc(disks, func(d Disk) bool { return slices.Contains(d.Holds, name.holds) })
		a := answer{id: name.id, is: good}
		if at < 0 || done[at] || disks[at].Total <= 0 {
			// Not here, or a part of the disk above.
			a.is = absent
			answers = append(answers, a)
			continue
		}
		done[at] = true
		d := disks[at]
		free := max(0, d.FreeBytes)
		percent := float64(free) * 100 / float64(d.Total)
		if percent < lowDiskPercent || free < lowDiskBytes {
			a.is, a.level, a.params = bad, Look, Params{Percent: int(percent), Bytes: free, Holds: d.Holds}
			if percent < fullDiskPercent {
				a.level = Serious
			}
		}
		answers = append(answers, a)
	}
	return answers
}

// judgeMemory wants ten minutes without a break. A restart of the console forgets the
// minutes before it.
func judgeMemory(samples []Sample, now time.Time) []answer {
	from := now.Add(-memoryTime)
	oldest, least, seen := now, 100.0, 0
	for _, s := range samples {
		if s.At.Before(from) || s.At.After(now) {
			continue
		}
		seen++
		least = min(least, s.Percent)
		if s.At.Before(oldest) {
			oldest = s.At
		}
	}
	switch {
	case seen == 0:
		return nil
	case least < fullMemory:
		return []answer{{id: Memory, is: good}}
	case oldest.Sub(from) > Every:
		return nil
	}
	return []answer{{id: Memory, is: bad, level: Look, params: Params{Percent: int(least)}}}
}

func judgeBackup(b BackupState, _ time.Time) []answer {
	a := answer{id: Backup, is: bad, level: Look}
	switch {
	case b.Overdue && b.NewestAt == nil:
		a.params.Reason = BackupNone
	case b.Overdue:
		a.params.Reason, a.params.At = BackupLate, b.NewestAt
	case b.Running:
		return nil // it says more when it has ended
	case b.Incomplete > 0 || len(b.Without) > 0:
		a.params.Reason, a.params.Count, a.params.Holds = BackupIncomplete, b.Incomplete, b.Without
	case b.Failed != "":
		a.params.Reason = BackupFailed
	case b.TestFailed: // a newer backup without a test proves nothing
		a.params.Reason = BackupTestFailed
	case b.Untested: // on a small server that never changes, and the backup is there
		a.level, a.params.Reason = Note, BackupUntested
	default:
		a = answer{id: Backup, is: good}
	}
	outside := answer{id: BackupOutside, is: good}
	if b.Outside > 0 {
		outside.is, outside.level, outside.params = bad, Note, Params{Count: b.Outside}
	}
	return []answer{a, outside}
}

// judgeCopy does not call it a fault that no copy is made: that is a choice of the owner,
// who hears of it once.
func judgeCopy(c CopyState, _ time.Time) []answer {
	a := answer{id: Copy, is: good}
	switch {
	case c.Running && (c.GoodAt == nil || c.Failed != "" && !c.Late):
		return nil // the first one, or the next after a failure: it says more when it has ended
	case c.Failed != "":
		a.is, a.level, a.params = bad, Look, Params{Reason: CopyFailed, At: c.GoodAt}
	case c.Late && c.Place:
		a.is, a.level, a.params = bad, Look, Params{Reason: CopyLate, At: c.GoodAt}
	case c.Late:
		a.is, a.level, a.params = bad, Note, Params{Reason: CopyNone}
	}
	return []answer{a}
}

func judgeDomain(d DomainState, now time.Time) []answer {
	open, ends, token := answer{id: ConsoleOpen, is: good}, answer{id: CertificateEnds, is: good}, answer{id: DomainToken, is: good}
	switch {
	case d.DoorUnknown:
		open.is = unknown
	case d.Open:
		open.is, open.level = bad, Serious
	}
	switch {
	case d.TokenUnknown:
		token.is = unknown
	case d.TokenRefused:
		token.is, token.level = bad, Look
	}
	switch until := d.CertificateUntil; {
	case d.CertificateUnknown:
		ends.is = unknown
	case d.CertificateWrong != "":
		ends.is, ends.level, ends.params = bad, Serious, Params{Reason: d.CertificateWrong}
	case until.IsZero():
		ends.is = absent
	case d.CertificateEnding:
		left := until.Sub(now)
		ends.is, ends.level, ends.params = bad, Look, Params{Count: max(0, int(left/day)), At: &until}
		if left <= certificateSoon*day {
			ends.level = Serious
		}
	}
	return []answer{open, ends, token}
}

func judgeUpdates(u UpdateState, now time.Time) []answer {
	if now.Sub(u.At) > careStateLife {
		return nil
	}
	restart, updates := answer{id: RestartNeeded, is: good}, answer{id: UpdatesWait, is: good}
	if u.Restart {
		restart.is, restart.level = bad, Look
	}
	if u.Waiting > 0 {
		updates.is, updates.level, updates.params = bad, Look, Params{Count: u.Waiting, Security: u.Security}
	}
	return []answer{restart, updates}
}

func askSignIns(ctx context.Context, f *Facts, _ time.Time, after int64) func(*state, time.Time) []answer {
	if f.SignIns == nil {
		return nil
	}
	list, newest, err := f.SignIns(ctx, after)
	if err != nil {
		return nil
	}
	return func(s *state, now time.Time) []answer { return s.SignIns.take(list, newest, now) }
}

func (s *signIns) take(list []SignIn, newest int64, now time.Time) []answer {
	// What happened before the first look is no news, and neither is what comes with the
	// records of another server.
	if s.Begun {
		for _, one := range list {
			switch {
			case now.Sub(one.At) > newAddressLife || one.At.Sub(now) > newAddressLife:
			case !one.OK:
				s.Refused = append(s.Refused, one.At)
				if one.Code {
					s.Known = append(s.Known, newSignIn{ID: one.ID, At: one.At, Address: one.Address})
				}
			default:
				// A wrong code just before it was a slip of the owner, who got in now.
				s.Known = slices.DeleteFunc(s.Known, func(n newSignIn) bool { return n.Address == one.Address && one.At.Sub(n.At) <= codeTime })
				if one.New && !slices.ContainsFunc(s.New, func(n newSignIn) bool { return n.Address == one.Address }) {
					s.New = append(s.New, newSignIn{ID: one.ID, At: one.At, Address: one.Address, Days: one.Days})
				}
			}
		}
	}
	s.Begun, s.Last = true, newest
	s.Refused = slices.DeleteFunc(s.Refused, func(at time.Time) bool { return now.Sub(at) > refusedWithin })
	s.Refused = s.Refused[max(0, len(s.Refused)-maxRefused):]
	s.New = slices.DeleteFunc(s.New, func(n newSignIn) bool { return now.Sub(n.At) > newAddressLife })
	s.New = s.New[max(0, len(s.New)-maxNewAddresses):]
	s.Known = slices.DeleteFunc(s.Known, func(n newSignIn) bool { return now.Sub(n.At) > refusedWithin })
	// So many do not come within codeTime. With fewer places, somebody who goes on and on
	// would push out each one before it is old enough to count.
	s.Known = s.Known[max(0, len(s.Known)-maxRefused):]

	known, refused, address := answer{id: PasswordKnown, is: good}, answer{id: SignInsRefused, is: good}, answer{id: NewAddress, is: good}
	for _, one := range s.Known {
		if now.Sub(one.At) >= codeTime { // the owner may still get in after a younger one
			at := one.At.UTC()
			known.is, known.level, known.params = bad, Look, Params{Address: one.Address, At: &at, Count: known.params.Count + 1}
		}
	}
	if n := len(s.Refused); n >= refusedSignIns {
		last := s.Refused[n-1].UTC()
		refused.is, refused.level, refused.params = bad, Look, Params{Count: n, At: &last}
	}
	if n := len(s.New); n > 0 {
		last := s.New[n-1]
		at := last.At.UTC()
		address.is, address.level, address.mark = bad, Note, markNewAddress+strconv.FormatInt(last.ID, 10)
		address.params = Params{Address: last.Address, At: &at, Count: n, Days: last.Days}
	}
	return []answer{known, refused, address}
}
