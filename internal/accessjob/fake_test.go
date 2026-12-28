package accessjob

import (
	"bytes"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"maps"
	"net/netip"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgaccess"
)

const (
	listenPath = "/etc/postgresql/18/main/conf.d/redgres-listen.conf"
	hbaPath    = "/etc/postgresql/18/main/pg_hba.conf"
	userRules  = "/etc/ufw/user.rules"
	user6Rules = "/etc/ufw/user6.rules"

	// The two lists of firewalld, with a line "zone rule" for every rule.
	liveRules      = "firewalld: live"
	permanentRules = "firewalld: permanent"

	// What the packages and the installer leave on a fresh server.
	freshHBA = `local   all             postgres                                peer
# TYPE  DATABASE        USER            ADDRESS                 METHOD
local   all             all                                     peer
host    all             all             127.0.0.1/32            scram-sha-256
host    all             all             ::1/128                 scram-sha-256
host    replication     all             127.0.0.1/32            scram-sha-256
`
	freshINI = `[databases]
* = host=127.0.0.1 port=5432

[pgbouncer]
unix_socket_dir = /var/run/postgresql
listen_addr = 127.0.0.1
listen_port = 6432
auth_type = scram-sha-256
auth_file = /etc/pgbouncer/userlist.txt
client_tls_sslmode = require
client_tls_cert_file = /etc/ssl/certs/ssl-cert-snakeoil.pem
`
)

type cut struct{}

// fakeServer behaves like a server with PostgreSQL, PgBouncer and a firewall: a
// service goes by what it read last, not by what its files say now.
type fakeServer struct {
	t      *testing.T
	family hostsystem.Family
	files  map[string]string
	result pgaccess.Result

	postgres, bouncer struct {
		up, open bool
		hba      string // what it read last
	}
	bouncerINI string
	loads      int
	ufwActive  bool
	firewalld  string            // "running", "not running" or "" without it
	zones      map[string]string // of firewalld: what it prints about a zone before the rules
	roles      []string          // may do more than use a project database
	others     []string
	members    [][2]string              // a role and one that is in it, by name
	noAnswer   func(query string) error // what PostgreSQL gives instead of an answer
	settings   string                   // answers checkSettings
	badLines   int                      // lines in pg_hba.conf that PostgreSQL does not accept
	own        []netip.Addr
	clients    map[string]string // connections to PgBouncer: ID and address
	direct     []netip.AddrPort  // connections to PostgreSQL
	logins     int               // so many tries to end them come before they are logged in
	login      time.Duration     // how long the job tries

	ran            []string // every change, in order
	asked          []string // every program that ran, also those that change nothing
	log            bytes.Buffer
	unreadable     map[string]error // what reading a path gives
	kept           string           // the new name of a full directory in place of a request
	blind          bool             // the kernel does not say who listens
	step           int
	breakAt, cutAt int
	broken         string // the step that breakAt chose
	refuse         string // a command that contains this fails
	stays          bool   // a service that does not restart goes on as it was
	portTaken      bool   // another program has the port on one IPv4 address
	after          func(change string)

	may     map[string]bool // sources that may be let in at this moment
	closing bool            // the last request was to close
	wasOpen [4]bool
}

func newFake(t *testing.T) *fakeServer { return newFakeOn(t, hostsystem.Debian) }

