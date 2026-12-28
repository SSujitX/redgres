package accessjob

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"net/netip"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/hostsystem"
	"github.com/SSujitX/redgres/internal/pgaccess"
)

const (
	targetsFile = "/etc/redgres/tls-targets"

	bouncerINI  = "/etc/pgbouncer/pgbouncer.ini"
	bouncerHBA  = "/etc/pgbouncer/redgres-hba.conf"
	bouncerUnit = "pgbouncer.service"

	systemctl = "/usr/bin/systemctl"

	postgresAccount = "postgres"
	socketDir       = "/run/postgresql"
	directPort      = 5432
	pooledPort      = 6432

	restartTime = 150 * time.Second
	commandTime = 30 * time.Second

	// Nobody needs so many, and more would only cost this job its memory. A role has a
	// membership for each role that it is in, and one for whoever made it.
	maxRoles   = 250_000
	maxMembers = 500_000
)

// cluster is what the installer recorded about this server.
type cluster struct {
	family         hostsystem.Family
	version, name  string
	bouncer        bool
	bouncerAccount string
}

func (c *cluster) dir() string    { return "/etc/postgresql/" + c.version + "/" + c.name }
func (c *cluster) listen() string { return c.dir() + "/conf.d/redgres-listen.conf" }
func (c *cluster) hba() string    { return c.dir() + "/pg_hba.conf" }
func (c *cluster) unit() string   { return c.family.PostgresUnit(c.version, c.name) }
func (c *cluster) bin() string    { return c.family.PostgresBin(c.version) + "/" }

func (c *cluster) ports() []string {
	ports := []string{strconv.Itoa(directPort)}
	if c.bouncer {
		ports = append(ports, strconv.Itoa(pooledPort))
	}
	return ports
}

// state is everything that this job sets.
type state struct {
	Postgres   bool   `json:"postgres"` // listens on every address
	HBA        string `json:"hba"`      // the block in pg_hba.conf
	Bouncer    bool   `json:"bouncer"`
	BouncerHBA string `json:"bouncer_hba"`
	Rules      []rule `json:"rules"`
}

func (s state) equal(t state) bool {
	order := func(rules []rule) []rule {
		return slices.SortedFunc(slices.Values(rules), func(a, b rule) int {
			return cmp.Or(cmp.Compare(a.Zone, b.Zone), cmp.Compare(a.Ports, b.Ports), cmp.Compare(a.Source, b.Source))
		})
	}
	return s.Postgres == t.Postgres && s.HBA == t.HBA && s.Bouncer == t.Bouncer && s.BouncerHBA == t.BouncerHBA &&
		slices.Equal(order(s.Rules), order(t.Rules))
}

var clusterName = regexp.MustCompile(`^([0-9]+)/([a-z0-9_-]+)$`)

// cluster fails when Redgres did not install this PostgreSQL, or when somebody
// changed the settings that open it.
func (j *Job) cluster() (*cluster, error) {
	unmanaged := func(err error) (*cluster, error) { return nil, fail(pgaccess.ReasonNotManaged, err) }
	body, err := j.System.Read(targetsFile, maxRequestBytes)
	if err != nil {
		return unmanaged(err)
	}
	c := cluster{family: j.family}
	for line := range strings.Lines(string(body)) {
		key, value, _ := strings.Cut(strings.TrimSuffix(line, "\n"), "=")
		switch key {
		case "postgres_cluster":
			if m := clusterName.FindStringSubmatch(value); m != nil {
				c.version, c.name = m[1], m[2]
			}
		case "pgbouncer":
			c.bouncer = value == "1"
		case "pgbouncer_user":
			c.bouncerAccount = value
		}
	}
	if c.version == "" {
		return unmanaged(errors.New("the installer recorded no PostgreSQL cluster"))
	}
	if c.bouncer && c.bouncerAccount != "postgres" && c.bouncerAccount != "pgbouncer" {
		return unmanaged(errors.New("the installer recorded no account for PgBouncer"))
	}
	if _, err := j.settings(&c); err != nil {
		return unmanaged(err)
	}
	return &c, nil
}

// observe reads the state. When only the firewall does not answer, the rest of it
// comes with the error.
func (j *Job) observe(ctx context.Context, c *cluster) (state, error) {
	s, err := j.settings(c)
	if err == nil {
		s.Rules, err = j.firewall().rules(ctx)
		err = fail(pgaccess.ReasonFirewall, err)
	}
	return s, err
}

