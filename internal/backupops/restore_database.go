package backupops

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/secrets"
	"github.com/jackc/pgx/v5"
)

// Room for a restore, on top of the database itself and of the WAL that PostgreSQL
// keeps. When less than restoreFloor is left, the restore ends while PostgreSQL still
// works for everybody else.
var (
	restoreReserve int64 = 2 << 30
	restoreFloor   int64 = 1 << 30
)

const (
	restoreMaxTime = 72 * time.Hour
	// dumpGrowth is how much larger than its dump a database is taken to be, when the
	// backup does not say.
	dumpGrowth = 8
)

// project is a database as the cluster sees it.
type project struct {
	OID   uint32
	Owner string
	Bytes int64
	Ours  bool // by the same rule as in a backup, see clusterSQL
}

// find returns nil when there is no database with this name.
func (s *server) find(ctx context.Context, name string) (*project, error) {
	var p project
	err := s.admin.QueryRow(ctx, `SELECT d.oid, o.rolname, pg_database_size(d.oid),
		 d.datallowconn AND d.datconnlimit <> -2 AND NOT o.rolsuper AND COALESCE((SELECT pg_has_role(a.oid, d.datdba, 'USAGE') FROM pg_roles a WHERE a.rolname = $2), false)
		FROM pg_database d JOIN pg_roles o ON o.oid = d.datdba WHERE d.datname = $1`, name, adminRole).Scan(&p.OID, &p.Owner, &p.Bytes, &p.Ours)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, withoutText(err)
	}
	return &p, nil
}

// project returns the present database of a project, or nil when there is none, and
// refuses one that does not belong to Redgres.
func (j *restoreJob) project(ctx context.Context, name string) (*project, error) {
	if j.policy.DatabaseDenied(name) || slices.ContainsFunc(j.kept, func(k backupwork.Kept) bool { return k.What == backupwork.WhatDatabase && k.Name == name }) {
		return nil, failedf(backupwork.FailedNotAllowed, "%q is not a project", name)
	}
	p, err := j.server.find(ctx, name)
	if err != nil || p == nil {
		return nil, err
	}
	if !p.Ours || p.Owner == adminRole || j.policy.OwnerDenied(p.Owner) {
		return nil, failedf(backupwork.FailedNotAllowed, "%q does not belong to Redgres", name)
	}
	return p, nil
}

// again describes the present database once more, when p comes from one. A restore can
// take hours, and the owner may have taken a right away meanwhile. When the database is
// another one by now, trade finds that out.
func (s *server) again(ctx context.Context, p *piece) error {
	if p.live == 0 {
		return nil
	}
	is, err := s.find(ctx, p.Name)
	if err != nil || is == nil || is.OID != p.live || is.Owner != p.Owner {
		return err
	}
	now, _, err := s.describe(ctx, p.Name, is)
	if err == nil {
		p.Database = now.Database
	}
	return err
}

// describe asks the present database what it is like.
func (s *server) describe(ctx context.Context, name string, from *project) (p *piece, left []backupwork.Left, err error) {
	var found struct {
		backupwork.Database
		TooLong []string `json:"too_long"`
	}
	var answer []byte
	if err := s.in(ctx, name, func(conn *pgx.Conn) error { return conn.QueryRow(ctx, databaseSQL).Scan(&answer) }); err != nil {
		return nil, nil, withoutText(err)
	}
	if err := json.Unmarshal(answer, &found); err != nil {
		return nil, nil, err
	}
	for _, what := range found.TooLong {
		if what != "settings" { // those are copied without reading them
			left = append(left, backupwork.Left{Kind: "DATABASE", Name: plain(what)})
		}
	}
	found.Name = name
	return &piece{Database: found.Database, live: from.OID, approved: found.Extensions}, left, nil
}

// restore brings a database back from a dump.
func (j *restoreJob) restore(ctx context.Context, req backupwork.Request) error {
	j.step(backupwork.StepChecking)
	if err := j.server.safeEnough(ctx); err != nil {
		return err
	}
	backup, err := openChosen(j.cfg.BackupCatalogDir, req.Backup, req.Opened, j.console)
	if err != nil {
		return err
	}
	defer backup.close()
	return j.restoreFrom(ctx, req, backup, nil)
}

