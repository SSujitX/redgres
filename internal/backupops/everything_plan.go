package backupops

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"os"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/buildinfo"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/SSujitX/redgres/internal/securefile"
	"github.com/jackc/pgx/v5"
)

const redisUsersName = "redis-users.acl" // in a backup

// PlanEverything says what a restore of everything would do here with the files in
// backupwork.FilesDir, or with single one that only adds databases to what came before. It
// changes nothing. What stands in the way is in the plan. The error is for a server that
// cannot be asked at all, and fs.ErrNotExist when there are no opened files.
func PlanEverything(ctx context.Context, cfg config.Config, single bool) (*backupwork.Plan, error) {
	j, err := planner(cfg)
	if err != nil {
		return nil, err
	}
	p, err := j.plan(ctx, single)
	if err != nil {
		return nil, err
	}
	p.close()
	return &p.Plan, nil
}

// OldOwner is the account in the opened files, or nil when there is none that could
// come along. auth.Verify tells whether a password belongs to it.
func OldOwner(ctx context.Context, cfg config.Config) (*backupwork.Owner, error) {
	j, err := planner(cfg)
	if err != nil {
		return nil, err
	}
	files, _, err := openFiles()
	if err != nil {
		return nil, err
	}
	defer files.close()
	said, err := j.lookAtState(ctx, files)
	return said.OldOwner, err
}

func planner(cfg config.Config) (*restoreJob, error) {
	if runtime.GOOS != "linux" || os.Geteuid() != 0 {
		return nil, errors.New("only root on the Linux host can restore everything")
	}
	j, err := newRestoreJob(cfg, slog.New(slog.DiscardHandler))
	if err == nil {
		j.redis.look = true
	}
	return j, err
}

// planned is a plan with the files that it is about.
type planned struct {
	backupwork.Plan
	files   *chosen
	single  bool   // for an order with Only
	cluster string // system identifier of PostgreSQL
	present int    // databases that somebody made
	same    bool   // the account here is that of the old server
}

func (p *planned) close() {
	if p.files != nil {
		p.files.close()
	}
}

// refuse keeps the first reason.
func (p *planned) refuse(err error) {
	if err == nil || p.Refused != "" {
		return
	}
	why := reasonOf(err)
	p.Refused, p.Detail = why.code, why.detail
	if why.need > 0 {
		p.NeedBytes, p.FreeBytes = why.need, why.free
	}
}

// openFiles opens what the command unlocked. It lies in a folder of root, but what is
// in it is as foreign as before.
func openFiles() (_ *chosen, _ *backupwork.Contents, err error) {
	dir, err := securefile.OpenDir(backupwork.FilesDir)
	if err != nil {
		return nil, nil, err
	}
	c := &chosen{dir: dir}
	defer func() {
		if err != nil {
			c.close()
		}
	}()
	contents, err := c.readContents()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, fmt.Errorf("the files were not unlocked to the end: %w", err)
	}
	if err == nil {
		err = c.readInventory()
	}
	if err == nil {
		err = c.complete()
	}
	if err == nil {
		err = c.bounded()
	}
	if err != nil {
		return nil, nil, failedf(backupwork.FailedDamaged, "%w", err)
	}
	return c, contents, nil
}

// bounded refuses more databases than any file has dumps of, because the record of the
// restore has to hold them all.
func (c *chosen) bounded() error {
	if n, others := len(c.inventory.Databases), len(c.unsaved()); max(n, others) > backupwork.MaxFiles {
		return fmt.Errorf("the inventory names %d databases, and %d that are not in the file", n, others)
	}
	return nil
}

