package backupwork

import (
	"encoding/json"
	"errors"
	"io/fs"
	"slices"
	"strings"
	"testing"
	"time"
	_ "time/tzdata"
)

func in(t *testing.T, zone, at string) time.Time {
	t.Helper()
	place, err := time.LoadLocation(zone)
	if err != nil {
		t.Fatal(err)
	}
	moment, err := time.ParseInLocation("2006-01-02 15:04:05", at, place)
	if err != nil {
		t.Fatal(err)
	}
	return moment
}

func on(at string, days ...string) Schedule {
	return Schedule{Enabled: true, Days: days, Time: at, KeepDays: 7}
}

func every(hours int, at string, days ...string) Schedule {
	schedule := on(at, days...)
	schedule.Every = hours
	return schedule
}

// 27 December 2026 is a Sunday.
func TestAScheduleHasItsMoments(t *testing.T) {
	daily := on("02:30", WeekDays...)
	for _, c := range []struct {
		name       string
		schedule   Schedule
		now        string
		last, next string
	}{
		{"every day, before it", daily, "2026-12-27 02:29:59", "2026-12-26 02:30:00", "2026-12-27 02:30:00"},
		{"every day, at it", daily, "2026-12-27 02:30:00", "2026-12-27 02:30:00", "2026-12-28 02:30:00"},
		{"one day, today and before it", on("23:30", "sun"), "2026-12-27 12:00:00", "2026-12-20 23:30:00", "2026-12-27 23:30:00"},
		{"one day, today and after it", on("00:00", "sun"), "2026-12-27 12:00:00", "2026-12-27 00:00:00", "2027-01-03 00:00:00"},
		{"some days", on("14:00", "mon", "wed", "fri"), "2026-12-27 12:00:00", "2026-12-25 14:00:00", "2026-12-28 14:00:00"},
		{"every six hours, before the first", every(6, "14:30", "sun"), "2026-12-27 02:00:00", "2026-12-20 20:30:00", "2026-12-27 02:30:00"},
		{"every six hours, in between", every(6, "14:30", "sun"), "2026-12-27 12:00:00", "2026-12-27 08:30:00", "2026-12-27 14:30:00"},
		{"every six hours, after the last", every(6, "14:30", "sun"), "2026-12-27 21:00:00", "2026-12-27 20:30:00", "2027-01-03 02:30:00"},
		{"every hour, over midnight", every(1, "02:30", WeekDays...), "2026-12-27 00:10:00", "2026-12-26 23:30:00", "2026-12-27 00:30:00"},
		{"over the end of a year", on("14:00", "fri"), "2026-12-31 12:00:00", "2026-12-25 14:00:00", "2027-01-01 14:00:00"},
	} {
		now := in(t, "Asia/Dhaka", c.now)
		if got, want := c.schedule.last(now), in(t, "Asia/Dhaka", c.last); !got.Equal(want) {
			t.Errorf("%s: the last one was at %s, want %s", c.name, got, want)
		}
		if got, want := c.schedule.Next(now), in(t, "Asia/Dhaka", c.next); !got.Equal(want) {
			t.Errorf("%s: the next one is at %s, want %s", c.name, got, want)
		}
	}
	off := daily
	off.Enabled = false
	if now := in(t, "UTC", "2026-12-27 12:00:00"); !off.last(now).IsZero() || !off.Next(now).IsZero() || off.Due(now, time.Time{}) || off.Overdue(now, time.Time{}) {
		t.Error("a schedule that is off has moments")
	}
}

// In Havana, 8 March 2026 begins at 01:00.
func TestAMidnightThatIsSkipped(t *testing.T) {
	for at, moment := range map[string]string{"00:00": "2026-03-08 01:00:00", "00:30": "2026-03-08 01:30:00"} {
		schedule, want := on(at, "sun"), in(t, "America/Havana", moment)
		if got := schedule.Next(in(t, "America/Havana", "2026-03-07 23:00:00")); !got.Equal(want) {
			t.Errorf("%s: the next one is at %s, want %s", at, got, want)
		}
		if got := schedule.last(want); !got.Equal(want) {
			t.Errorf("%s: the last one was at %s, want %s", at, got, want)
		}
	}
}