// settings reads the state of both services from their files, and fails when they
// are not the ones that Redgres wrote.
func (j *Job) settings(c *cluster) (state, error) {
	var s state
	listen, err := j.System.Read(c.listen(), maxConfigBytes)
	if err != nil {
		return state{}, err
	}
	switch string(listen) {
	case listenOpen:
		s.Postgres = true
	case listenClosed:
	default:
		return state{}, errors.New(c.listen() + " is not what Redgres wrote")
	}
	hba, err := j.System.Read(c.hba(), maxConfigBytes)
	if err != nil {
		return state{}, err
	}
	if _, s.HBA, _, err = cutBlock(string(hba)); err != nil {
		return state{}, err
	}
	if c.bouncer {
		ini, err := j.System.Read(bouncerINI, maxConfigBytes)
		if err != nil {
			return state{}, err
		}
		if s.Bouncer, err = bouncerOpen(string(ini)); err != nil {
			return state{}, err
		}
		rules, err := j.System.Read(bouncerHBA, maxConfigBytes)
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			return state{}, err
		}
		s.BouncerHBA = string(rules)
	}
	return s, nil
}

// opened is the state in which the sources may connect.
func (j *Job) opened(ctx context.Context, c *cluster, host string, sources []string) (state, error) {
	if err := j.checkSettings(ctx, c); err != nil {
		return state{}, err
	}
	refused, others, err := j.roles(ctx, c)
	if err != nil {
		return state{}, fail(pgaccess.ReasonPostgres, err)
	}
	want := state{Postgres: true, HBA: postgresBlock(host, sources, refused), Bouncer: c.bouncer}
	if c.bouncer {
		own, err := j.System.Addresses()
		if err != nil {
			return state{}, err
		}
		want.BouncerHBA = bouncerRules(sources, refused, others, own)
	}
	want.Rules, err = j.firewall().wanted(ctx, c.ports(), sources)
	return want, fail(pgaccess.ReasonFirewall, err)
}

// checkSettings finds a setting elsewhere that decides over the ones of this
// job, such as listen_addresses set with ALTER SYSTEM.
func (j *Job) checkSettings(ctx context.Context, c *cluster) error {
	rows, err := j.psql(ctx, c, `SELECT current_setting('port') || '|' || current_setting('hba_file') || '|' ||
		(SELECT sourcefile FROM pg_catalog.pg_file_settings WHERE name = 'listen_addresses' ORDER BY seqno DESC LIMIT 1)`)
	if err != nil {
		return fail(pgaccess.ReasonPostgres, err)
	}
	if want := strconv.Itoa(directPort) + "|" + c.hba() + "|" + c.listen(); len(rows) != 1 || rows[0] != want {
		return fail(pgaccess.ReasonNotManaged, fmt.Errorf("PostgreSQL uses %q, not %q", rows, want))
	}
	return nil
}

// roles returns those that may do more than use a project database, by themselves or
// as a member of another role, and the others. PostgreSQL only lists them, in one
// question, so that both lists are of the same moment. Whoever may create roles decides
// how long a chain of members gets, and PostgreSQL can take minutes to follow one.
func (j *Job) roles(ctx context.Context, c *cluster) (refused, others []string, err error) {
	found, err := j.psql(ctx, c, `(SELECT CASE WHEN rolsuper OR rolcreaterole OR rolreplication
				OR rolname IN ('redgres_admin', 'pg_execute_server_program', 'pg_read_server_files', 'pg_write_server_files')
				THEN '!' ELSE '=' END || oid || ' ' || rolname::text
			FROM pg_catalog.pg_roles LIMIT `+strconv.Itoa(maxRoles)+`)
		UNION ALL (SELECT '+' || roleid || ' ' || member FROM pg_catalog.pg_auth_members LIMIT `+strconv.Itoa(maxMembers)+`)`)
	if errors.Is(err, context.DeadlineExceeded) {
		// PostgreSQL has just answered another question, so this one is too much for it.
		return nil, nil, fail(pgaccess.ReasonTooManyRoles, err)
	}
	if err != nil {
		return nil, nil, err
	}
	names := map[string]string{}     // by OID, like all that follows
	members := map[string][]string{} // of a role; the same one twice when two others granted it
	var next []string                // powerful roles whose members are still to come
	for _, row := range found {
		oid, rest, ok := strings.Cut(row[1:], " ")
		switch {
		case ok && row[0] == '+':
			members[oid] = append(members[oid], rest)
		case ok && row[0] == '!':
			names[oid] = rest
			next = append(next, oid)
		case ok && row[0] == '=':
			names[oid] = rest
		default:
			return nil, nil, errors.New("PostgreSQL lists its roles in another way")
		}
	}
	if grants := len(found) - len(names); len(names) >= maxRoles || grants >= maxMembers {
		return nil, nil, fail(pgaccess.ReasonTooManyRoles, fmt.Errorf("PostgreSQL has %d roles and %d memberships, or more", len(names), grants))
	}
	powerful := map[string]bool{}
	for len(next) > 0 {
		oid := next[len(next)-1]
		next = next[:len(next)-1]
		if !powerful[oid] {
			powerful[oid] = true
			next = append(next, members[oid]...)
		}
	}
	refused = slices.Clone(ownRoles)
	for oid, name := range names {
		switch {
		case strings.HasPrefix(name, "pg_"): // of PostgreSQL itself, and nobody signs in as one
		case powerful[oid]:
			refused = append(refused, name)
		default:
			others = append(others, name)
		}
	}
	slices.Sort(refused)
	slices.Sort(others)
	return slices.Compact(refused), others, nil
}