// unsaved names the databases that the old server had and that are not in the file, each
// with the reason in Failed. They stay there, and somebody has to know that.
func (c *chosen) unsaved() (list []backupwork.Outcome) {
	add := func(name, failed string) {
		if backupwork.ValidName(name) && !slices.ContainsFunc(list, func(o backupwork.Outcome) bool { return o.Name == name }) &&
			!slices.ContainsFunc(c.inventory.Databases, func(d backupwork.Database) bool { return d.Name == name }) {
			list = append(list, backupwork.Outcome{Name: name, Failed: failed})
		}
	}
	for _, one := range c.inventory.Missing {
		add(one.Name, backupwork.FailedMissing)
	}
	for _, one := range c.inventory.Outside {
		if one.Kind == "database" {
			add(one.Name, backupwork.FailedOutside)
		}
	}
	return list
}

// complete checks that all files are there with their size. Their checksums were right
// when they were unlocked, and each is checked again when it is used.
func (c *chosen) complete() error {
	for _, f := range c.files {
		file, err := c.read(f.Name)
		if err != nil {
			return err
		}
		info, err := file.Stat()
		if err = errors.Join(err, file.Close()); err != nil {
			return err
		}
		if info.Size() != f.Bytes {
			return fmt.Errorf("%q has %d bytes instead of %d", f.Name, info.Size(), f.Bytes)
		}
	}
	for _, one := range []struct{ name, part string }{{redisDumpName, backup.PartRedis}, {redisUsersName, backup.PartRedis}, {stateName, backup.PartRecords}} {
		if c.lacks(one.part) {
			continue
		}
		if _, err := c.named(one.name); err != nil {
			return err
		}
	}
	return nil
}

func (c *chosen) named(name string) (chosenFile, error) {
	i := slices.IndexFunc(c.files, func(f chosenFile) bool { return f.Name == name })
	if i < 0 {
		return chosenFile{}, failedf(backupwork.FailedDamaged, "%s is not in the file", name)
	}
	return c.files[i], nil
}

// plan looks at the files and at this server.
func (j *restoreJob) plan(ctx context.Context, single bool) (*planned, error) {
	p := &planned{Plan: backupwork.Plan{Databases: []backupwork.PlannedDatabase{}}, single: single}
	p.Redgres.Here = buildinfo.Version
	files, contents, err := openFiles()
	if errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	if err != nil {
		p.refuse(err)
		return p, nil
	}
	in := files.inventory
	p.files = files
	p.Backup, p.MadeAt, p.Tested = contents.Backup, contents.MadeAt.UTC(), contents.Tested
	p.Host, p.Redgres.File = plain(in.Server), plain(in.Redgres)
	p.Postgres.File, p.Redis.File = versionText(in.PostgreSQL), plain(in.Redis)
	p.Users, p.RedisKeys = len(in.Roles), in.RedisData.Keys
	for _, part := range []string{backup.PartRedis, backup.PartRecords} {
		if i := slices.IndexFunc(in.Without, func(g backup.Gap) bool { return g.IsWithout() && g.Part == part }); i >= 0 {
			p.Without = append(p.Without, in.Without[i])
		}
	}
	if olderVersion(p.Redgres.Here, p.Redgres.File) {
		p.refuse(failedf(backupwork.FailedNewerRedgres, "the file is from Redgres %s", p.Redgres.File))
	}
	for _, look := range []func(context.Context, *planned) error{j.planState, j.planPostgres, j.planRedis} {
		p.refuse(look(ctx, p))
		if ctx.Err() != nil {
			p.close()
			return nil, ctx.Err()
		}
	}
	return p, nil
}

var productVersion = regexp.MustCompile(`^v?([0-9]{1,6})\.([0-9]{1,6})\.([0-9]{1,6})(-[0-9A-Za-z.-]+)?$`)

// olderVersion compares two versions of Redgres. One without a number is not compared:
// what counts in the end is the schema of the control state.
func olderVersion(here, file string) bool {
	a, b := productVersion.FindStringSubmatch(here), productVersion.FindStringSubmatch(file)
	if a == nil || b == nil {
		return false
	}
	for i := 1; i <= 3; i++ {
		x, _ := strconv.Atoi(a[i])
		y, _ := strconv.Atoi(b[i])
		if x != y {
			return x < y
		}
	}
	return a[4] != "" && b[4] == "" // the first tries of a version are older than it
}

