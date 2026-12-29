package backupops

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/jackc/pgx/v5"
)

// bringSeries changes the empty Redis to the series that can read the file. The console
// expects the new one from its next start on, which is right after this.
func (j *restoreJob) bringSeries(ctx context.Context, e *everything, _ *chosen) error {
	if !e.Series {
		return nil
	}
	err := j.redis.changeSeries(ctx)
	done()
	return err
}

func (j *restoreJob) bringRedis(ctx context.Context, e *everything, files *chosen) error {
	if files.lacks(backup.PartRedis) {
		j.stayBehind(backupwork.StepRedis, backupwork.FailedMissing, "")
		return nil
	}
	users, err := files.users(ctx)
	if err != nil {
		return err
	}
	if e.Redis == nil {
		e.Redis = &redisChange{Folder: randomID()}
		if err := e.keep(j); err != nil {
			return err
		}
	}
	if err := j.redis.recover(ctx); err != nil {
		return err
	}
	if _, err := j.redis.sizeOf(ctx, e.Redis.Folder); err != nil {
		if reasonOf(err).code != backupwork.FailedKept { // otherwise what was here is kept, and the new data are in their place
			return err
		}
		f, err := files.redisDump()
		if err != nil {
			return err
		}
		dump, err := files.take(ctx, f)
		if err != nil {
			return err
		}
		defer dump.Close()
		j.redis.dump = nil
		if _, err := j.redis.replace(context.WithoutCancel(ctx), dump, strings.NewReader(users.list), e.Redis.Folder); err != nil {
			return err
		}
		done()
	}
	if j.run.Keys, err = j.redis.countKeys(ctx); err != nil {
		return err
	}
	j.leave("", users.left)

	key, err := readOwn(vaultKeyFile)
	if err != nil {
		return err
	}
	if err := j.openPostgres(ctx, bootWait); err != nil {
		return err
	}
	defer j.closePostgres()
	return j.server.savePasswords(ctx, redisPasswords(files.inventory, users.names, vaultKeyOf(key)), true)
}

// leave names what did not come along. A stage that begins again names it once more.
func (j *restoreJob) leave(database string, left []backupwork.Left) {
	left = slices.Clone(left)
	for i := range left {
		left[i].Database = database
	}
	j.run.LeftOut, j.run.LeftCount = addLeft(j.run.LeftOut, j.run.LeftCount, left)
}

func addLeft(all []backupwork.Left, count int, left []backupwork.Left) ([]backupwork.Left, int) {
	for _, one := range left {
		if slices.Contains(all, one) {
			continue
		}
		count++
		if len(all) < backupwork.MaxLeft {
			all = append(slices.Clone(all), one)
		}
	}
	return all, count
}

// bringRoles makes all logins and groups, and then the memberships among them. One that
// cannot be made is left out, and so are its databases later on.
func (j *restoreJob) bringRoles(ctx context.Context, e *everything, files *chosen) error {
	if err := j.openPostgres(ctx, bootWait); err != nil {
		return err
	}
	defer j.closePostgres()
	secret, err := readOwn(vaultKeyFile)
	if err != nil {
		return err
	}
	in, mark := files.inventory, roleMark+e.Order.ID
	made, owners := map[string]bool{}, map[string]bool{}
	for _, d := range in.Databases {
		owners[d.Owner] = true
	}
	e.NewPasswords = map[string]bool{}
	for i, role := range in.Roles {
		if err := ctx.Err(); err != nil {
			return err
		}
		if i%50 == 0 {
			j.at(backupwork.StepUsers, i, len(in.Roles))
		}
		this := madeRole{Name: role.Name, Mark: mark, Comment: role.Comment}
		// This stage may have been cut off in the middle of one.
		if err := j.server.removeRole(ctx, this); err != nil {
			return err
		}
		there, err := roleExists(ctx, j.server.admin, role.Name)
		if err != nil {
			return err
		}
		if there {
			if err := j.mayOwn(ctx, role.Name); err != nil {
				if err := j.server.lost(ctx, err); err != nil {
					return err
				}
				j.leave("", []backupwork.Left{{Kind: "ROLE", Name: plain(role.Name)}})
				continue
			}
			// It stays as it is, and with it its password.
			same := false
			if err := j.server.admin.QueryRow(ctx, `SELECT COALESCE(rolpassword, '') = $2 FROM pg_authid WHERE rolname = $1`, role.Name, role.Verifier).Scan(&same); err != nil {
				return withoutText(err)
			}
			if role.Login && !same && owners[role.Name] {
				e.NewPasswords[role.Name] = true
			}
			continue
		}
		var left []backupwork.Left
		renewed := false
		if err = j.mayOwn(ctx, role.Name); err == nil {
			renewed, left, err = j.server.bringRole(ctx, in, this, vaultKeyOf(secret))
		}
		if err != nil {
			if err := errors.Join(j.server.lost(ctx, err), j.server.removeRole(ctx, this)); err != nil {
				return err
			}
			j.log.Warn("a login does not come back", "error", err)
			left = []backupwork.Left{{Kind: "ROLE", Name: plain(role.Name)}}
		} else {
			made[role.Name] = true
			if renewed && owners[role.Name] {
				e.NewPasswords[role.Name] = true
			}
		}
		j.leave("", left)
	}
	// Only among those that came with the file. One that was here before with the same
	// name is another group, and must give no way into what it has.
	for _, role := range in.Roles {
		if !made[role.Name] {
			continue
		}
		var groups []backupwork.Member
		for _, m := range role.MemberOf {
			if made[m.Role] {
				groups = append(groups, m)
			} else {
				j.leave("", []backupwork.Left{{Kind: "MEMBERSHIP", Name: plain(m.Role)}})
			}
		}
		role.MemberOf = groups
		left, err := j.server.joinGroups(ctx, role, true)
		if err != nil {
			return err
		}
		j.leave("", left)
	}
	return nil
}