// put brings the server into a state, from any other one. Rules that refuse are
// in force before a service listens outside, and go after it stopped doing so.
// The firewall opens last and closes first. A cut at any point leaves a server
// that lets in nobody whom neither state lets in.
//
// A failure stops the opening. Closing, and the way back, do as much as they can.
func (j *Job) put(ctx context.Context, c *cluster, want state, back bool) error {
	steps := []func() error{
		func() error { return fail(pgaccess.ReasonFirewall, j.firewall().remove(ctx, want.Rules)) },
		func() error { return fail(pgaccess.ReasonPostgres, j.putPostgres(ctx, c, want)) },
		func() error { return fail(pgaccess.ReasonPgBouncer, j.putBouncer(ctx, c, want)) },
		func() error { return fail(pgaccess.ReasonFirewall, j.firewall().add(ctx, want.Rules)) },
	}
	var failed error
	for _, step := range steps {
		failed = errors.Join(failed, step())
		if failed != nil && !back && (want.Postgres || want.Bouncer) {
			break
		}
	}
	return failed
}

func (j *Job) putPostgres(ctx context.Context, c *cluster, want state) error {
	if want.Postgres {
		if err := j.writeBlock(c, want.HBA); err != nil {
			return err
		}
		// A server that is down cannot be asked. It reads the file when it starts.
		if at, err := j.System.Listening(postgresAccount, directPort); err == nil && len(at) > 0 {
			if err := j.checkRules(ctx, c); err != nil {
				return err
			}
		}
	}
	text := listenClosed
	if want.Postgres {
		text = listenOpen
	}
	if err := j.write(c.listen(), text, ""); err != nil {
		return err
	}
	// The address is read only at start.
	if j.listensAs(postgresAccount, directPort, want.Postgres) == nil {
		if err := j.reloadPostgres(ctx, c); err != nil {
			return err
		}
	} else if err := j.restart(ctx, c.unit()); err != nil {
		return err
	}
	if err := j.ready(ctx, c, postgresAccount, directPort, want.Postgres); err != nil {
		return err
	}
	if want.Postgres {
		return nil
	}
	if err := j.writeBlock(c, want.HBA); err != nil {
		return err
	}
	return j.reloadPostgres(ctx, c)
}

func (j *Job) putBouncer(ctx context.Context, c *cluster, want state) error {
	if !c.bouncer {
		return nil
	}
	if want.Bouncer {
		if err := j.write(bouncerHBA, want.BouncerHBA, bouncerINI); err != nil {
			return err
		}
	}
	// The rules stay until it no longer listens outside. Before that, the scripts that
	// bring a new certificate can make it read this file.
	if err := j.writeBouncer(want.Bouncer, want.Bouncer); err != nil {
		return err
	}
	if j.listensAs(c.bouncerAccount, pooledPort, want.Bouncer) == nil {
		if _, err := j.bouncerAdmin(ctx, c, "RELOAD"); err != nil {
			return err
		}
	} else if err := j.restart(ctx, bouncerUnit); err != nil {
		return err
	}
	if err := j.ready(ctx, c, c.bouncerAccount, pooledPort, want.Bouncer); err != nil {
		return err
	}
	if want.Bouncer {
		return j.checkBouncer(ctx, c)
	}
	if err := j.writeBouncer(false, true); err != nil {
		return err
	}
	if _, err := j.bouncerAdmin(ctx, c, "RELOAD"); err != nil {
		return err
	}
	if want.BouncerHBA == "" {
		return j.System.Remove(bouncerHBA)
	}
	return j.write(bouncerHBA, want.BouncerHBA, bouncerINI)
}

