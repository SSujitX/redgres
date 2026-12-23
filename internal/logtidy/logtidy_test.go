package logtidy

import (
	"testing"
)

func TestOnlyNamesOfKnownLogs(t *testing.T) {
	type want struct{ log, number, gz, left string }
	for _, c := range []struct {
		g    group
		name string
		want want
	}{
		{systemLogs, "syslog", want{log: "syslog"}},
		{systemLogs, "syslog.1", want{"syslog", "1", "", ""}},
		{systemLogs, "auth.log.12.gz", want{"auth.log", "12", ".gz", ""}},
		{systemLogs, "kern.log" + unfinished, want{"kern.log", "", "", unfinished}},
		{databaseLogs, "postgresql-18-main.log", want{log: "postgresql-18-main.log"}},
		{databaseLogs, "a.log.1.log", want{log: "a.log.1.log"}},
		{databaseLogs, "a.log.1.log.2.gz", want{"a.log.1.log", "2", ".gz", ""}},
	} {
		m := c.g.names.FindStringSubmatch(c.name)
		if m == nil || (want{m[1], m[2], m[3], m[4]}) != c.want {
			t.Errorf("%s: %q", c.name, m)
		}
	}
	for _, name := range []string{"syslog.old", "syslog.0", "syslog.01", "syslog.1.gz.1", "syslog.1234567", "syslog.1.xz", "syslog.1\n", "mysyslog", "syslog2", "dpkg.log", "dpkg.log.1", "auth_log", "wtmp", "journal"} {
		if systemLogs.names.MatchString(name) {
			t.Errorf("%q counts as a system log", name)
		}
	}
	for _, name := range []string{".log", "a.log.gz", "a.log-20261220", "a.log.-1", "a\n<3>b.log", "a b.log", "\x1b[2J.log", "ä.log", "a.LOG", "a.csv", "a.log.redgres-new.1"} {
		if databaseLogs.names.MatchString(name) {
			t.Errorf("%q counts as a database log", name)
		}
	}
}

func TestLimitOfEveryJournalDirectory(t *testing.T) {
	dirs := func(archived ...int64) (list []journalDir) {
		for _, n := range archived {
			list = append(list, journalDir{archived: n})
		}
		return list
	}
	for _, c := range []struct {
		dirs       []journalDir
		room, want int64
	}{
		{dirs(500), 100, 100},
		{dirs(500, 20), 100, 80},
		{dirs(20, 500, 500), 100, 40},
		{dirs(500, 500), 0, 1},
		{dirs(), 100, 100},
	} {
		got := perDirectory(c.dirs, c.room)
		if got != c.want {
			t.Errorf("%v into %d: %d, want %d", c.dirs, c.room, got, c.want)
		}
	}
}