// restoreFrom does it with a backup that is open. approved are the extensions that only
// a superuser can make and that root said yes to. Those that the console offers need no
// yes (ADR-028, point 13).
func (j *restoreJob) restoreFrom(ctx context.Context, req backupwork.Request, backup *chosen, approved []backupwork.Extension) error {
	if j.journal.Run.ID != "" { // the journal has room for one, and nobody else knows its name
		return failedf(backupwork.FailedInternal, "what an earlier restore made is not cleaned up")
	}
	j.run.BackupAt = backup.madeAt
	file, known, err := backup.dumpOf(req.Database)
	if err != nil {
		return err
	}
	if backup.inventory != nil { // without one the dump itself says it, see list
		if err := j.server.reads(versionText(backup.inventory.PostgreSQL)); err != nil {
			return err
		}
	}
	live, err := j.project(ctx, req.Database)
	if err != nil {
		return err
	}
	var p *piece
	var left []backupwork.Left
	switch {
	case req.Way == backupwork.Back && live != nil:
		return failedf(backupwork.FailedName, "%q exists", req.Database)
	case req.Way == backupwork.Back && known == nil:
		return failedf(backupwork.FailedUnsupported, "the backup does not say what %q was like", req.Database)
	case req.Way == backupwork.Back:
		p = &piece{Database: *known, approved: approved}
	case live == nil:
		return failedf(backupwork.FailedNoDatabase, "%q does not exist any more", req.Database)
	case j.keptOf(backupwork.WhatDatabase, req.Database) >= backupwork.MaxKept:
		return failedf(backupwork.FailedTooMany, "%d databases of earlier restores are still there", backupwork.MaxKept)
	default:
		if p, left, err = j.server.describe(ctx, req.Database, live); err != nil {
			return err
		}
	}
	p.approved = withOffered(p.approved, known)
	if req.Way == backupwork.Replace {
		if err := j.server.prepared(ctx, live.OID); err != nil {
			return err
		}
	}
	size := int64(0)
	if known != nil {
		p.rows, size = known.Tables, known.Bytes
	} else {
		size = max(live.Bytes, dumpGrowth*file.Bytes)
	}
	if p.dump, err = backup.take(ctx, file); err != nil {
		return err
	}
	defer p.dump.Close()
	room, err := j.server.room(ctx, size)
	if err != nil {
		return err
	}
	if req.Way == backupwork.Back {
		more, err := j.owner(ctx, backup.inventory, p.Owner, !req.Opened)
		if left = append(left, more...); err != nil {
			return err
		}
	}
	j.step(backupwork.StepRestoring)
	made, more, err := j.bring(ctx, p, size, room)
	if err != nil {
		return err
	}
	j.leaveOut(append(left, more...))
	return j.place(ctx, req, p, live, made)
}

// owner makes sure that the role of a deleted database is there.
func (j *restoreJob) owner(ctx context.Context, in *backupwork.Inventory, name string, groups bool) ([]backupwork.Left, error) {
	if err := j.mayOwn(ctx, name); err != nil {
		return nil, err
	}
	there, err := roleExists(ctx, j.server.admin, name)
	if err != nil || there {
		return nil, err
	}
	i := slices.IndexFunc(in.Roles, func(r backupwork.Role) bool { return r.Name == name })
	if i < 0 {
		return nil, failedf(backupwork.FailedDamaged, "the inventory does not describe %q", name)
	}
	secret, err := readOwn(vaultKeyFile)
	if err != nil {
		return nil, fmt.Errorf("key of the saved passwords: %w", err)
	}
	made := madeRole{Name: name, Mark: roleMark + j.run.ID, Comment: in.Roles[i].Comment, Login: in.Roles[i].Login}
	j.journal.Role = &made
	if err := j.note(); err != nil {
		return nil, err
	}
	newPassword, left, err := j.server.bringRole(ctx, in, made, secrets.DeriveVaultKey(strings.TrimRight(string(secret), "\r\n")))
	if err != nil {
		return nil, err
	}
	j.run.NewPassword = newPassword
	// A file can come from another server, where the same name is another group. Then
	// it gives no way into other projects.
	more, err := j.server.joinGroups(ctx, in.Roles[i], groups)
	return append(left, more...), err
}