func (j *Job) writeBouncer(open, rules bool) error {
	ini, err := j.System.Read(bouncerINI, maxConfigBytes)
	if err != nil {
		return err
	}
	return j.write(bouncerINI, setBouncer(string(ini), open, rules), "")
}

// write leaves a file alone that says the same already.
func (j *Job) write(path, text, like string) error {
	// Closing reads these files first. The number of roles is not up to this job.
	if len(text) > maxConfigBytes {
		return fail(pgaccess.ReasonTooManyRoles, fmt.Errorf("%s would get larger than %d bytes", path, maxConfigBytes))
	}
	now, err := j.System.Read(path, maxConfigBytes)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && string(now) == text {
		return nil
	}
	return j.System.Write(path, []byte(text), like)
}

func (j *Job) writeBlock(c *cluster, block string) error {
	now, err := j.System.Read(c.hba(), maxConfigBytes)
	if err != nil {
		return err
	}
	text, err := setBlock(string(now), block)
	if err != nil {
		return err
	}
	return j.write(c.hba(), text, "")
}

// checkRules asks PostgreSQL about the file before it is used. With one bad line
// in it, a reload does nothing and a restart fails.
func (j *Job) checkRules(ctx context.Context, c *cluster) error {
	rows, err := j.psql(ctx, c, `SELECT pg_catalog.count(*) FILTER (WHERE error IS NOT NULL) || '|' ||
		pg_catalog.count(*) FILTER (WHERE type LIKE 'host%' AND auth_method <> 'reject' AND address NOT IN ('127.0.0.1', '127.0.0.0', '::1', 'localhost', 'samehost'))
		FROM pg_catalog.pg_hba_file_rules`)
	if err != nil {
		return err
	}
	bad, open, ok := strings.Cut(strings.Join(rows, ""), "|")
	if !ok || bad != "0" {
		return fmt.Errorf("pg_hba.conf has %s lines that PostgreSQL does not accept; see pg_hba_file_rules", bad)
	}
	now, err := j.settings(c)
	if err != nil {
		return err
	}
	_, sources := readBlock(now.HBA)
	if all, err := strconv.Atoi(open); err == nil && all > len(sources) {
		j.Log.Warn("pg_hba.conf has lines of its own that let other computers in; they count as well", "lines", all-len(sources))
	}
	return nil
}

// reloadPostgres returns when the server has read its files again.
func (j *Job) reloadPostgres(ctx context.Context, c *cluster) error {
	const read = "SELECT pg_catalog.pg_conf_load_time()"
	before, err := j.psql(ctx, c, read)
	if err != nil {
		return err
	}
	if _, err := j.psql(ctx, c, "SELECT pg_catalog.pg_reload_conf()"); err != nil {
		return err
	}
	return j.wait(ctx, j.patience, func() error {
		now, err := j.psql(ctx, c, read)
		if err == nil && slices.Equal(now, before) {
			err = errors.New("PostgreSQL did not read its files again")
		}
		return err
	})
}

func (j *Job) restart(ctx context.Context, unit string) error {
	ctx, stop := context.WithTimeout(ctx, restartTime)
	defer stop()
	// Taking a change back can be the third start within seconds; systemd would
	// refuse one more.
	_, _ = j.System.Run(ctx, "", systemctl, "reset-failed", unit)
	_, err := j.System.Run(ctx, "", systemctl, "restart", unit)
	return err
}

// ready waits until the service listens where it should and answers on loopback.
func (j *Job) ready(ctx context.Context, c *cluster, account string, port int, open bool) error {
	// systemd waits for the start, so an address that is missing now stays missing.
	if err := j.wait(ctx, j.patience/10, func() error { return j.listensAs(account, port, open) }); err != nil {
		return err
	}
	return j.wait(ctx, j.patience, func() error {
		_, err := j.System.Run(ctx, account, c.bin()+"pg_isready", "-q", "-h", "127.0.0.1", "-p", strconv.Itoa(port), "-t", "5")
		return err
	})
}

func (j *Job) listening(c *cluster, s state) error {
	err := fail(pgaccess.ReasonPostgres, j.listensAs(postgresAccount, directPort, s.Postgres))
	if c.bouncer {
		err = errors.Join(err, fail(pgaccess.ReasonPgBouncer, j.listensAs(c.bouncerAccount, pooledPort, s.Bouncer)))
	}
	return err
}