// Every half hour the job asks once. Whatever the clock does, each date gets one backup.
func TestEveryDateHasOneBackupAlsoWhenTheClockChanges(t *testing.T) {
	for _, zone := range []string{"UTC", "Europe/Berlin", "America/St_Johns", "Asia/Kathmandu", "Australia/Lord_Howe", "Africa/Casablanca", "America/Havana", "America/Nuuk"} {
		for _, at := range []string{"00:00", "00:30", "01:30", "02:00", "02:30", "03:00", "23:30"} {
			schedule := on(at, WeekDays...)
			now := in(t, zone, "2026-01-01 12:00:00")
			served, made, days := now, map[string]int{}, 0
			for end := now.AddDate(1, 0, 0); now.Before(end); now = now.Add(30 * time.Minute) {
				if schedule.Due(now, served) {
					served = now
					made[now.Format(time.DateOnly)]++
					days++
				}
			}
			for date, n := range made {
				if n != 1 {
					t.Errorf("%s at %s: %d backups on %s", zone, at, n, date)
				}
			}
			if days != 365 {
				t.Errorf("%s at %s: %d backups in a year", zone, at, days)
			}
		}
	}
}

// With several a day a date can lose or gain one when the clock changes. No two begin at
// once, and nothing longer than one step more is left out.
func TestSeveralADayGoOnWhenTheClockChanges(t *testing.T) {
	for _, zone := range []string{"Europe/Berlin", "Australia/Lord_Howe", "America/Havana", "America/Nuuk"} {
		for _, hours := range []int{1, 4} {
			for _, at := range []string{"00:00", "02:30"} {
				schedule := every(hours, at, WeekDays...)
				now := in(t, zone, "2026-01-01 12:00:00")
				served, made := now, 0
				for end := now.AddDate(1, 0, 0); now.Before(end); now = now.Add(30 * time.Minute) {
					if !schedule.Due(now, served) {
						continue
					}
					if gap := now.Sub(served); made > 0 && (gap < time.Duration(hours-1)*time.Hour || gap > time.Duration(hours+1)*time.Hour) {
						t.Errorf("%s, every %d hours from %s: %s between two before %s", zone, hours, at, gap, now)
					}
					if next := schedule.Next(now); !next.After(now) || next.Sub(now) > time.Duration(hours+1)*time.Hour {
						t.Errorf("%s, every %d hours from %s: the next one after %s is at %s", zone, hours, at, now, next)
					}
					served = now
					made++
				}
				if want := 365 * 24 / hours; made < want-2 || made > want+2 {
					t.Errorf("%s, every %d hours from %s: %d backups in a year, want about %d", zone, hours, at, made, want)
				}
			}
		}
	}
}