// versionText writes 180007 as 18.7.
func versionText(number int) string { return fmt.Sprintf("%d.%d", number/10000, number%10000) }

func (j *restoreJob) planState(ctx context.Context, p *planned) error {
	said, err := j.lookAtState(ctx, p.files)
	if err != nil {
		return err
	}
	if said.OldOwner != nil {
		p.OldOwner = said.OldOwner.Name
	}
	p.PresentOwner, p.same = said.Owner, said.Same
	if said.Newer {
		return failedf(backupwork.FailedNewerRedgres, "the control state is from a newer Redgres")
	}
	return nil
}

// withoutAccount says why the account of the old server does not come along with an order,
// or nothing when it does or is here already.
func (p *planned) withoutAccount(order backupwork.Order) string {
	switch {
	case len(order.Only) > 0 || order.Owner != nil || p.same:
		return ""
	case p.OldOwner == "":
		return backupwork.FailedMissing
	}
	return backupwork.FailedNotStarted // root did not type its password
}

// lookAtState asks both control states and changes neither.
func (j *restoreJob) lookAtState(ctx context.Context, files *chosen) (stateSaid, error) {
	if files.lacks(backup.PartRecords) {
		return j.state(ctx, stateWork{}, nil)
	}
	old, err := files.state(ctx)
	if err != nil {
		return stateSaid{}, err
	}
	defer old.Close()
	return j.state(ctx, stateWork{}, old)
}

func (c *chosen) state(ctx context.Context) (*os.File, error) {
	f, err := c.named(stateName)
	if err != nil {
		return nil, err
	}
	if f.Bytes > maxState {
		return nil, failedf(backupwork.FailedDamaged, "the control state has %d bytes", f.Bytes)
	}
	return c.take(ctx, f)
}

// emptyCluster are the databases of a server on which nobody has made one.
var emptyCluster = []string{"template0", "template1", "postgres", vaultDatabase}

func (j *restoreJob) planPostgres(ctx context.Context, p *planned) error {
	if err := j.openPostgres(ctx, 0); err != nil {
		return err
	}
	defer j.closePostgres()
	var number int
	if err := j.server.admin.QueryRow(ctx, `SELECT current_setting('server_version_num')::int, (SELECT system_identifier::text FROM pg_control_system())`).Scan(&number, &p.cluster); err != nil {
		return failed(backupwork.FailedPostgres, withoutText(err))
	}
	p.Postgres.Here = versionText(number)
	rows, _ := j.server.admin.Query(ctx, `SELECT datname FROM pg_database`)
	present, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return withoutText(err)
	}
	present = slices.DeleteFunc(present, func(name string) bool { return slices.Contains(emptyCluster, name) })
	p.present = len(present)
	p.refuse(j.server.reads(p.Postgres.File))
	p.refuse(j.server.safeEnough(ctx))

	can, err := j.able(ctx)
	if err != nil {
		return err
	}
	size := int64(0)
	for _, d := range p.files.inventory.Databases {
		one := backupwork.PlannedDatabase{Name: d.Name, Bytes: d.Bytes}
		file, _, err := p.files.dumpOf(d.Name)
		one.Untried = err == nil && p.files.untried(d.Name)
		one.Untested = err == nil && !file.Verified && !one.Untried
		if err == nil && slices.Contains(present, d.Name) {
			err = failedf(backupwork.FailedName, "%q exists", d.Name)
		}
		if err == nil {
			one.Approve, err = j.possible(ctx, can, d)
		}
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			why := reasonOf(err)
			one.Failed, one.Detail = why.code, why.detail
		} else {
			size += d.Bytes
		}
		p.Databases = append(p.Databases, one)
	}
	for _, one := range p.files.unsaved() {
		if slices.Contains(present, one.Name) {
			one.Failed = backupwork.FailedName
		}
		p.Databases = append(p.Databases, backupwork.PlannedDatabase{Name: one.Name, Failed: one.Failed})
	}
	room, err := j.server.room(ctx, size+dumpSizeOf(p.files))
	p.NeedBytes, p.FreeBytes = room.need, room.free
	return err
}