func (j *Job) listensAs(account string, port int, open bool) error {
	at, err := j.System.Listening(account, port)
	if err != nil {
		return err
	}
	// Both services go on with IPv6 alone when another program has the port on one
	// IPv4 address.
	if open && slices.Contains(at, netip.IPv4Unspecified()) || !open && len(at) > 0 && !slices.ContainsFunc(at, outside) {
		return nil
	}
	return fmt.Errorf("port %d listens on %v; another program may use it", port, at)
}

func (j *Job) wait(ctx context.Context, limit time.Duration, check func() error) error {
	deadline := time.Now().Add(limit)
	for {
		err := check()
		if err == nil || time.Now().After(deadline) {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(j.poll):
		}
	}
}

// endOthers ends the connections of computers that may no longer connect. Both
// servers look at their rules only when a connection starts.
func (j *Job) endOthers(ctx context.Context, c *cluster, sources []string) error {
	allowed := []netip.Prefix{netip.MustParsePrefix("127.0.0.0/8"), netip.MustParsePrefix("::1/128")}
	own, err := j.System.Addresses()
	if err != nil {
		return err
	}
	for _, addr := range own {
		allowed = append(allowed, netip.PrefixFrom(addr, addr.BitLen()))
	}
	for _, source := range sources {
		prefix, err := netip.ParsePrefix(source)
		if err != nil {
			return err
		}
		allowed = append(allowed, prefix)
	}
	// Both lists now: waiting for the one then counts for the other.
	direct, err := j.strangers(directPort, allowed)
	if err != nil {
		return err
	}
	pooled, err := j.strangers(pooledPort, allowed)
	if err != nil {
		return err
	}
	// Those that are logged in go at once, also when a login keeps the first wait busy.
	if c.bouncer {
		if err := j.endPooled(ctx, c, allowed); err != nil && !errors.Is(err, errStays) {
			return fail(pgaccess.ReasonPgBouncer, err)
		}
	}
	err = j.endOn(ctx, directPort, direct, func() error { return j.endDirect(ctx, c, allowed) })
	if errors.Is(err, errStays) {
		err = j.endByRestart(ctx, c, c.unit(), postgresAccount, directPort)
	}
	if err != nil || !c.bouncer {
		return fail(pgaccess.ReasonPostgres, err)
	}
	err = j.endOn(ctx, pooledPort, pooled, func() error { return j.endPooled(ctx, c, allowed) })
	if errors.Is(err, errStays) {
		err = j.endByRestart(ctx, c, bouncerUnit, c.bouncerAccount, pooledPort)
	}
	return fail(pgaccess.ReasonPgBouncer, err)
}

var errStays = errors.New("a connection does not end")

// endOn repeats end until every connection of the list is gone. One that is still
// logging in cannot be ended yet, and PostgreSQL lets it in by the rules from before
// the change. Newer connections meet the new rules.
func (j *Job) endOn(ctx context.Context, port int, list []netip.AddrPort, end func() error) error {
	var failed error
	err := j.wait(ctx, j.login, func() error {
		if failed = end(); failed != nil {
			return nil
		}
		now, err := j.System.Connected(port)
		if err == nil && slices.ContainsFunc(now, func(a netip.AddrPort) bool { return slices.Contains(list, a) }) {
			err = errStays
		}
		return err
	})
	return errors.Join(err, failed)
}

func (j *Job) endByRestart(ctx context.Context, c *cluster, unit, account string, port int) error {
	j.Log.Warn("restarting to end the connections of computers that may no longer connect", "unit", unit)
	if err := j.restart(ctx, unit); err != nil {
		return err
	}
	return j.ready(ctx, c, account, port, true)
}

// strangers returns the connections of computers that may not connect.
func (j *Job) strangers(port int, allowed []netip.Prefix) ([]netip.AddrPort, error) {
	found, err := j.System.Connected(port)
	return slices.DeleteFunc(found, func(a netip.AddrPort) bool { return within(allowed, a.Addr()) }), err
}

func within(allowed []netip.Prefix, addr netip.Addr) bool {
	return slices.ContainsFunc(allowed, func(p netip.Prefix) bool { return p.Contains(addr) })
}