func newFakeOn(t *testing.T, family hostsystem.Family) *fakeServer {
	f := &fakeServer{
		t:      t,
		family: family,
		files: map[string]string{
			targetsFile:        "postgres_cluster=18/main\npgbouncer=1\npgbouncer_user=postgres\n",
			listenPath:         listenClosed,
			hbaPath:            freshHBA,
			bouncerINI:         freshINI,
			userRules:          "### RULES ###\n",
			user6Rules:         "### RULES ###\n",
			"/etc/default/ufw": "IPV6=yes\n",
		},
		ufwActive: true,
		roles:     []string{"postgres", "redgres_admin", "boss"},
		settings:  "5432|" + hbaPath + "|" + listenPath,
		own:       []netip.Addr{netip.MustParseAddr("198.51.100.9"), netip.MustParseAddr("2001:db8::9")},
		clients:   map[string]string{},
		login:     time.Minute,
	}
	if family == hostsystem.RHEL {
		for _, path := range []string{userRules, user6Rules, "/etc/default/ufw"} {
			delete(f.files, path)
		}
		f.files[targetsFile] = "postgres_cluster=18/main\npgbouncer=1\npgbouncer_user=pgbouncer\n"
		f.files[permanentRules] = ownersRule
		f.firewalld = "running"
		f.zones = map[string]string{
			"public (default, active)": "  target: default\n  interfaces: eth0\n  sources: \n",
			"drop":                     "  target: DROP\n  interfaces: \n  sources: \n",
			"trusted":                  "  target: ACCEPT\n  interfaces: \n  sources: \n",
		}
	}
	f.boot()
	return f
}

func (f *fakeServer) job() *Job {
	job := New(f, f.family, slog.New(slog.NewTextHandler(&f.log, nil)))
	job.poll, job.patience, job.login = time.Microsecond, 200*time.Microsecond, f.login
	return job
}

func (f *fakeServer) boot() {
	if f.firewalld == "running" {
		f.files[liveRules] = f.files[permanentRules]
	}
	f.startPostgres()
	f.startBouncer()
}

func (f *fakeServer) startPostgres() {
	f.postgres.up = true
	f.postgres.open = f.files[listenPath] == listenOpen
	f.postgres.hba = f.files[hbaPath]
	f.loads++
	f.direct = nil
}

func (f *fakeServer) startBouncer() {
	f.bouncer.up = true
	f.bouncer.open = strings.Contains(f.files[bouncerINI], "listen_addr = *\n")
	clear(f.clients)
	f.reloadBouncer()
}

func (f *fakeServer) reloadBouncer() {
	f.bouncerINI = f.files[bouncerINI]
	f.bouncer.hba = ""
	if strings.Contains(f.bouncerINI, "auth_type = hba\n") {
		f.bouncer.hba = f.files[bouncerHBA]
	}
}

func (f *fakeServer) ask(open bool, sources ...string) string {
	f.t.Helper()
	req := pgaccess.Request{ID: fmt.Sprintf("%032x", len(f.ran)+f.step+1), Open: open, Host: "db.example.com", Sources: sources, At: time.Now()}
	req, err := req.Normalize()
	if err != nil {
		f.t.Fatal(err)
	}
	f.write(req)
	f.closing, f.wasOpen = !open, f.openNow()
	return req.ID
}

func (f *fakeServer) write(req pgaccess.Request) {
	body, _ := json.Marshal(req)
	f.files[pgaccess.RequestFile] = string(body)
}

// openNow says what lets other computers in: the running services, and their
// files after the next start.
func (f *fakeServer) openNow() [4]bool {
	return [4]bool{
		f.postgres.up && f.postgres.open, f.bouncer.up && f.bouncer.open,
		f.files[listenPath] == listenOpen, strings.Contains(f.files[bouncerINI], "listen_addr = *\n"),
	}
}

// change counts every step that changes the server, and fails or ends the job at
// the chosen one.
func (f *fakeServer) change(what string, do func() error) error {
	f.step++
	if f.step == f.cutAt {
		panic(cut{})
	}
	if f.step == f.breakAt {
		f.broken = what
		return errors.New("broken on purpose: " + what)
	}
	if f.refuse != "" && strings.Contains(what, f.refuse) {
		return errors.New("refused on purpose: " + what)
	}
	if err := do(); err != nil {
		return err
	}
	f.ran = append(f.ran, what)
	f.guard(what)
	if f.after != nil {
		f.after(what)
	}
	return nil
}