// dumpSizeOf is what Redis writes. Its data lie on the same disk, unless somebody moved
// them, and it looks for room itself again.
func dumpSizeOf(files *chosen) int64 {
	if dump, err := files.redisDump(); err == nil {
		return dump.Bytes
	}
	return 0
}

// abilities are what this server has for databases of others.
type abilities struct {
	extensions map[string]bool // true when only a superuser can make it
	locales    map[string]bool // nil when nobody knows
}

func (j *restoreJob) able(ctx context.Context) (can abilities, err error) {
	can.extensions = map[string]bool{}
	var name string
	var super bool
	rows, _ := j.server.admin.Query(ctx, `SELECT name, bool_and(superuser AND NOT trusted) FROM pg_available_extension_versions GROUP BY name`)
	if _, err := pgx.ForEachRow(rows, []any{&name, &super}, func() error { can.extensions[name] = super; return nil }); err != nil {
		return can, withoutText(err)
	}
	out := boundedBuffer{most: 1 << 20}
	if (tool{as: j.postgres, path: "/usr/bin/locale", args: []string{"-a"}, stdout: &out}).run(ctx) == nil {
		can.locales = map[string]bool{"C": true, "POSIX": true}
		for line := range strings.Lines(out.String()) {
			can.locales[localeName(strings.TrimSpace(line))] = true
		}
	}
	return can, nil
}

// localeName writes en_US.UTF-8 and en_US.utf8 in one way.
func localeName(name string) string {
	language, set, _ := strings.Cut(name, ".")
	return language + "." + strings.ReplaceAll(strings.ToLower(set), "-", "")
}

// approve names the extensions of a database that root has to say yes to: those that only
// a superuser can make here and that the console does not offer. One that it offers is
// made without a question (ADR-028, point 13). An extension that is not installed here
// is refused, whoever would make it.
func (can abilities) approve(extensions []backupwork.Extension) (approve []string, err error) {
	for _, x := range extensions {
		super, there := can.extensions[x.Name]
		if !there {
			return nil, noExtension(x.Name, errors.New("it is not installed on this server"))
		}
		if super && !offered(x.Name) {
			approve = append(approve, x.Name)
		}
	}
	return approve, nil
}

// possible says why a database cannot come back here, as far as that can be seen before
// it is tried. approve are the extensions that root has to say yes to.
func (j *restoreJob) possible(ctx context.Context, can abilities, d backupwork.Database) (approve []string, err error) {
	if j.policy.DatabaseDenied(d.Name) {
		return nil, failedf(backupwork.FailedNotAllowed, "%q is not a project", d.Name)
	}
	if err := j.mayOwn(ctx, d.Owner); err != nil {
		return nil, err
	}
	if approve, err = can.approve(d.Extensions); err != nil {
		return nil, err
	}
	for _, name := range []string{d.Collate, d.Ctype} {
		if can.locales != nil && !can.locales[name] && !can.locales[localeName(name)] {
			return nil, &restoreError{code: backupwork.FailedUnsupported, detail: plain(name), err: fmt.Errorf("the locale %q is not on this server", name)}
		}
	}
	return approve, nil
}