// bring has the engine make the database, and ends that before the disk is full.
func (j *restoreJob) bring(ctx context.Context, p *piece, size int64, room room) (temporary, []backupwork.Left, error) {
	limit := min(growing(databaseTimeout, size), restoreMaxTime)
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	ctx, late := context.WithTimeout(ctx, limit)
	defer late()
	go room.watch(ctx, cancel)
	// Left by a run that was killed.
	if err := killAccount(j.sandbox.uid); err != nil {
		return temporary{}, nil, err
	}
	work, err := workDir()
	if err != nil {
		return temporary{}, nil, err
	}
	defer os.RemoveAll(filepath.Dir(work))
	e := &engine{server: j.server, box: sandbox{as: j.sandbox, executable: j.executable, work: work}, limit: limit,
		note: func(t temporary) error { j.journal.Made = &t; return j.note() }}
	made, left, err := e.bring(ctx, p, j.step)
	if err != nil && ctx.Err() != nil {
		err = context.Cause(ctx)
	}
	return made, left, err
}

func (j *restoreJob) leaveOut(left []backupwork.Left) {
	if j.all != nil {
		j.leave(j.run.Name, left)
		if err := j.all.keep(j); err != nil {
			j.log.Error("what was left out may not be named", "error", err)
		}
		return
	}
	j.run.LeftCount = len(left)
	j.run.LeftOut = left[:min(len(left), backupwork.MaxLeft)]
}

// room is the disk that a restore writes to.
type room struct {
	need, free int64
	dirs       []string
}

func (s *server) room(ctx context.Context, size int64) (room, error) {
	var data string
	var wal int64
	if err := s.admin.QueryRow(ctx, `SELECT current_setting('data_directory'), pg_size_bytes(current_setting('max_wal_size'))`).Scan(&data, &wal); err != nil {
		return room{}, withoutText(err)
	}
	log := filepath.Join(data, "pg_wal")
	free, device, err := diskFree(data)
	if err != nil {
		return room{}, err
	}
	logFree, logDevice, err := diskFree(log)
	if err != nil {
		return room{}, err
	}
	r := room{need: size + restoreReserve, free: free, dirs: []string{data}}
	if logDevice == device {
		r.need += wal
	} else {
		r.dirs = append(r.dirs, log)
		if logFree < wal+restoreFloor {
			return r, &restoreError{code: backupwork.FailedNoSpace, need: wal + restoreFloor, free: logFree, err: errors.New("not enough room for the log of PostgreSQL")}
		}
	}
	if r.free < r.need {
		return r, r.full()
	}
	return r, nil
}

func (r room) full() error {
	return &restoreError{code: backupwork.FailedNoSpace, need: r.need, free: r.free, err: fmt.Errorf("%d bytes are free, %d are needed", r.free, r.need)}
}

func (r room) watch(ctx context.Context, stop context.CancelCauseFunc) {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
		for _, dir := range r.dirs {
			if free, _, err := diskFree(dir); err == nil && free < restoreFloor {
				r.free = free
				stop(r.full())
				return
			}
		}
	}
}