// guard holds at every moment, both for the running services and for a server
// that starts again from its files: who listens outside refuses the powerful
// roles first, and lets in nobody who was not asked for. Closing opens nothing
// again.
func (f *fakeServer) guard(what string) {
	f.t.Helper()
	now := f.openNow()
	for i := range now {
		if f.closing && now[i] && !f.wasOpen[i] {
			f.t.Fatalf("after %q: closing opened something again: %v", what, now)
		}
	}
	f.wasOpen = now
	if f.closing && (strings.Contains(what, "ufw allow") || strings.Contains(what, "--add-rich-rule")) {
		f.t.Fatalf("closing opened the firewall: %q", what)
	}
	check := func(name string, open bool, rules string) {
		if !open {
			return
		}
		if !strings.Contains(rules, `host all "boss" all reject`) || !strings.Contains(rules, `host "database_console_vault" all all reject`) {
			f.t.Fatalf("after %q: %s listens outside without its rules:\n%s", what, name, rules)
		}
		for line := range strings.Lines(rules) {
			source, ok := strings.CutPrefix(line, "hostssl all all ")
			source, _, _ = strings.Cut(source, " ")
			if ok && f.may != nil && !f.may[source] && source != "samehost" && !strings.HasPrefix(source, "198.51.100.9/") && !strings.HasPrefix(source, "2001:db8::9/") {
				f.t.Fatalf("after %q: %s lets in %s", what, name, source)
			}
		}
	}
	check("PostgreSQL", f.postgres.up && f.postgres.open, f.postgres.hba)
	check("PgBouncer", f.bouncer.up && f.bouncer.open, f.bouncer.hba)
	check("PostgreSQL after a start", f.files[listenPath] == listenOpen, f.files[hbaPath])
	check("PgBouncer after a start", strings.Contains(f.files[bouncerINI], "listen_addr = *\n"), f.files[bouncerHBA])
}

func (f *fakeServer) Lock(context.Context) (func(), error) { return func() {}, nil }

func (f *fakeServer) Read(path string, limit int64) ([]byte, error) {
	if err := f.unreadable[path]; err != nil {
		return nil, err
	}
	body, ok := f.files[path]
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: path, Err: fs.ErrNotExist}
	}
	if int64(len(body)) > limit {
		return nil, errors.New("too large")
	}
	return []byte(body), nil
}

func (f *fakeServer) Write(path string, body []byte, _ string) error {
	return f.change("write "+path, func() error { f.files[path] = string(body); return nil })
}

func (f *fakeServer) Remove(path string) error {
	if _, ok := f.files[path]; !ok && f.unreadable[path] == nil {
		return nil
	}
	return f.change("remove "+path, func() error { delete(f.files, path); delete(f.unreadable, path); return nil })
}

func (f *fakeServer) Discard(path string) (string, error) {
	if _, ok := f.files[path]; !ok && f.unreadable[path] == nil {
		return "", fs.ErrNotExist
	}
	return f.kept, f.Remove(path)
}

func (f *fakeServer) Result() (pgaccess.Result, error) { return f.result, nil }

func (f *fakeServer) Publish(res pgaccess.Result) error {
	return f.change("publish "+res.ID, func() error { f.result = res; return nil })
}

func (f *fakeServer) Addresses() ([]netip.Addr, error) { return f.own, nil }

func (f *fakeServer) Listening(account string, port int) ([]netip.Addr, error) {
	if f.blind {
		return nil, errors.New("no table of sockets")
	}
	service, owner := f.postgres, "postgres"
	if port == pooledPort {
		service = f.bouncer
		if f.family == hostsystem.RHEL {
			owner = "pgbouncer"
		}
	}
	switch {
	case !service.up || account != "" && account != owner:
		return nil, nil
	case service.open && f.portTaken:
		return []netip.Addr{netip.IPv6Unspecified()}, nil
	case service.open:
		return []netip.Addr{netip.IPv4Unspecified(), netip.IPv6Unspecified()}, nil
	}
	return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
}

