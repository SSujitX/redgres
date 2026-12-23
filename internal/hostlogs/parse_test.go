package hostlogs

import (
	"strings"
	"testing"
	"time"
)

// The lines are real output of the versions the installer sets up.
func TestParseFormats(t *testing.T) {
	for _, test := range []struct {
		form                      format
		line, level, origin, text string
	}{
		{postgresFormat, `2026-12-22 17:54:34.969 UTC [11024] LOG:  listening on IPv4 address "127.0.0.1", port 5432`, "info", "", `listening on IPv4 address "127.0.0.1", port 5432`},
		{postgresFormat, `2026-12-22 18:01:02.003 UTC [1201] u_c@db_c FATAL:  password authentication failed for user "u_c"`, "error", "u_c@db_c", `FATAL: password authentication failed for user "u_c"`},
		{postgresFormat, `2026-12-22 18:01:02.003 UTC [1201] postgres@template1 ERROR:  role "u_c_c" does not exist`, "error", "postgres@template1", `role "u_c_c" does not exist`},
		{postgresFormat, `2026-12-22 18:01:02.003 UTC [1201] my role@my db WARNING:  there is no transaction in progress`, "warning", "my role@my db", `there is no transaction in progress`},
		{postgresFormat, `2026-12-22 18:01:02.003 UTC [1201] a@b DEBUG2:  x`, "debug", "a@b", `x`},
		{postgresFormat, "2026-12-22 18:01:02.003 UTC [1201] a@b LOG:  statement: SELECT 1,\n\t       2", "info", "a@b", "statement: SELECT 1,\n       2"},
		{postgresFormat, `2026-12-22 18:01:02 UTC [9] something else`, "info", "", "something else"},
		{postgresFormat, `tar: removing leading`, "info", "", `tar: removing leading`},
		{pgbouncerFormat, `2026-12-22 17:31:19.631 UTC [4476] LOG listening on 127.0.0.1:6432`, "info", "", `listening on 127.0.0.1:6432`},
		{pgbouncerFormat, `2026-12-22 17:31:19.723 UTC [4476] LOG C-0x5cab49d20020: db_a/u_a@127.0.0.1:57948 closing because: client close request (age=0s)`, "info", "u_a@db_a", `C-0x5cab49d20020: db_a/u_a@127.0.0.1:57948 closing because: client close request (age=0s)`},
		{pgbouncerFormat, `2026-12-22 17:31:19.723 UTC [4476] WARNING C-0x5cab49d20020: (nodb)/(nouser)@127.0.0.1:57948 pooler error: SSL required`, "warning", "", `C-0x5cab49d20020: (nodb)/(nouser)@127.0.0.1:57948 pooler error: SSL required`},
		{dpkgFormat, `2026-12-22 16:01:01 status installed libc-bin:amd64 2.39-0ubuntu8.13`, "info", "dpkg", `status installed libc-bin:amd64 2.39-0ubuntu8.13`},
		{dnfFormat, `2026-12-23T20:54:54+0000 SUBDEBUG Upgraded: openssl-libs-1:3.5.9-1.el10_3.alma.1.x86_64`, "info", "dnf", `Upgraded: openssl-libs-1:3.5.9-1.el10_3.alma.1.x86_64`},
		{dnfFormat, "2026-12-23T20:54:54+0000 INFO Created symlink '/a' → '/b'.\nCreated symlink '/c' → '/d'.\n", "info", "dnf", "Created symlink '/a' → '/b'.\nCreated symlink '/c' → '/d'."},
		{dnfFormat, `2026-12-23T20:57:14+0000 INFO --- logging initialized ---`, "debug", "dnf", `--- logging initialized ---`},
		{dnfFormat, `2026-12-23T20:57:14+0000 ERROR Error: Transaction failed`, "error", "dnf", `Error: Transaction failed`},
		{redisFormat, `1:M 23 Dec 2026 10:48:22.812 * Ready to accept connections tcp`, "info", "redis", `Ready to accept connections tcp`},
		{redisFormat, `11:C 23 Dec 2026 10:53:23.082 * DB saved on disk`, "info", "child", `DB saved on disk`},
		{redisFormat, `1:M 23 Dec 2026 10:48:22.812 # WARNING Memory overcommit must be enabled!`, "warning", "redis", `WARNING Memory overcommit must be enabled!`},
		{redisFormat, `1:M 23 Dec 2026 10:48:22.812 - Accepted 127.0.0.1:41234`, "debug", "redis", `Accepted 127.0.0.1:41234`},
		{redisFormat, `1:M 23 Dec 2026 10:48:22.812 . ping`, "debug", "redis", `ping`},
		{redisFormat, `1:M 23 Dec 2026 10:48:22.812 * <search> Initialized thread pools!`, "info", "search", `Initialized thread pools!`},
		{redisFormat, `Starting Redis Server`, "info", "redis", `Starting Redis Server`},
		{toolFormat, `[2026-12-22 17:59:38 +0000] [1] [INFO] Using worker: gthread`, "info", "gunicorn", `Using worker: gthread`},
		{toolFormat, `[2026-12-22 17:59:38 +0000] [1] [CRITICAL] WORKER TIMEOUT (pid:157)`, "error", "gunicorn", `WORKER TIMEOUT (pid:157)`},
		{toolFormat, "2026-12-22 18:00:00,123: ERROR\tpgadmin:\tCould not connect", "error", "pgadmin", `Could not connect`},
		{toolFormat, `::ffff:172.18.0.1 - - [22/Dec/2026:17:59:38 +0000] "GET /error HTTP/1.1" 200 12 "-" "curl"`, "info", "access", `::ffff:172.18.0.1 - - [22/Dec/2026:17:59:38 +0000] "GET /error HTTP/1.1" 200 12 "-" "curl"`},
		{toolFormat, `::ffff:172.18.0.1 - - [22/Dec/2026:17:59:38 +0000] "GET / HTTP/1.1" 502 12 "-" "curl"`, "error", "access", `::ffff:172.18.0.1 - - [22/Dec/2026:17:59:38 +0000] "GET / HTTP/1.1" 502 12 "-" "curl"`},
		{toolFormat, `Running docker-entry.sh`, "info", "", `Running docker-entry.sh`},
		{toolFormat, `{"level":"warn","message":"slow answer","ms":40}`, "warning", "", `slow answer ms=40`},
	} {
		got := test.form.parse(clean(test.line))
		if got.level != test.level || got.origin != test.origin || got.text != test.text {
			t.Errorf("%q\n got %q %q %q\nwant %q %q %q", test.line, got.level, got.origin, got.text, test.level, test.origin, test.text)
		}
	}
	got := postgresFormat.parse(`2026-12-22 17:54:34.969 UTC [11024] LOG:  x`)
	if want := time.Date(2026, 12, 22, 17, 54, 34, 969e6, time.UTC); !got.time.Equal(want) {
		t.Errorf("time = %v", got.time)
	}
	got = dnfFormat.parse(`2026-12-23T20:54:54+0200 SUBDEBUG Installed: x`)
	if want := time.Date(2026, 12, 23, 18, 54, 54, 0, time.UTC); !got.time.Equal(want) {
		t.Errorf("time = %v", got.time)
	}
}

