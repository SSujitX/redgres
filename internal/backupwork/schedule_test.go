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
	} {
		if got := schedule.String(); got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	}
}