func (f *fakeServer) Connected(port int) ([]netip.AddrPort, error) {
	if port == directPort {
		return slices.Clone(f.direct), nil
	}
	var found []netip.AddrPort
	for id, addr := range f.clients {
		if a, err := netip.ParseAddrPort(addr + ":" + id); err == nil {
			found = append(found, a)
		}
	}
	return found, nil
}

func (f *fakeServer) Run(ctx context.Context, account, program string, args ...string) (string, error) {
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	last := args[len(args)-1]
	line := program[strings.LastIndex(program, "/")+1:] + " " + strings.Join(args, " ")
	f.asked = append(f.asked, line)
	switch {
	case account == postgresAccount && strings.Contains(line, "port=5432") && !strings.Contains(line, "search_path=pg_catalog"):
		return "", errors.New("this question finds what a project has put into the database")
	case program == firewallCmd || program == firewallOfflineCmd:
		return f.runFirewalld(program, args)
	case f.unreadable[program] != nil:
		return "", f.unreadable[program]
	case program == ufwProgram && last == "status":
		if f.ufwActive {
			return "Status: active\n", nil
		}
		return "Status: inactive\n", nil
	case program == ufwProgram:
		return "", f.change(line, func() error { return f.runUFW(args) })
	case program == systemctl && args[0] == "show":
		return map[string]string{
			"running":     "LoadState=loaded\nActiveState=active\n",
			"not running": "LoadState=loaded\nActiveState=inactive\n",
			"":            "LoadState=not-found\nActiveState=inactive\n",
		}[f.firewalld], nil
	case program == systemctl && args[0] == "reset-failed":
		return "", nil
	case program == systemctl && args[0] == "start":
		return "", f.change(line, func() error { return nil })
	case program == systemctl:
		service, start := &f.postgres.up, f.startPostgres
		if last == bouncerUnit {
			service, start = &f.bouncer.up, f.startBouncer
		}
		*service = f.stays
		return "", f.change(line, func() error {
			if last != bouncerUnit && f.badLines > 0 {
				*service = false
				return errors.New("could not load pg_hba.conf")
			}
			start()
			return nil
		})
	case strings.HasSuffix(program, "/pg_isready"):
		if slices.Contains(args, "6432") && !f.bouncer.up || slices.Contains(args, "5432") && !f.postgres.up {
			return "", errors.New("no answer")
		}
		return "", nil
	case strings.Contains(line, "port=6432") && strings.Contains(f.files[targetsFile], "pgbouncer_user="+account+"\n"):
		if !strings.Contains(line, "host="+map[string]string{"postgres": "/run/postgresql", "pgbouncer": "/run/pgbouncer"}[account]+" ") {
			return "", errors.New("no socket there")
		}
		return f.runBouncerAdmin(last)
	case account != "postgres" || strings.Contains(line, "port=6432"):
		return "", errors.New("wrong account " + account)
	}
	return f.runPSQL(last)
}

func (f *fakeServer) runPSQL(query string) (string, error) {
	if !f.postgres.up {
		return "", errors.New("no server")
	}
	if f.noAnswer != nil {
		if err := f.noAnswer(query); err != nil {
			return "", err
		}
	}
	switch {
	case strings.Contains(query, "current_setting"):
		return f.settings + "\x00", nil
	case strings.Contains(query, "rolsuper"):
		return f.listRoles(query), nil
	case strings.Contains(query, "pg_hba_file_rules"):
		return fmt.Sprintf("%d|0\x00", f.badLines), nil
	case strings.Contains(query, "pg_conf_load_time"):
		return fmt.Sprintf("%d\x00", f.loads), nil
	case strings.Contains(query, "pg_reload_conf"):
		return "t\x00", f.change("reload postgres", func() error { f.postgres.hba = f.files[hbaPath]; f.loads++; return nil })
	case strings.Contains(query, "pg_terminate_backend"):
		return "", f.change("end connections", func() error {
			if f.logins--; f.logins >= 0 {
				return nil
			}
			list := strings.Split(query[strings.Index(query, "{")+1:strings.Index(query, "}")], ",")
			f.direct = slices.DeleteFunc(f.direct, func(a netip.AddrPort) bool {
				return !slices.ContainsFunc(list, func(p string) bool { return netip.MustParsePrefix(p).Contains(a.Addr()) })
			})
			return nil
		})
	}
	return "", errors.New("unknown query " + query)
}