// place gives the finished database the name that the owner asked for.
func (j *restoreJob) place(ctx context.Context, req backupwork.Request, p *piece, live *project, made temporary) error {
	at := j.run.BackupAt
	copyName := func() (string, error) { return j.freeName(ctx, req.Database, backupwork.Copy, at) }
	then := after{Run: j.run, Kept: j.kept, Held: j.held}
	then.Held.Came = append(slices.Clone(j.held.Came), came{OID: made.OID, At: at})
	then.Run.Name = req.Database

	// The copy is there and complete, and stays beside the present one.
	beside := func(then after) error {
		name, err := copyName()
		if err != nil {
			return err
		}
		size, err := j.server.size(ctx, made.OID)
		if err != nil {
			return err
		}
		then.Run.Name, then.Run.Kept = name, name
		then.Kept = append(slices.Clone(j.kept), backupwork.Kept{ID: randomID(), What: backupwork.WhatDatabase, State: backupwork.Copy, Name: name, OID: made.OID,
			Of: req.Database, StateAt: at, PresentAt: j.held.from(live.OID), MadeAt: time.Now().UTC(), Bytes: size})
		return j.change(ctx, "", []move{{made.OID, made.Name, name}}, nil, then)
	}
	switch req.Way {
	case backupwork.Beside:
		return beside(then)
	case backupwork.Back:
		return j.change(ctx, "", []move{{made.OID, made.Name, req.Database}}, templateMark(req.Database, p.Template), then)
	}

	err := j.trade(ctx, req.Database, p, live, made, then)
	why := reasonOf(err)
	if why.code == backupwork.FailedInternal && errors.As(err, new(*sqlError)) {
		// Somebody took a name or removed a role in this very moment. The copy took hours
		// and is good.
		why = &restoreError{code: backupwork.FailedInUse}
	}
	if why.code != backupwork.FailedInUse && why.code != backupwork.FailedPrepared {
		return err
	}
	j.log.Warn("the names could not be exchanged, so the copy stays beside", "error", err)
	then = after{Run: j.run, Held: then.Held}
	then.Run.Failed, then.Run.Detail = why.code, why.detail
	return beside(then)
}

// trade puts the finished database in the place of the present one. was is what that one
// was like at the beginning.
func (j *restoreJob) trade(ctx context.Context, name string, p *piece, was *project, made temporary, then after) error {
	live, err := j.server.find(ctx, name)
	if err != nil {
		return err
	}
	if live == nil || live.OID != was.OID || live.Owner != was.Owner {
		return failedf(backupwork.FailedInUse, "%q is another database by now, or somebody else's", name)
	}
	out, err := j.setAside(ctx, name, live, time.Time{})
	if err != nil {
		return err
	}
	then.Run.Kept = out.kept.Name
	then.Kept = presentAt(append(slices.Clone(j.kept), out.kept), out.kept, j.run.BackupAt)
	then.Held.Held = append(slices.Clone(j.held.Held), out.held)
	return j.change(ctx, name, []move{{live.OID, name, out.kept.Name}, {made.OID, made.Name, name}},
		append(out.statements, templateMark(name, p.Template)...), then)
}

func templateMark(name string, marked bool) []string {
	if !marked {
		return nil
	}
	return []string{"ALTER DATABASE " + ident(name) + " IS_TEMPLATE true"}
}

// putAside is the present database on its way into the list of kept ones.
type putAside struct {
	kept       backupwork.Kept
	held       held
	statements []string
}

// setAside plans what becomes of the present database. cameAt is set when it came from
// a backup and the one from before takes its place again: then it is a copy once more,
// which its project can use. Otherwise it is what was there before, and nobody gets in.
func (j *restoreJob) setAside(ctx context.Context, name string, live *project, cameAt time.Time) (out putAside, err error) {
	now := time.Now().UTC()
	state, day := backupwork.Before, now
	if !cameAt.IsZero() {
		state, day = backupwork.Copy, cameAt
	}
	newName, err := j.freeName(ctx, name, state, day)
	if err != nil {
		return out, err
	}
	out.kept = backupwork.Kept{ID: randomID(), What: backupwork.WhatDatabase, State: state, Name: newName, OID: live.OID, Of: name, StateAt: day, MadeAt: now, Bytes: live.Bytes}
	out.held.ID = out.kept.ID
	if state == backupwork.Before {
		p, _, err := j.server.describe(ctx, name, live)
		if err != nil {
			return out, err
		}
		out.held.Owner, out.held.Grants = live.Owner, p.Grants
		out.statements = aside(newName, out.held)
	}
	return out, nil
}

// without is what holds when a kept one is gone.
func (j *restoreJob) without(gone backupwork.Kept) after {
	return after{Run: j.run,
		Kept: slices.DeleteFunc(slices.Clone(j.kept), func(k backupwork.Kept) bool { return k.ID == gone.ID }),
		Held: heldList{Came: j.held.Came, Held: slices.DeleteFunc(slices.Clone(j.held.Held), func(h held) bool { return h.ID == gone.ID })}}
}