// The test can take hours, so it belongs to the time that the owner chose.
func TestTheRestoreTestRunsOnceADay(t *testing.T) {
	six := every(6, "14:30", "sat", "sun")
	for _, c := range []struct {
		name        string
		schedule    Schedule
		now, tested string
		want        bool
	}{
		{"the chosen time", six, "2026-12-27 14:30:05", "2026-12-26 14:30:05", true},
		{"later on that day", six, "2026-12-27 20:30:05", "2026-12-27 14:30:05", false},
		{"before the chosen time", six, "2026-12-27 08:30:05", "2026-12-26 14:30:05", false},
		{"the chosen one was missed", six, "2026-12-27 20:30:05", "2026-12-26 14:30:05", true},
		{"by hand in the morning", six, "2026-12-27 14:30:05", "2026-12-27 10:00:00", true},
		{"by hand after it", six, "2026-12-27 20:30:05", "2026-12-27 15:00:00", false},
		{"never", six, "2026-12-27 08:30:05", "0001-01-01 00:00:00", true},
		{"tested while the clock was wrong", six, "2026-12-27 20:30:05", "2030-01-01 00:00:00", true},
		{"one a day", on("14:30", "sat"), "2026-12-27 08:30:05", "2026-12-27 07:00:00", true},
	} {
		tested := time.Time{}
		if !strings.HasPrefix(c.tested, "0001") {
			tested = in(t, "UTC", c.tested)
		}
		if got := c.schedule.TestDue(in(t, "UTC", c.now), tested); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	six.Since = in(t, "UTC", "2026-12-27 15:00:00")
	if six.TestDue(in(t, "UTC", "2026-12-27 20:30:05"), in(t, "UTC", "2026-12-27 14:30:05")) {
		t.Error("another schedule makes a second test on one day")
	}
	six.Enabled = false
	if !six.TestDue(in(t, "UTC", "2026-12-27 20:30:05"), in(t, "UTC", "2026-12-27 14:30:05")) {
		t.Error("root starts one by hand, and it is not tested")
	}
}

func TestWhenSeveralADayAreOverdue(t *testing.T) {
	newest := in(t, "UTC", "2026-12-27 02:31:00")
	for hours, from := range map[int]string{1: "2026-12-27 09:30:00", 6: "2026-12-27 14:30:00", 12: "2026-12-28 02:30:00"} {
		at, schedule := in(t, "UTC", from), every(hours, "02:30", WeekDays...)
		if schedule.Overdue(at.Add(-time.Second), newest) || !schedule.Overdue(at, newest) {
			t.Errorf("every %d hours: it is not from %s on that one is overdue", hours, from)
		}
	}
}

func TestTheTimesOfADay(t *testing.T) {
	for want, schedule := range map[string]Schedule{
		"02:30": on("02:30", "sun"), "02:30 14:30": every(12, "14:30", "sun"), "01:00 05:00 09:00 13:00 17:00 21:00": every(4, "13:00", "wed"),
	} {
		if got := strings.Join(schedule.Clocks(), " "); got != want {
			t.Errorf("got %s, want %s", got, want)
		}
	}
	if got := every(1, "02:30", "mon").Clocks(); len(got) != 24 || got[0] != "00:30" || got[23] != "23:30" {
		t.Errorf("every hour: %v", got)
	}
}

// 1.5.1 decodes the file into the fields that it knows, and a file without the new one is
// what it wrote itself.
func TestAnOlderVersionReadsItsPartOfTheSchedule(t *testing.T) {
	raw, err := json.Marshal(every(6, "14:30", "mon", "sun"))
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Enabled  bool      `json:"enabled"`
		Days     []string  `json:"days"`
		Time     string    `json:"time"`
		KeepDays int       `json:"keep_days"`
		Since    time.Time `json:"since"`
	}
	if err := json.Unmarshal(raw, &old); err != nil || !old.Enabled || old.Time != "14:30" || len(old.Days) != 2 || old.KeepDays != 7 {
		t.Errorf("1.5.1 reads %+v, %v from %s", old, err, raw)
	}
	if once, err := json.Marshal(on("14:30", "mon")); err != nil || strings.Contains(string(once), "every") {
		t.Errorf("once a day is written as %s, %v", once, err)
	}
	for _, text := range []string{`5`, `-1`, `24`} {
		if got, err := ReadSchedule([]byte(`{"enabled":true,"days":["mon"],"time":"02:30","every":`+text+`}`), nil); err == nil || got.KeepDays != MaxKeepDays {
			t.Errorf("every %s hours: %+v, %v", text, got, err)
		}
	}
}

func TestABackupIsDueOnce(t *testing.T) {
	now := in(t, "UTC", "2026-12-27 14:00:30")
	at := now.Truncate(time.Minute)
	schedule := on("14:00", "sun")
	for _, c := range []struct {
		name          string
		served, since time.Time
		want          bool
	}{
		{"nothing is known", time.Time{}, time.Time{}, true},
		{"the last one was a week ago", at.AddDate(0, 0, -7), time.Time{}, true},
		{"it began already", at.Add(10 * time.Second), time.Time{}, false},
		{"it began in the same second", at, time.Time{}, false},
		{"it was chosen a moment ago", at.AddDate(0, 0, -7), at.Add(time.Second), false},
		{"it was chosen before", at.AddDate(0, 0, -7), at.Add(-time.Second), true},
		{"the clock was wrong when the last one ran", now.AddDate(3, 0, 0), time.Time{}, true},
		{"the clock was wrong when it was chosen", at.AddDate(0, 0, -7), now.AddDate(3, 0, 0), true},
	} {
		schedule.Since = c.since
		if got := schedule.Due(now, c.served); got != c.want {
			t.Errorf("%s: due is %v", c.name, got)
		}
	}
}