func (f *fakeServer) listRoles(query string) string {
	f.t.Helper()
	var roles, members strings.Builder
	oids := map[string]int{}
	for i, name := range slices.Concat(f.roles, f.others) {
		kind := "="
		if i < len(f.roles) {
			kind = "!"
		}
		oids[name] = 16384 + i
		if i < maxRoles {
			fmt.Fprintf(&roles, "%s%d %s\x00", kind, oids[name], name)
		}
	}
	for _, pair := range f.members[:min(len(f.members), maxMembers)] {
		fmt.Fprintf(&members, "+%d %d\x00", oids[pair[0]], oids[pair[1]])
	}
	for _, limit := range []int{maxRoles, maxMembers} {
		if !strings.Contains(query, fmt.Sprintf("LIMIT %d)", limit)) {
			f.t.Errorf("asks for the roles without the limit of %d", limit)
		}
	}
	return roles.String() + members.String()
}

func (f *fakeServer) runBouncerAdmin(command string) (string, error) {
	if !f.bouncer.up {
		return "", errors.New("no PgBouncer")
	}
	switch {
	case command == "RELOAD":
		return "", f.change("reload pgbouncer", func() error { f.reloadBouncer(); return nil })
	case command == "SHOW CONFIG":
		kind := "scram-sha-256"
		if strings.Contains(f.bouncerINI, "auth_type = hba\nauth_hba_file = "+bouncerHBA+"\n") {
			kind = "hba"
		}
		return "key\tvalue\tdefault\nauth_type\t" + kind + "\tmd5\nauth_hba_file\t" + bouncerHBA + "\t\n", nil
	case command == "SHOW CLIENTS":
		out := "type\taddr\tid\n"
		for id, addr := range f.clients {
			out += "C\t" + addr + "\t" + id + "\n"
		}
		return out, nil
	case strings.HasPrefix(command, "KILL_CLIENT "):
		return "", f.change(command, func() error { delete(f.clients, strings.TrimPrefix(command, "KILL_CLIENT ")); return nil })
	}
	return "", errors.New("unknown command " + command)
}

func (f *fakeServer) runUFW(args []string) error {
	remove := args[0] == "delete"
	if remove {
		args = args[1:]
	}
	source, ports, comment := args[2], args[6], ""
	if len(args) > 10 {
		comment = " comment=" + hex.EncodeToString([]byte(args[10]))
	}
	file, any := userRules, "0.0.0.0/0"
	if strings.Contains(source, ":") {
		file, any = user6Rules, "::/0"
	}
	source = strings.TrimSuffix(strings.TrimSuffix(source, "/32"), "/128")
	tuple := "### tuple ### allow tcp " + ports + " " + any + " any " + source + " in"
	var lines []string
	for line := range strings.Lines(f.files[file]) {
		if !strings.HasPrefix(line, tuple) {
			lines = append(lines, line)
		}
	}
	if !remove {
		lines = append(lines, tuple+comment+"\n")
	}
	f.files[file] = strings.Join(lines, "")
	return nil
}

// ownersRule must stay, whatever this job does.
const ownersRule = `public rule priority="7" family="ipv4" source address="203.0.113.7/32" port port="5432" protocol="tcp" accept` + "\n"