// presentAt notes in all kept ones of a project which backup its present one is from.
func presentAt(list []backupwork.Kept, like backupwork.Kept, at time.Time) []backupwork.Kept {
	for i := range list {
		if list[i].What == like.What && list[i].Of == like.Of {
			list[i].PresentAt = at
		}
	}
	return list
}

func (j *restoreJob) freeName(ctx context.Context, base string, state backupwork.State, day time.Time) (string, error) {
	var err error
	name := backupwork.FreeName(base, state, day, func(name string) bool {
		var taken bool
		if err == nil {
			err = j.server.admin.QueryRow(ctx, `SELECT EXISTS (SELECT FROM pg_database WHERE datname = $1)`, name).Scan(&taken)
		}
		return taken
	})
	return name, withoutText(err)
}

func (s *server) size(ctx context.Context, oid uint32) (bytes int64, err error) {
	err = s.admin.QueryRow(ctx, `SELECT pg_database_size($1::oid)`, oid).Scan(&bytes)
	return bytes, withoutText(err)
}

// change gives databases their new names and writes down what holds then. live is the
// name that applications use, when they have to wait meanwhile. From here on the owner
// cannot stop the run.
func (j *restoreJob) change(ctx context.Context, live string, moves []move, statements []string, then after) error {
	if j.run.CanStop {
		if err := j.lastStop(); err != nil {
			return err
		}
	}
	then.Run.CanStop = false
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), changeTime)
	defer cancel()
	j.step(backupwork.StepExchanging)
	var pool *bouncer
	if live != "" {
		var err error
		if pool, err = findBouncer(clusterRecord, j.family); err != nil {
			return err
		}
	}
	if pool != nil {
		j.journal.Paused = live
	}
	j.journal.Moves, j.journal.After = moves, &then
	if err := j.note(); err != nil {
		return err
	}
	if pool != nil {
		if err := pool.pause(ctx, live); err != nil {
			// Without PgBouncer there is nobody to hold back.
			j.log.Warn("PgBouncer cannot pause", "error", err)
		}
	}
	err := j.server.rename(ctx, moves, statements...)
	if pool != nil {
		if err == nil {
			if err := pool.dropClients(ctx, live); err != nil {
				j.log.Warn("PgBouncer keeps the connections of the applications", "error", err)
			}
		}
		if _, err := j.resume(ctx); err != nil {
			j.log.Error("the applications still wait", "error", err)
		}
	}
	if err == nil {
		j.step(backupwork.StepCleaning)
		err = j.finish(ctx)
	}
	if pool != nil && j.journal.Paused == "" {
		time.Sleep(settleTime)
		j.reload(ctx, pool)
	}
	return err
}

// finish writes down what holds now that all moves have happened. It can be repeated.
func (j *restoreJob) finish(ctx context.Context) error {
	then := j.journal.After
	if role := j.journal.Role; role != nil {
		if err := j.server.freeRole(ctx, *role); err != nil {
			return fmt.Errorf("let the role sign in: %w", err)
		}
	}
	if change := j.journal.Redis; change != nil {
		size, err := j.redis.sizeOf(ctx, change.Folder)
		if err != nil {
			return err
		}
		for i := range then.Kept {
			if then.Held.of(then.Kept[i].ID).Folder == change.Folder {
				then.Kept[i].Bytes = size
			}
		}
	}
	if err := j.writeKept(then.Kept, then.Held); err != nil {
		return err
	}
	j.run = then.Run
	return nil
}