func TestABackupIsOverdueTwelveHoursAfterItsMoment(t *testing.T) {
	sunday, daily := on("02:30", "sun"), on("02:30", WeekDays...)
	newest := in(t, "UTC", "2026-12-26 02:31:00")
	for _, c := range []struct {
		name     string
		schedule Schedule
		now      string
		want     bool
	}{
		{"every day, the same day", daily, "2026-12-26 23:00:00", false},
		{"every day, the next morning", daily, "2026-12-27 14:29:59", false},
		{"every day, after the next noon", daily, "2026-12-27 14:30:00", true},
		{"only Sundays, on Saturday", sunday, "2026-12-26 23:00:00", false},
		{"only Sundays, on Sunday evening", sunday, "2026-12-27 14:30:00", true},
	} {
		if got := c.schedule.Overdue(in(t, "UTC", c.now), newest); got != c.want {
			t.Errorf("%s: overdue is %v", c.name, got)
		}
	}
	daily.Since = in(t, "UTC", "2026-12-27 10:00:00")
	if daily.Overdue(in(t, "UTC", "2026-12-28 14:00:00"), newest) {
		t.Error("overdue for a moment from before the choice")
	}
	if !daily.Overdue(in(t, "UTC", "2026-12-28 14:30:00"), newest) {
		t.Error("not overdue for the first moment after the choice")
	}
}

func TestReadSchedule(t *testing.T) {
	chosen := on("14:00", "mon", "fri")
	chosen.Since = in(t, "UTC", "2026-12-27 10:00:00")
	raw, err := json.Marshal(chosen)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := ReadSchedule(raw, nil); err != nil || !got.SameMoments(chosen) || got.KeepDays != 7 || !got.Since.Equal(chosen.Since) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got, err := ReadSchedule(nil, fs.ErrNotExist); err != nil || !got.SameMoments(DefaultSchedule()) || got.KeepDays != 0 {
		t.Errorf("without a file: %+v, %v", got, err)
	}
	// A newer version of Redgres may write more into it.
	if _, err := ReadSchedule(append([]byte(`{"more":1,`), raw[1:]...), nil); err != nil {
		t.Errorf("a field more: %v", err)
	}
	broken := map[string]string{
		"nothing": ``, "no JSON": `off`, "a list": `[]`, "empty": `{}`,
		"no day": `{"enabled":true,"days":[],"time":"02:30"}`, "a day twice": `{"enabled":true,"days":["mon","mon"],"time":"02:30"}`,
		"another day": `{"enabled":true,"days":["someday"],"time":"02:30"}`, "the wrong order": `{"enabled":true,"days":["fri","mon"],"time":"02:30"}`,
		"between the half hours": `{"enabled":true,"days":["mon"],"time":"02:31"}`, "no such hour": `{"enabled":true,"days":["mon"],"time":"24:00"}`,
		"more behind the time": `{"enabled":true,"days":["mon"],"time":"02:30\n"}`, "too long": `{"enabled":true,"days":["mon"],"time":"02:30","keep_days":366}`,
		"less than nothing": `{"enabled":true,"days":["mon"],"time":"02:30","keep_days":-1}`, "off without days": `{"enabled":false,"time":"02:30"}`,
	}
	for name, text := range broken {
		got, err := ReadSchedule([]byte(text), nil)
		if err == nil || !got.SameMoments(DefaultSchedule()) || got.KeepDays != MaxKeepDays {
			t.Errorf("%s: %+v, %v", name, got, err)
		} else if text != "" && strings.Contains(err.Error(), "someday") {
			t.Errorf("%s: the error repeats the file: %v", name, err)
		}
	}
	if got, err := ReadSchedule(raw, errors.New("no")); err == nil || got.KeepDays != MaxKeepDays {
		t.Errorf("a file that cannot be read: %+v, %v", got, err)
	}
}

func TestDaysAreInTheOrderOfTheWeek(t *testing.T) {
	if got := InOrder([]string{"sun", "wed", "mon"}); !slices.Equal(got, []string{"mon", "wed", "sun"}) {
		t.Errorf("got %v", got)
	}
	for _, days := range [][]string{{"mon", "mon"}, {"mon", "Tue"}, {""}} {
		if got := InOrder(days); got != nil {
			t.Errorf("%v became %v", days, got)
		}
	}
}

func TestAScheduleInWords(t *testing.T) {
	off := on("02:30", "mon")
	off.Enabled = false
	for want, schedule := range map[string]Schedule{
		"every day at 02:30": DefaultSchedule(), "Mon, Wed, Fri at 14:00": on("14:00", "mon", "wed", "fri"), "Sun at 00:00": on("00:00", "sun"), "off": off,
		"every day every 6 hours, counted from 02:30": every(6, "02:30", WeekDays...), "Mon, Tue every hour, counted from 14:00": every(1, "14:00", "mon", "tue"),
	} {
		if got := schedule.String(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