func (j *Job) endDirect(ctx context.Context, c *cluster, allowed []netip.Prefix) error {
	list := make([]string, len(allowed))
	for i, prefix := range allowed {
		list[i] = prefix.String()
	}
	_, err := j.psql(ctx, c, `SELECT pg_catalog.pg_terminate_backend(pid) FROM pg_catalog.pg_stat_activity
		WHERE client_addr IS NOT NULL AND NOT client_addr <<= ANY ('{`+strings.Join(list, ",")+`}'::inet[])`)
	return err
}

func (j *Job) endPooled(ctx context.Context, c *cluster, allowed []netip.Prefix) error {
	others, err := j.pooled(ctx, c, allowed)
	if err != nil {
		return err
	}
	for _, id := range others {
		_, killed := j.bouncerAdmin(ctx, c, "KILL_CLIENT "+id)
		if killed == nil {
			continue
		}
		// It can have left by itself. If not, PgBouncer is too old for the command.
		now, err := j.pooled(ctx, c, allowed)
		if err != nil {
			return err
		}
		if slices.Contains(now, id) {
			return fmt.Errorf("%w: %w", errStays, killed)
		}
	}
	return nil
}

// pooled returns the IDs of the clients of PgBouncer that may not connect.
func (j *Job) pooled(ctx context.Context, c *cluster, allowed []netip.Prefix) ([]string, error) {
	clients, err := j.bouncerAdmin(ctx, c, "SHOW CLIENTS")
	if err != nil {
		return nil, err
	}
	var others []string
	for _, client := range clients {
		// A client on this server's socket has no address.
		if addr, err := netip.ParseAddr(client["addr"]); err == nil && !within(allowed, addr.Unmap()) {
			others = append(others, client["id"])
		}
	}
	return others, nil
}

// checkBouncer makes sure that PgBouncer took the rules: with a bad file it goes
// on with what it had.
func (j *Job) checkBouncer(ctx context.Context, c *cluster) error {
	settings, err := j.bouncerAdmin(ctx, c, "SHOW CONFIG")
	if err != nil {
		return err
	}
	found := map[string]string{}
	for _, setting := range settings {
		found[setting["key"]] = setting["value"]
	}
	if found["auth_type"] != "hba" || found["auth_hba_file"] != bouncerHBA {
		return fmt.Errorf("PgBouncer uses auth_type %q with the rules in %q", found["auth_type"], found["auth_hba_file"])
	}
	return nil
}

// psql returns the first column of a query, byte for byte: a role name need not
// be valid UTF-8. The search path keeps out operators and functions that a project
// could have put into this database: they would run as the superuser.
func (j *Job) psql(ctx context.Context, c *cluster, query string) ([]string, error) {
	ctx, stop := context.WithTimeout(ctx, commandTime)
	defer stop()
	out, err := j.System.Run(ctx, postgresAccount, c.bin()+"psql", "-X", "-q", "-A", "-t", "-0", "-v", "ON_ERROR_STOP=1",
		"-d", "host="+socketDir+" port="+strconv.Itoa(directPort)+" user=postgres dbname=postgres client_encoding=SQL_ASCII options='-c search_path=pg_catalog'", "-c", query)
	if err != nil {
		return nil, err
	}
	return strings.FieldsFunc(out, func(r rune) bool { return r == 0 }), nil
}

// bouncerAdmin sends a command to the console of PgBouncer. It lets in the
// account it runs as over its socket, without a password.
func (j *Job) bouncerAdmin(ctx context.Context, c *cluster, command string) ([]map[string]string, error) {
	ctx, stop := context.WithTimeout(ctx, commandTime)
	defer stop()
	dir := socketDir
	if c.family == hostsystem.RHEL {
		dir = "/run/pgbouncer" // where its package lets it write
	}
	out, err := j.System.Run(ctx, c.bouncerAccount, c.bin()+"psql", "-X", "-q", "-A", "-F", "\t", "-P", "footer=off", "-v", "ON_ERROR_STOP=1",
		"-d", "host="+dir+" port="+strconv.Itoa(pooledPort)+" user=pgbouncer dbname=pgbouncer", "-c", command)
	if err != nil {
		return nil, err
	}
	var rows []map[string]string
	var names []string
	for line := range strings.Lines(out) {
		fields := strings.Split(strings.TrimSuffix(line, "\n"), "\t")
		if names == nil {
			names = fields
			continue
		}
		row := map[string]string{}
		for i, field := range fields {
			if i < len(names) {
				row[names[i]] = field
			}
		}
		rows = append(rows, row)
	}
	return rows, nil
}