// exchange puts a kept database in the place of the present one.
func (j *restoreJob) exchange(ctx context.Context, in backupwork.Kept) error {
	j.step(backupwork.StepChecking)
	if there, err := j.server.same(ctx, in.OID, in.Name); err != nil {
		return err
	} else if !there {
		return failedf(backupwork.FailedKept, "%q is gone", in.Name)
	}
	live, err := j.project(ctx, in.Of)
	if err != nil {
		return err
	}
	then := j.without(in)
	then.Run.Name = in.Of
	databases := []uint32{in.OID}
	moves := []move{{in.OID, in.Name, in.Of}}
	var statements []string
	was := j.held.of(in.ID)
	if live != nil {
		databases = append(databases, live.OID)
		cameAt := time.Time{}
		if in.State == backupwork.Before {
			cameAt = j.held.from(live.OID)
		}
		out, err := j.setAside(ctx, in.Of, live, cameAt)
		if err != nil {
			return err
		}
		then.Run.Kept = out.kept.Name
		then.Kept = append(then.Kept, out.kept)
		then.Held.Held = append(then.Held.Held, out.held)
		moves = []move{{live.OID, in.Of, out.kept.Name}, moves[0]}
		statements = out.statements
	}
	// Before anything changes, and once more while the names are exchanged.
	if err := j.server.prepared(ctx, databases...); err != nil {
		return err
	}
	from := time.Time{}
	switch {
	case in.State == backupwork.Copy:
		from = in.StateAt
		if live != nil {
			more, err := j.freshen(ctx, in, live)
			if err != nil {
				return err
			}
			statements = append(statements, more...)
		}
	case was.Owner != "":
		if there, err := roleExists(ctx, j.server.admin, was.Owner); err != nil {
			return err
		} else if !there {
			return &restoreError{code: backupwork.FailedNoOwner, detail: plain(was.Owner), err: fmt.Errorf("the role %q, to which %q belonged, is gone", was.Owner, in.Name)}
		}
		// Roles can be gone as well that only had a right on it.
		known, gone, err := j.server.reachable(ctx, was.Grants)
		if err != nil {
			return err
		}
		was.Grants = known
		then.Run.LeftOut, then.Run.LeftCount = gone[:min(len(gone), backupwork.MaxLeft)], len(gone)
		statements = append(statements, back(in.Of, was)...)
	default:
		return failedf(backupwork.FailedInternal, "nobody knows to whom %q belonged", in.Name)
	}
	then.Kept = presentAt(then.Kept, in, from)
	return j.change(ctx, in.Of, moves, statements, then)
}

// freshen gives a copy the settings and rights that the present database has by now.
// They may have been changed since the copy was made.
func (j *restoreJob) freshen(ctx context.Context, in backupwork.Kept, live *project) (statements []string, err error) {
	is, err := j.server.find(ctx, in.Name)
	if err != nil || is == nil || is.Owner != live.Owner {
		return nil, err
	}
	p, _, err := j.server.describe(ctx, in.Of, live)
	if err != nil {
		return nil, err
	}
	_, err = j.server.dress(ctx, temporary{Name: in.Name, OID: in.OID}, p)
	return templateMark(in.Of, p.Template), err
}

// forget deletes a kept database. There is no way back.
func (j *restoreJob) forget(ctx context.Context, k backupwork.Kept) error {
	if err := j.lastStop(); err != nil {
		return err
	}
	j.run.Kept = k.Name
	j.step(backupwork.StepCleaning)
	then := j.without(k)
	if k.Name == k.Of || k.OID == 0 {
		return failedf(backupwork.FailedInternal, "%q is the name of a project", k.Name)
	}
	if err := j.server.prepared(ctx, k.OID); err != nil {
		return err
	}
	j.journal.Forget, j.journal.After = &forgotten{Kept: k}, &then
	if err := j.note(); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanTime)
	defer cancel()
	if err := j.server.drop(ctx, k.OID, k.Name); err != nil {
		if !hasCode(err, "55006", "55P03") {
			return err
		}
		// A subscription is no session that could be ended. The server at its other end
		// keeps data for it until somebody tells that one as well.
		var name *string
		if err := j.server.admin.QueryRow(ctx, `SELECT min(subname) FROM pg_subscription WHERE subdbid = $1`, k.OID).Scan(&name); err != nil {
			return withoutText(err)
		}
		busy := &restoreError{code: backupwork.FailedInUse, err: err}
		if name != nil {
			busy.detail = plain("SUBSCRIPTION " + *name)
		}
		return busy
	}
	return j.finish(ctx)
}
