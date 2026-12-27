package backupwork

import (
	"testing"
	"time"
)

func TestTheLongestTimeBetweenTwoBackups(t *testing.T) {
	const day = 24 * time.Hour
	for _, c := range []struct {
		days []string
		want time.Duration
	}{
		{WeekDays, day},
		{[]string{"mon"}, 7 * day},
		{[]string{"mon", "tue"}, 6 * day},
		{[]string{"mon", "wed", "fri"}, 3 * day},
		{[]string{"sat", "sun"}, 6 * day},
		{nil, 0},
	} {
		if got := LongestGap(c.days); got != c.want {
			t.Errorf("%v: %s, want %s", c.days, got, c.want)
		}
	}
}

func TestWhetherTheCopiesWork(t *testing.T) {
	ended := time.Now()
	for name, c := range map[string]struct {
		last    *SentCopy
		boot    string
		failing string
		running bool
	}{
		"none yet":                     {nil, "a", "", false},
		"under way":                    {&SentCopy{}, "a", "", true},
		"under way after a failed one": {&SentCopy{Before: "no_room"}, "a", "no_room", true},
		"cut off by a start":           {&SentCopy{}, "b", "", false},
		"complete":                     {&SentCopy{EndedAt: &ended}, "a", "", false},
		"failed":                       {&SentCopy{EndedAt: &ended, Failed: "no_connection"}, "a", "no_connection", false},
	} {
		record := Copies{Last: c.last, BootID: "a"}
		if got := record.Running(c.boot); got != c.running {
			t.Errorf("%s: running is %v", name, got)
		}
		if got := record.Failing(); got != c.failing {
			t.Errorf("%s: failing is %q", name, got)
		}
	}
}