func (j *restoreJob) bringDatabases(ctx context.Context, e *everything, files *chosen) error {
	names := e.Order.Only
	if len(names) == 0 {
		for _, d := range files.inventory.Databases {
			names = append(names, d.Name)
		}
	}
	stays := map[string]string{} // on the old server, and why
	for _, one := range files.unsaved() {
		if stays[one.Name] = one.Failed; len(e.Order.Only) == 0 {
			names = append(names, one.Name)
		}
	}
	if err := j.openPostgres(ctx, bootWait); err != nil {
		return err
	}
	defer j.closePostgres()
	can, err := j.able(ctx)
	if err != nil {
		return err
	}
	for _, name := range names {
		if slices.ContainsFunc(j.run.Databases, func(o backupwork.Outcome) bool { return o.Name == name }) {
			continue
		}
		j.at(backupwork.StepDatabases, len(j.run.Databases), len(names))
		one := backupwork.Outcome{Name: name}
		var err error
		if why := stays[name]; why != "" {
			err = failedf(why, "%q is not in the file", name)
		} else {
			err = j.bringDatabase(ctx, e, files, can, name)
		}
		// Its login is here also when the database is not, and that can still come.
		if _, d, _ := files.dumpOf(name); d != nil {
			one.NewPassword = e.NewPasswords[d.Owner] || j.run.NewPassword
		}
		var known *restoreError
		switch {
		case err == nil:
			j.log.Info("a database is back", "database", name)
		case errors.As(err, &known) && known.code == reasonGoOn:
			return known.err
		default:
			why := reasonOf(err)
			one.Failed, one.Detail, one.MissingExtensions = why.code, why.detail, why.extensions
			j.log.Error("a database does not come back", "database", name, "failed", why.code, "detail", why.detail, "error", err)
		}
		j.run.Databases = append(slices.Clone(j.run.Databases), one)
		j.run.Name, j.run.NewPassword, e.Tries, e.Stuck = "", false, 0, 0
		if err := e.keep(j); err != nil {
			return err
		}
		if j.journal.Run.ID != "" {
			j.closeJournal()
		}
	}
	j.at(backupwork.StepDatabases, len(j.run.Databases), len(names))

	// When none came back, somebody has to look first, and then an empty server is
	// better than half a one. Root can still go on without them, with Order.Skip.
	first := backupwork.Outcome{}
	for _, one := range j.run.Databases {
		if one.Failed == "" || len(e.Order.Only) > 0 {
			return nil
		}
		if !slices.Contains(e.Order.Skip, one.Name) {
			first = cmpOutcome(first, one)
		}
	}
	if first.Failed == "" {
		return nil
	}
	return &restoreError{code: first.Failed, detail: first.Detail, extensions: first.MissingExtensions, err: errors.New("no database came back")}
}

func cmpOutcome(first, one backupwork.Outcome) backupwork.Outcome {
	if first.Failed != "" {
		return first
	}
	return one
}

// reasonGoOn marks an error that is not about one database, but about the whole run.
const reasonGoOn = "go_on_later"

func later(err error) error { return failed(reasonGoOn, err) }