func TestLocalTimeKnowsTheZoneOfTheServer(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Skip("no time zones here")
	}
	old := time.Local
	time.Local = berlin
	defer func() { time.Local = old }()
	for _, test := range []struct{ stamp, zone, want string }{
		{"2026-12-22 17:00:00.5", "CET", "2026-12-22T16:00:00.5Z"},
		{"2026-07-01 17:00:00", "CEST", "2026-07-01T15:00:00Z"},
		{"2026-07-01 17:00:00", "", "2026-07-01T15:00:00Z"},
		{"2026-07-01 17:00:00", "UTC", "2026-07-01T17:00:00Z"},
		{"2026-07-01 17:00:00", "+06", "2026-07-01T11:00:00Z"},
		// The hour that the end of summer time repeats.
		{"2026-10-25 02:30:00", "CEST", "2026-10-25T00:30:00Z"},
		{"2026-10-25 02:30:00", "CET", "2026-10-25T01:30:00Z"},
	} {
		if got := localTime(test.stamp, test.zone).UTC().Format(time.RFC3339Nano); got != test.want {
			t.Errorf("%s %s = %s, want %s", test.stamp, test.zone, got, test.want)
		}
	}
}

func TestParseJournalEntries(t *testing.T) {
	const cursor = `s=36dfcd972f584c6d88784e75ef044d8c;i=2c8d;b=af391de236f1461fa05d8b3f2e86ddb5;m=bac713aa;t=6633deee81179;x=bb9bab7d01b82d39`
	entry := func(fields string) string {
		return `{"__CURSOR":"` + cursor + `","__REALTIME_TIMESTAMP":"1797967512605049",` + fields + `}`
	}
	for _, test := range []struct{ name, fields, level, origin, text string }{
		{"redgres", `"PRIORITY":"6","SYSLOG_IDENTIFIER":"env","_SYSTEMD_UNIT":"redgres.service","MESSAGE":"{\"time\":\"2026-12-22T19:06:15.649466735Z\",\"level\":\"WARN\",\"msg\":\"tool gate listening\",\"tool\":\"pgadmin\",\"address\":\"127.0.0.1:5050\",\"note\":\"a b\"}"`, "warning", "redgres", `tool gate listening tool=pgadmin address=127.0.0.1:5050 note="a b"`},
		{"systemd about a unit", `"PRIORITY":"3","SYSLOG_IDENTIFIER":"systemd","_SYSTEMD_UNIT":"init.scope","MESSAGE":"Failed to start redgres-backup.service."`, "error", "systemd", `Failed to start redgres-backup.service.`},
		{"docker", `"PRIORITY":"6","SYSLOG_IDENTIFIER":"dockerd","_SYSTEMD_UNIT":"docker.service","MESSAGE":"time=\"2026-12-22T19:25:12.872938870Z\" level=warning msg=\"ShouldRestart failed\" restartCount=0"`, "warning", "dockerd", `ShouldRestart failed restartCount=0`},
		{"cloudflared", `"PRIORITY":"6","SYSLOG_IDENTIFIER":"cloudflared","_SYSTEMD_UNIT":"cloudflared-redgres.service","MESSAGE":"2026-12-23T11:20:53Z ERR Register tunnel error from server side error=\"Failed to get tunnel\" connIndex=0"`, "error", "cloudflared", `Register tunnel error from server side error="Failed to get tunnel" connIndex=0`},
		{"kernel", `"PRIORITY":"4","SYSLOG_IDENTIFIER":"kernel","_TRANSPORT":"kernel","MESSAGE":"[UFW BLOCK] IN=eth0"`, "warning", "kernel", `[UFW BLOCK] IN=eth0`},
		{"bytes", `"PRIORITY":"7","SYSLOG_IDENTIFIER":"x","MESSAGE":[97,255,0,98]`, "debug", "x", "a\uFFFDb"},
		{"several", `"SYSLOG_IDENTIFIER":["x","y"],"MESSAGE":["one","two"]`, "info", "x", "one"},
		{"no identifier", `"_COMM":"cron","MESSAGE":"hello"`, "info", "cron", "hello"},
	} {
		r, got, ok := parseJournal([]byte(entry(test.fields)))
		if !ok || got != cursor || r.skip {
			t.Fatalf("%s: not read: %v %q", test.name, ok, got)
		}
		if r.level != test.level || r.origin != test.origin || r.text != test.text {
			t.Errorf("%s: %q %q %q", test.name, r.level, r.origin, r.text)
		}
		if r.time.UnixMicro() != 1797967512605049 {
			t.Errorf("%s: time %v", test.name, r.time)
		}
		if back, ok := decodeCursor(r.id); !ok || back != cursor || !positionShape.MatchString(r.id) {
			t.Errorf("%s: position %q leads to %q", test.name, r.id, back)
		}
	}
	for name, fields := range map[string]string{
		"kernel audit": `"_TRANSPORT":"kernel","MESSAGE":"audit: type=1130 audit(1797967512.605:77): pid=1 uid=0 msg='unit=redgres-logs@4-812-998 comm=\"systemd\" res=success'"`,
		"no message":   `"PRIORITY":"6"`,
	} {
		if r, _, ok := parseJournal([]byte(entry(fields))); !ok || !r.skip {
			t.Errorf("%s: is shown", name)
		}
	}
}

func TestCleanMakesTextHarmless(t *testing.T) {
	for in, want := range map[string]string{
		"plain äöü 漢字\tx\ny":                   "plain äöü 漢字\tx\ny",
		"\x1b[31mred\x1b[0m \x1b]0;title\x07x": "red x",
		"a\x00\x00\x00b":                       "a\uFFFDb",
		"bad \xff\xfe utf":                     "bad \uFFFD utf",
		"over\rwritten\x08":                    "over\uFFFDwritten\uFFFD",
		"line\r\nend":                          "line\nend",
		"trojan \u202egnp.exe":                 "trojan \uFFFDgnp.exe",
		"c1 \u009b31m":                         "c1 \uFFFD31m",
		strings.Repeat("\x00", 9000) + "after": "\uFFFDafter",
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%.40q) = %.60q, want %.60q", in, got, want)
		}
	}
}
