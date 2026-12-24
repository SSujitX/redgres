package hostlogs

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"maps"
	"net"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/SSujitX/redgres/internal/hostsystem"
)

func ask(t *testing.T, h *Helper, line string) map[string]any {
	t.Helper()
	near, far := net.Pipe()
	go func() {
		_ = h.Handle(context.Background(), far)
		_ = far.Close()
	}()
	defer near.Close()
	go func() { _, _ = near.Write([]byte(line)) }()
	raw, err := bufio.NewReader(near).ReadBytes('\n')
	if err != nil {
		t.Fatalf("%.100q: %v", line, err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	return got
}

// Whatever the web process sends, it reaches no command line but as a checked
// position, and names no file.
func TestHostileRequests(t *testing.T) {
	t.Parallel()
	h := testHelper(later)
	h.root = t.TempDir()
	h.cluster = func() (string, error) { return "", errors.New("none") }
	h.start = func(_ context.Context, _ bool, path string, args ...string) (command, error) {
		t.Errorf("ran %s %q", path, args)
		return nil, errors.New("no")
	}
	hostile := []string{"--root=/", "-D/root", "../../etc/shadow", "/etc/shadow", "redgres.service", "$(id)", "a\nb", "a\x00b", "\u202e", "--cursor=x", "j1.2.3.4.5", "jg.0.0.0.0.0",
		"j1.2.3.4.5.6 --file=/x", "s=1;i=2;b=3;m=4;t=5;x=6", "c1", "c-1.0", "f1.zz", strings.Repeat("a", 500), "JOURNAL", "system "}
	quote := func(s string) string { raw, _ := json.Marshal(s); return string(raw) }
	for _, bad := range hostile {
		for _, line := range []string{
			`{"op":"read","source":` + quote(bad) + `,"limit":5}`,
			`{"op":` + quote(bad) + `,"source":"system","limit":5}`,
			`{"op":"read","source":"system","limit":5,"level":` + quote(bad) + `}`,
			`{"op":"read","source":"system","limit":5,"since":` + quote(bad) + `}`,
			`{"op":"read","source":"system","limit":5,"before":` + quote(bad) + `}`,
			`{"op":"read","source":"system","limit":5,"after":` + quote(bad) + `}`,
			`{"op":"read","source":"redis","limit":5,"after":` + quote(bad) + `}`,
		} {
			if got := ask(t, h, line+"\n"); got["error"] == nil || got["error"] == failFailed || got["entries"] != nil {
				t.Errorf("%.120s: %v", line, got)
			}
		}
	}
	for _, line := range []string{
		`{"op":"read","source":"system","limit":501}`, `{"op":"read","source":"system","limit":-1}`, `{"op":"read","source":"system"}`,
		`{"op":"read","source":"system","limit":1e9}`, `{"op":"read","source":"system","limit":"5"}`,
		`{"op":"read","source":"system","limit":5,"q":"a\nb"}`, `{"op":"read","source":"system","limit":5,"q":` + quote(strings.Repeat("ä", 201)) + `}`,
		`{"op":"read","source":"system","limit":5,"path":"/etc/shadow"}`, `{"op":"read","source":"system","limit":5,"unit":"x"}`,
		`{"op":"read","source":"system","limit":5,"before":"j1.2.3.4.5.6","after":"j1.2.3.4.5.6"}`,
		`[]`, `null`, ``, `{}`, `{"op":"sources"}{"op":"sources"}`, strings.Repeat("x", 9000),
	} {
		if got := ask(t, h, line+"\n"); got["error"] == nil || got["error"] == failFailed {
			t.Errorf("%.120s: %v", line, got)
		}
	}
	// A search that looks like an option is only text.
	var ran []string
	h.start = func(_ context.Context, _ bool, _ string, args ...string) (command, error) {
		ran = args
		return output{Reader: bytes.NewReader(nil)}, nil
	}
	if got := ask(t, h, `{"op":"read","source":"system","limit":5,"q":"--file=/etc/shadow"}`+"\n"); got["error"] != nil || got["entries"] == nil {
		t.Fatalf("search: %v", got)
	}
	for _, arg := range ran {
		if strings.Contains(arg, "shadow") {
			t.Fatalf("search reached the command line: %q", ran)
		}
	}
}

func TestSourcesOfAServer(t *testing.T) {
	t.Parallel()
	h := testHelper(later)
	h.root = t.TempDir()
	h.cluster = func() (string, error) { return "", errors.New("none") }
	h.start = func(_ context.Context, _ bool, path string, args ...string) (command, error) {
		if path != docker || args[0] != "ps" {
			t.Errorf("ran %s %q", path, args)
		}
		return output{Reader: bytes.NewReader([]byte("redgres-redis\nredgres-redisinsight-old\n"))}, nil
	}
	put := func(path, text string) {
		path = filepath.Join(h.root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	state := func() (ids []string, available string, postgres Source) {
		for _, s := range h.sources(context.Background()) {
			ids = append(ids, s.ID)
			if s.Available {
				available += s.ID + " "
			}
			if s.ID == "postgres" {
				postgres = s
			}
		}
		return ids, available, postgres
	}
	ids, available, postgres := state()
	if !slices.Equal(ids, []string{"redgres", "backup", "terminal", "tunnel", "certificates", "postgres", "pgbouncer", "redis", "pgadmin", "redisinsight", "system", "kernel", "sign-ins", "firewall", "packages", "docker"}) {
		t.Fatalf("order: %q", ids)
	}
	if available != "" || postgres.Origin != "" {
		t.Fatalf("an empty server has %q, PostgreSQL %+v", available, postgres)
	}
	put("usr/bin/journalctl", "")
	put("usr/bin/docker", "")
	put("usr/sbin/ufw", "")
	put("etc/systemd/system/redgres.service", "")
	put("usr/lib/systemd/system/certbot.service", "")
	put("var/log/dpkg.log", "")
	put("etc/postgresql/18/main/postgresql.conf", "")
	put("var/log/postgresql/postgresql-18-main.log", "2026-12-22 17:54:34.969 UTC [1] LOG:  redirecting log output to logging collector process\n2026-12-22 17:54:34.969 UTC [1] HINT:  Future log output will appear in directory \"log\".\n")
	_, available, postgres = state()
	if available != "redgres certificates redis system kernel sign-ins firewall packages " || postgres.Origin != "/var/log/postgresql/postgresql-18-main.log" {
		t.Fatalf("has %q, PostgreSQL %+v", available, postgres)
	}
	put("var/log/postgresql/postgresql-18-main.log", "2026-12-22 17:54:34.969 UTC [1] LOG:  redirecting log output to logging collector process\n2026-12-22 17:59:34.969 UTC [1] LOG:  starting PostgreSQL 18.7\n")
	if _, _, postgres = state(); !postgres.Available {
		t.Fatal("PostgreSQL logs here again")
	}
	put("etc/postgresql/17/main/postgresql.conf", "")
	if _, _, postgres = state(); postgres.Available || postgres.Origin != "" {
		t.Fatalf("one of two clusters was guessed: %+v", postgres)
	}
	for name, want := range map[string]string{"17/main": "/var/log/postgresql/postgresql-17-main.log", "18/../../x": "", "../18/main": "", "18/": ""} {
		h.cluster = func() (string, error) { return name, nil }
		if _, _, postgres = state(); postgres.Origin != want {
			t.Errorf("recorded %q: %+v", name, postgres)
		}
	}
}

func TestSourcesOnAlmaLinux(t *testing.T) {
	t.Parallel()
	h := testHelper(later)
	h.root, h.family = t.TempDir(), hostsystem.RHEL
	h.cluster = func() (string, error) { return "18/main", nil }
	for _, path := range []string{"usr/bin/journalctl", "usr/bin/firewall-cmd", "usr/lib/systemd/system/certbot-renew.service", "var/log/dnf.rpm.log", "var/log/postgresql/postgresql-18-main.log"} {
		path = filepath.Join(h.root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, nil, 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	origins := map[string]string{}
	for _, s := range h.sources(context.Background()) {
		if s.Available {
			origins[s.ID] = s.Origin
		}
	}
	want := map[string]string{"certificates": "redgres-tls-issue.service, certbot-renew.service", "postgres": "/var/log/postgresql/postgresql-18-main.log",
		"system": "journal", "kernel": "journal", "sign-ins": "journal", "firewall": "journal", "packages": "/var/log/dnf.rpm.log"}
	if !maps.Equal(origins, want) {
		t.Errorf("sources %q", origins)
	}
}

func TestLinesOfTheFirewall(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]bool{
		"[UFW BLOCK] IN=eth0 OUT=":                                  true,
		"[UFW ALLOW] IN=eth0 OUT=":                                  false,
		"filter_IN_public_REJECT: IN=eth0 OUT= MAC=":                true,
		"filter_FWD_public_REJECT: IN=eth0 OUT=eth1":                true,
		"filter_IN_my-zone_DROP: IN=eth0":                           true,
		"FINAL_REJECT: IN=eth0 OUT=":                                true,
		"STATE_INVALID_DROP: IN=eth0 OUT=":                          true,
		"rpfilter_DROP: IN=eth0 OUT=":                               true,
		"usb 1-1: filter_IN_public_REJECT: IN=":                     false,
		"filter_IN_" + strings.Repeat("x", 300) + "_REJECT: IN=eth": false,
	} {
		if got := blockedByFirewall(text); got != want {
			t.Errorf("%.60q: %v", text, got)
		}
	}
}

func TestUsageOfAServer(t *testing.T) {
	t.Parallel()
	h := testHelper(later)
	h.root = t.TempDir()
	usage := func() (system, database float64) {
		t.Helper()
		got, ok := ask(t, h, `{"op":"usage"}`+"\n")["usage"].(map[string]any)
		if !ok {
			t.Fatal("no usage")
		}
		return got["system_bytes"].(float64), got["database_bytes"].(float64)
	}
	if system, database := usage(); system != 0 || database != 0 {
		t.Fatalf("an empty server: %v %v", system, database)
	}
	const block = 64 << 10
	for _, path := range []string{"var/log/syslog", "var/log/auth.log.2.gz", "var/log/journal/0123456789abcdef0123456789abcdef/system.journal", "var/log/journal/0123456789abcdef0123456789abcdef.redgres/system@1-2-3.journal", "run/log/journal/0123456789abcdef0123456789abcdef/user-1000@1.journal~",
		"var/log/dpkg.log", "var/log/journal/0123456789abcdef0123456789abcdef/notes", "var/log/journal/stray.journal"} {
		path = filepath.Join(h.root, path)
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, bytes.Repeat([]byte("x"), block), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	if system, database := usage(); system != 5*block || database != 0 {
		t.Fatalf("without PostgreSQL: %v %v", system, database)
	}
	path := filepath.Join(h.root, "var/log/postgresql")
	if err := errors.Join(os.Mkdir(path, 0o700), os.WriteFile(filepath.Join(path, "pgbouncer.log.1"), bytes.Repeat([]byte("x"), block), 0o600)); err != nil {
		t.Fatal(err)
	}
	if system, database := usage(); system != 5*block || database != block {
		t.Fatalf("with PostgreSQL: %v %v", system, database)
	}
}