// mayOwn refuses roles that a project cannot have, and those that are here and are more
// than that.
func (j *restoreJob) mayOwn(ctx context.Context, role string) error {
	err := failedf(backupwork.FailedNotAllowed, "%q cannot own a project", role)
	if !j.policy.OwnerDenied(role) && role != adminRole {
		var there, ours bool
		if there, err = roleExists(ctx, j.server.admin, role); err == nil && there {
			if slices.ContainsFunc(j.left, func(l leftover) bool { return l.Role != nil && l.Role.Name == role }) {
				return failedf(backupwork.FailedInternal, "the role %q is left from an earlier restore and cannot be removed", role)
			}
			if ours, err = j.server.ours(ctx, role); err == nil && !ours {
				err = failedf(backupwork.FailedNotAllowed, "the role %q exists and does not belong to Redgres", role)
			}
		}
	}
	var known *restoreError
	if errors.As(err, &known) {
		known.detail = plain(role)
	}
	return err
}

func (j *restoreJob) planRedis(ctx context.Context, p *planned) error {
	without := p.files.lacks(backup.PartRedis)
	if !without {
		users, err := p.files.users(ctx)
		if err != nil {
			return err
		}
		p.RedisUsers = len(users.names)
	}
	version, settings, err := j.redis.settings(ctx)
	if err != nil {
		return err
	}
	p.Redis.Here = plain(version)
	keys, err := j.redis.countKeys(ctx)
	if err != nil {
		return err
	}
	functions, err := j.redis.ask(ctx, "FUNCTION LIST")
	if err != nil {
		return err
	}
	empty := p.present == 0 && keys == 0 && strings.TrimSpace(functions) == ""
	note, err := readEverything()
	if err != nil {
		return err
	}
	// Single databases can be added whenever the record is about these files and this
	// cluster: keys go by themselves, so an empty server says nothing about them. Everything
	// can come once more when something of it had come back and the server is empty again.
	if note.Whole && note.Order.Backup == p.Backup && note.Cluster == p.cluster && (p.single || !empty || !note.brought()) {
		p.Restored = true
		return nil // Redis is not touched again
	}
	if !empty {
		detail := keptRedis
		if p.present > 0 {
			detail = strconv.Itoa(p.present)
		}
		p.refuse(&restoreError{code: backupwork.FailedNotEmpty, detail: detail, err: fmt.Errorf("%d databases and %d keys are here", p.present, keys)})
	}
	if without {
		return nil // the Redis here stays as it is
	}
	f, err := p.files.redisDump()
	if err != nil {
		return err
	}
	dump, err := p.files.take(ctx, f)
	if err != nil {
		return err
	}
	defer dump.Close()
	head, err := readDumpHead(io.NewSectionReader(dump, 0, f.Bytes))
	if err != nil {
		return failed(backupwork.FailedDamaged, err)
	}
	series, _ := release.RedisSeriesFromVersion(version)
	if !newestHelps(series, head.version) {
		_, _, err := j.redis.check(ctx, dump)
		return err
	}
	if _, _, err := j.redis.compose(ctx); err != nil {
		why := reasonOf(err)
		if why.code == backupwork.FailedUnsupported {
			why.detail = redisComposeFile
		}
		return why
	}
	p.RedisChanges = true
	limit, _ := redisBytes(settings["maxmemory"])
	return fitsMemory(head.used, limit)
}

// oldUsers are the users of Redis in a file that Redgres could have made.
type oldUsers struct {
	list  string // ACL LIST of the old server
	names []string
	left  []backupwork.Left
}

func (c *chosen) users(ctx context.Context) (out oldUsers, err error) {
	f, err := c.named(redisUsersName)
	if err != nil {
		return out, err
	}
	file, err := c.take(ctx, f)
	if err != nil {
		return out, err
	}
	defer file.Close()
	raw, err := io.ReadAll(io.NewSectionReader(file, 0, min(f.Bytes, maxUserList+1)))
	if err != nil {
		return out, err
	}
	out.list = string(raw)
	// Whose the line of default is does not matter for the others.
	_, names, left, err := userFile("user default on", strings.NewReader(out.list))
	if err != nil {
		return out, err
	}
	out.names, out.left = names[1:], left
	return out, nil
}
