package backupwork

import (
	"encoding/json"
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// ScheduleFile belongs to the console. It is there when the owner has chosen something.
	ScheduleFile = "/var/lib/redgres/backup-schedule.json"
	// TimerFile is there when automatic backups are set up, TimerOn unless root has turned
	// the timer off.
	TimerFile = "/etc/systemd/system/redgres-backup.timer"
	TimerOn   = "/etc/systemd/system/timers.target.wants/redgres-backup.timer"

	// MaxKeepDays is the most that the owner can choose.
	MaxKeepDays = 365
	// scheduleGrace is how long a backup may take from its moment until it is there. It
	// can wait hours for a restore.
	scheduleGrace = 12 * time.Hour
)

// WeekDays are the days of a schedule, in their order.
var WeekDays = []string{"mon", "tue", "wed", "thu", "fri", "sat", "sun"}

// halfHours keeps to what the timer can do: it fires every half hour.
var halfHours = regexp.MustCompile(`^([01][0-9]|2[0-3]):[03]0$`)

// Schedule is when this server backs itself up, as the owner chose it (ADR-027). Its
// moments are in the time zone of the server.
type Schedule struct {
	Enabled bool     `json:"enabled"`
	Days    []string `json:"days"`
	Time    string   `json:"time"`
	// KeepDays is how many days with a backup stay. 0 leaves that to the settings file.
	KeepDays int `json:"keep_days"`
	// Since is when the days or the time were chosen. Nothing before it is made up for.
	Since time.Time `json:"since"`
}

// DefaultSchedule holds until the owner chooses something.
func DefaultSchedule() Schedule {
	return Schedule{Enabled: true, Days: slices.Clone(WeekDays), Time: "02:30"}
}

// ReadSchedule returns what stands in ScheduleFile; raw and err come from reading it. With
// an error it is the default, and no old backup may go: nobody knows for how long the
// owner wants them.
func ReadSchedule(raw []byte, err error) (Schedule, error) {
	schedule := DefaultSchedule()
	if errors.Is(err, fs.ErrNotExist) {
		return schedule, nil
	}
	var chosen Schedule
	if err == nil && json.Unmarshal(raw, &chosen) != nil {
		// The reason of the decoder would repeat what is in the file.
		err = errors.New("it is not a schedule")
	}
	if err == nil {
		if field := chosen.Invalid(); field != "" {
			err = errors.New(field + " is not valid")
		}
	}
	if err != nil {
		schedule.KeepDays = MaxKeepDays
		return schedule, err
	}
	return chosen, nil
}

// Invalid returns the name of the first field that the owner cannot have chosen, or "".
// The days stay also when the schedule is off, so that it can be turned on again as it was.
func (s Schedule) Invalid() string {
	switch {
	case len(s.Days) == 0 || !slices.Equal(s.Days, InOrder(s.Days)):
		return "days"
	case !halfHours.MatchString(s.Time):
		return "time"
	case s.KeepDays < 0 || s.KeepDays > MaxKeepDays:
		return "keep_days"
	}
	return ""
}

// InOrder returns days in the order of the week, or nil when one is none or is there twice.
func InOrder(days []string) []string {
	var ordered []string
	for _, day := range WeekDays {
		if slices.Contains(days, day) {
			ordered = append(ordered, day)
		}
	}
	if len(ordered) != len(days) {
		return nil
	}
	return ordered
}

// on returns the moment of the schedule on the date of t, moved by some days. Where the
// clock jumps over that time, it is an hour before or after: every date has one moment.
func (s Schedule) on(t time.Time, days int) (at time.Time, chosen bool) {
	clock, err := time.Parse("15:04", s.Time)
	if err != nil || !s.Enabled {
		return time.Time{}, false
	}
	at = time.Date(t.Year(), t.Month(), t.Day()+days, clock.Hour(), clock.Minute(), 0, 0, t.Location())
	date := time.Date(t.Year(), t.Month(), t.Day()+days, 12, 0, 0, 0, t.Location())
	if at.Day() != date.Day() { // the clock jumps at midnight, and this is the other side of it
		at = at.Add(time.Hour * time.Duration(date.Compare(at)))
	}
	return at, slices.Contains(s.Days, WeekDays[(date.Weekday()+6)%7])
}

// Next returns the first moment after t, or the zero time when there is none. The dates
// are those of the time zone of t.
func (s Schedule) Next(t time.Time) time.Time {
	for days := 0; days <= 7; days++ {
		if at, chosen := s.on(t, days); chosen && at.After(t) {
			return at
		}
	}
	return time.Time{}
}

// last returns the last moment that is not after t, or the zero time.
func (s Schedule) last(t time.Time) time.Time {
	for days := 0; days <= 7; days++ {
		if at, chosen := s.on(t, -days); chosen && !at.After(t) {
			return at
		}
	}
	return time.Time{}
}

// Due reports whether an automatic backup has to begin. served is until when it is known
// what became of them.
func (s Schedule) Due(now, served time.Time) bool {
	return s.missed(s.last(now), served, now)
}

// Overdue reports whether there should be a newer backup than the one of newest. Without
// any, newest is since when there could be one.
func (s Schedule) Overdue(now, newest time.Time) bool {
	return s.missed(s.last(now.Add(-scheduleGrace)), newest, now)
}

func (s Schedule) missed(at, served, now time.Time) bool {
	for _, known := range []time.Time{served, s.Since} {
		// One that is still to come was written while the clock was wrong. Believing it
		// would end the backups until then.
		if !known.After(now) && !at.After(known) {
			return false
		}
	}
	return !at.IsZero()
}

// SameMoments reports whether both begin their backups at the same times.
func (s Schedule) SameMoments(other Schedule) bool {
	return s.Enabled == other.Enabled && s.Time == other.Time && slices.Equal(s.Days, other.Days)
}

// String says it in words, for the audit log and the terminal.
func (s Schedule) String() string {
	if !s.Enabled {
		return "off"
	}
	names := make([]string, len(s.Days))
	for i, day := range s.Days {
		names[i] = strings.ToUpper(day[:1]) + day[1:]
	}
	days := strings.Join(names, ", ")
	if len(s.Days) == len(WeekDays) {
		days = "every day"
	}
	return days + " at " + s.Time
}
