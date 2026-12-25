package backupops

import (
	"context"
	"errors"
	"slices"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
)

// keptRedis is the name of all kept data of Redis: there is one Redis.
const keptRedis = "redis"

// restoreRedis puts the dump of a backup in the place of what Redis holds now.
func (j *restoreJob) restoreRedis(ctx context.Context, req backupwork.Request) error {
	j.step(backupwork.StepChecking)
	backup, err := openChosen(j.cfg.BackupCatalogDir, req.Backup, req.Opened, j.console)
	if err != nil {
		return err
	}
	defer backup.close()
	j.run.BackupAt = backup.madeAt
	if j.keptOf(backupwork.WhatRedis, "") >= backupwork.MaxKept {
		return failedf(backupwork.FailedTooMany, "%d copies of the data of Redis are still there", backupwork.MaxKept)
	}
	dump, err := backup.redisDump()
	if err != nil {
		return err
	}
	file, err := backup.take(ctx, dump)
	if err != nil {
		return err
	}
	defer file.Close()
	keys, _, err := j.redis.check(ctx, file)
	if err != nil {
		return err
	}
	now, id := time.Now().UTC(), randomID()
	before, err := j.presentKeys(ctx)
	if err != nil {
		return err
	}
	out := backupwork.Kept{ID: id, What: backupwork.WhatRedis, State: backupwork.Before, Name: keptRedis, StateAt: now, MadeAt: now, Keys: before}
	then := after{Run: j.run, Held: heldList{Held: append(slices.Clone(j.held.Held), held{ID: id, Folder: id}), Came: j.held.Came}}
	then.Run.Kept, then.Run.Keys = keptRedis, keys
	then.Kept = presentAt(append(slices.Clone(j.kept), out), out, backup.madeAt)
	return j.changeRedis(ctx, redisChange{Folder: id}, then, func(ctx context.Context) error {
		_, err := j.redis.replace(ctx, file, nil, id)
		return err
	})
}

// presentKeys counts what Redis holds, and starts it for that when it is down. One that
// cannot read its own files any more holds nothing, and is the best reason to go on.
func (j *restoreJob) presentKeys(ctx context.Context) (int64, error) {
	if _, err := j.redis.undo(ctx); errors.Is(err, errUnreadable) {
		return 0, nil
	} else if err != nil {
		return 0, err
	}
	return j.redis.countKeys(ctx)
}

// changeRedis is what change is for databases. What Redis does by itself is brought to
// an end by redisRestorer.recover.
func (j *restoreJob) changeRedis(ctx context.Context, change redisChange, then after, run func(context.Context) error) error {
	if err := j.lastStop(); err != nil {
		return err
	}
	then.Run.CanStop = false
	j.step(backupwork.StepRedis)
	j.journal.Redis, j.journal.After = &change, &then
	if err := j.note(); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	if err := run(ctx); err != nil {
		return err
	}
	done()
	return j.finish(ctx)
}

// exchangeRedis lets kept data and present data change places. They use the same folder
// for it, but the kept one gets a new number: the old one means other data.
func (j *restoreJob) exchangeRedis(ctx context.Context, in backupwork.Kept) error {
	j.step(backupwork.StepChecking)
	folder := j.held.of(in.ID).Folder
	if _, err := j.redis.sizeOf(ctx, folder); err != nil {
		if reasonOf(err).code == backupwork.FailedKept { // somebody deleted it by hand
			then := j.without(in)
			err = errors.Join(err, j.writeKept(then.Kept, then.Held))
		}
		return err
	}
	inode, err := j.redisInode(ctx, folder)
	if err != nil {
		return err
	}
	present, err := j.presentKeys(ctx)
	if err != nil {
		return err
	}
	now := time.Now().UTC()
	out := backupwork.Kept{ID: randomID(), What: backupwork.WhatRedis, State: backupwork.Before, Name: keptRedis, StateAt: now, MadeAt: now, Keys: present}
	from := in.StateAt
	if in.State == backupwork.Before {
		from = time.Time{}
		if !in.PresentAt.IsZero() {
			out.State, out.StateAt = backupwork.Copy, in.PresentAt
		}
	}
	then := j.without(in)
	then.Run.Kept, then.Run.Keys = keptRedis, in.Keys
	then.Held.Held = append(then.Held.Held, held{ID: out.ID, Folder: folder})
	then.Kept = presentAt(append(then.Kept, out), out, from)
	return j.changeRedis(ctx, redisChange{Folder: folder, Inode: inode}, then, func(ctx context.Context) error {
		_, err := j.redis.exchange(ctx, folder)
		return err
	})
}

// redisInode tells one set of kept data from another. It is empty when there is none.
func (j *restoreJob) redisInode(ctx context.Context, folder string) (string, error) {
	return j.redis.box(ctx, `[ ! -d "$1/`+redisData+`" ] || stat -c %i "$1/`+redisData+`"`, folder)
}

func (j *restoreJob) forgetRedis(ctx context.Context, k backupwork.Kept) error {
	if err := j.lastStop(); err != nil {
		return err
	}
	j.run.Kept = keptRedis
	j.step(backupwork.StepCleaning)
	then := j.without(k)
	folder := j.held.of(k.ID).Folder
	j.journal.Forget, j.journal.After = &forgotten{Kept: k, Folder: folder}, &then
	if err := j.note(); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	if err := j.redis.forget(ctx, folder); err != nil {
		return err
	}
	done()
	return j.finish(ctx)
}