// runFirewalld answers like firewall-cmd, which goes on after a rule that failed
// and reports an error only when all of them did.
func (f *fakeServer) runFirewalld(program string, args []string) (string, error) {
	if f.firewalld == "" {
		return "", &fs.PathError{Op: "exec", Path: program, Err: fs.ErrNotExist}
	}
	list := liveRules
	switch {
	case program == firewallOfflineCmd:
		list = permanentRules
		if f.firewalld == "running" {
			f.t.Errorf("changed behind the back of firewalld: %q", args)
		}
	case f.firewalld != "running":
		return "", errors.New("exit status 252: not running")
	case args[0] == "--permanent":
		list, args = permanentRules, args[1:]
	}
	switch args[0] {
	case "--get-default-zone":
		return "public\n", nil
	case "--list-all-zones":
		var out strings.Builder
		for title, settings := range f.zones {
			name, _, _ := strings.Cut(title, " ")
			out.WriteString(title + "\n" + settings + "  rich rules: \n")
			for line := range strings.Lines(f.files[list]) {
				if text, ok := strings.CutPrefix(line, name+" "); ok {
					out.WriteString("\t" + text)
				}
			}
			out.WriteString("\n")
		}
		return out.String(), nil
	}
	zone := strings.TrimPrefix(args[0], "--zone=")
	var failed error
	done := 0
	for _, arg := range args[1:] {
		option, text, _ := strings.Cut(arg, "=")
		line := zone + " " + text + "\n"
		err := f.change(list+" "+option+" "+line, func() error {
			if option == "--add-rich-rule" && !strings.Contains(f.files[list], line) {
				f.files[list] += line
			}
			if option == "--remove-rich-rule" {
				f.files[list] = strings.Replace(f.files[list], line, "", 1)
			}
			return nil
		})
		if err != nil {
			failed = err
			continue
		}
		done++
	}
	if done > 0 {
		failed = nil
	}
	return "", failed
}

// apply runs the job and says whether it was cut short.
func (f *fakeServer) apply() (wasCut bool, err error) {
	defer func() {
		if r := recover(); r != nil {
			if _, ok := r.(cut); !ok {
				panic(r)
			}
			wasCut = true
		}
	}()
	return false, f.job().Apply(context.Background())
}

func (f *fakeServer) mustApply() {
	f.t.Helper()
	if _, err := f.apply(); err != nil {
		f.t.Fatal(err)
	}
}

// config is everything that opening changes.
func (f *fakeServer) config() map[string]string {
	files := maps.Clone(f.files)
	delete(files, pgaccess.RequestFile)
	for _, path := range []string{userRules, user6Rules, liveRules, permanentRules} {
		if text, ok := files[path]; ok { // the order of the rules does not matter
			files[path] = strings.Join(slices.Sorted(strings.Lines(text)), "")
		}
	}
	return files
}

func (f *fakeServer) wantOpen(open bool) {
	f.t.Helper()
	if !f.postgres.up || !f.bouncer.up || f.postgres.open != open || f.bouncer.open != open {
		f.t.Fatalf("want open %t, got PostgreSQL %+v, PgBouncer %+v", open, f.postgres, f.bouncer)
	}
}

// wantClosed wants the server as the installer left it, and a result that says so.
func (f *fakeServer) wantClosed() {
	f.t.Helper()
	f.wantOpen(false)
	if fresh := newFakeOn(f.t, f.family).config(); !maps.Equal(f.config(), fresh) {
		f.t.Fatalf("not as the installer left it: %q", f.config())
	}
	if f.postgres.hba != freshHBA || f.bouncer.hba != "" {
		f.t.Fatal("a service still uses the rules of the opening")
	}
	if f.result.Open || f.result.Sources != nil || f.result.At.IsZero() {
		f.t.Fatalf("result %+v", f.result)
	}
}