// bringDatabase restores one database. Its error is the outcome, unless later made it.
func (j *restoreJob) bringDatabase(ctx context.Context, e *everything, files *chosen, can abilities, name string) error {
	_, d, err := files.dumpOf(name)
	if err != nil {
		return err
	}
	if j.server == nil { // the one before closed it
		if err := j.openPostgres(ctx, bootWait); err != nil {
			return later(err)
		}
	}
	approve, err := j.possible(ctx, can, *d)
	if lost := j.server.lost(ctx, err); lost != nil {
		return later(lost)
	}
	if err != nil {
		return err
	}
	if slices.Contains(e.Order.Skip, name) {
		return failedf(backupwork.FailedNotStarted, "root said to go on without it")
	}
	var approved []backupwork.Extension
	var refused []string
	for _, x := range d.Extensions {
		switch {
		case !slices.Contains(approve, x.Name):
		case !slices.Contains(e.Order.Extensions, x.Name):
			refused = append(refused, x.Name)
		default:
			approved = append(approved, x)
		}
	}
	if len(refused) > 0 {
		return noExtensions(refused, errNotAllowed)
	}

	var last error
	for {
		if j.server == nil {
			if err := j.openPostgres(ctx, bootWait); err != nil {
				return later(err)
			}
		}
		there, err := j.server.find(ctx, name)
		if err != nil {
			return later(failed(backupwork.FailedPostgres, err))
		}
		// Work on a name only begins when there is no such database. So one that came
		// from a backup since then is ours, and the job was cut off right after it.
		ours := j.run.Name == name && e.Tries > 0
		if there != nil && ours && !j.held.from(there.OID).IsZero() {
			return nil
		}
		if there != nil {
			return failedf(backupwork.FailedName, "%q exists", name)
		}
		if !ours {
			j.run.Name, e.Tries = name, 0
		}
		if e.Tries >= databaseTries {
			return cmp.Or(last, failedf(backupwork.FailedInterrupted, "it was cut off %d times", e.Tries))
		}
		e.Tries++
		if err := e.keep(j); err != nil {
			return later(err)
		}
		req := j.run.Request
		req.What, req.Database, req.Way, req.Opened = backupwork.WhatDatabase, name, backupwork.Back, true
		if last = j.restoreFrom(ctx, req, files, approved); last == nil {
			return nil
		}
		clean, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*cleanTime)
		happened, err := j.settle(clean)
		cancel()
		if err != nil {
			return later(failedf(backupwork.FailedPostgres, "clean up after a database: %w", err))
		}
		if happened {
			return nil
		}
		j.closeJournal()
		if ctx.Err() != nil {
			return later(context.Cause(ctx))
		}
		if reasonOf(last).code != backupwork.FailedPostgres {
			return last
		}
		j.log.Warn("PostgreSQL was gone, so this database begins again", "database", name, "error", last)
	}
}

// takeBack removes what this run made, until the server is as empty as before. The
// record says what there can be, and a mark on each thing proves that it is that one.
// Redis keeps its newer series: the older one cannot read what the newer one wrote.
func (j *restoreJob) takeBack(ctx context.Context, e *everything) error {
	ctx, cancel := context.WithTimeout(ctx, restoreMaxTime)
	defer cancel()
	j.at(backupwork.StepCleaning, 0, 0)
	if err := j.cleanUp(ctx); err != nil {
		return err
	}
	j.closePostgres()
	if err := j.openPostgres(ctx, bootWait); err != nil {
		return err
	}
	defer j.closePostgres()

	var names []string
	if j.run.Name != "" && e.Tries > 0 {
		names = append(names, j.run.Name)
	}
	for _, one := range j.run.Databases {
		if one.Failed == "" {
			names = append(names, one.Name)
		}
	}
	for _, name := range names {
		p, err := j.server.find(ctx, name)
		if err != nil {
			return err
		}
		if p == nil || j.held.from(p.OID).IsZero() {
			continue
		}
		if err := j.server.drop(ctx, p.OID, name); err != nil {
			return fmt.Errorf("remove %q again: %w", name, err)
		}
	}
	j.run.Databases = slices.DeleteFunc(slices.Clone(j.run.Databases), func(o backupwork.Outcome) bool { return o.Failed == "" })
	j.run.Name = ""
	if err := j.checkKept(ctx); err != nil { // it forgets where the content of a gone one came from
		return err
	}
	rows, _ := j.server.admin.Query(ctx, `SELECT rolname FROM pg_roles WHERE shobj_description(oid, 'pg_authid') = $1`, roleMark+e.Order.ID)
	roles, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return withoutText(err)
	}
	for _, role := range roles {
		if err := j.server.removeRole(ctx, madeRole{Name: role, Mark: roleMark + e.Order.ID}); err != nil {
			return fmt.Errorf("remove the login %q again: %w", role, err)
		}
	}
	if err := j.vaultBack(ctx, e); err != nil {
		return err
	}
	if err := j.redisBack(ctx, e); err != nil {
		return err
	}
	return j.startConsoleAgain(ctx, e)
}

// redisBack lets the data from before take their place again. Both change places, so
// the number of the folder shows whether that has happened.
func (j *restoreJob) redisBack(ctx context.Context, e *everything) error {
	if e.Redis == nil {
		if !e.Series {
			return nil
		}
		_, _, _, err := j.redis.agree(ctx) // the change of the series may have been cut off
		return err
	}
	if err := j.redis.recover(ctx); err != nil {
		return err
	}
	inode, err := j.redisInode(ctx, e.Redis.Folder)
	if err != nil {
		return err
	}
	if inode != "" && e.Redis.Inode == "" {
		e.Redis.Inode = inode
		if err := e.keep(j); err != nil {
			return err
		}
	}
	if inode != "" && inode == e.Redis.Inode {
		if _, err := j.redis.exchange(ctx, e.Redis.Folder); err != nil {
			return err
		}
		done()
	}
	if err := j.redis.forget(ctx, e.Redis.Folder); err != nil {
		return err
	}
	done()
	return nil
}
