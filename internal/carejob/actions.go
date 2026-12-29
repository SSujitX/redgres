package carejob

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

var errChanged = fail(servercare.FailedChanged, errors.New("this is not what the console showed any more"))

func noPackages() error {
	return fail(servercare.FailedUnsupported, errors.New("the package manager of this system is not known"))
}

// changed shows what there is now and says that it is something else.
func (j *Job) changed(ctx context.Context, boot Boot) error {
	return errors.Join(errChanged, j.look(ctx, boot, false))
}

// lookAgain shows what an action has changed. That it did not work says nothing
// about the action.
func (j *Job) lookAgain(ctx context.Context, boot Boot) {
	ctx, cancel := context.WithTimeout(ctx, lookTime)
	defer cancel()
	if err := j.look(ctx, boot, false); err != nil {
		j.log.Warn("the look after the action did not end", "error", err)
	}
}

func (j *Job) update(ctx context.Context, boot Boot) error {
	if j.packages == nil {
		return noPackages()
	}
	j.step(servercare.StepLooking)
	agreed := j.details()
	found, err := j.updates(ctx, false)
	if err != nil {
		return err
	}
	if agreed.Plan != j.run.Plan || agreed.Updates != digest(found.Packages) {
		return j.changed(ctx, boot)
	}
	// What restarts nothing comes first, so that the databases are down for their
	// own packages only.
	var calm, databases []servercare.Package
	var redis *servercare.Package
	for _, p := range found.Packages {
		switch {
		case j.run.Scope == servercare.SecurityOnly && !p.Security:
		case len(p.Restarts) == 0:
			calm = append(calm, p)
		case !j.run.Databases:
		case p.Image:
			redis = &p
		default:
			databases = append(databases, p)
		}
	}
	want := append(slices.Clone(calm), databases...)
	var all []servercare.Package
	if len(want) > 0 {
		if all, err = j.resolve(ctx, found.Packages, want, j.run.Databases); err != nil {
			return err
		}
	}
	if len(all) == 0 && redis == nil {
		return nil
	}
	groups := [][]servercare.Package{want}
	if len(calm) > 0 && len(databases) > 0 {
		if _, err := j.resolve(ctx, found.Packages, calm, false); err == nil {
			groups = [][]servercare.Package{calm, databases}
		}
	}
	running := j.runningServices(ctx)

	j.step(servercare.StepDownloading)
	if redis != nil {
		if err := j.fetchRedis(ctx, *redis); err != nil {
			return err
		}
	}
	if len(all) > 0 {
		if err := j.download(ctx, boot, found.Packages, want, all); err != nil {
			return err
		}
	}
	if redis != nil || slices.ContainsFunc(databases, func(p servercare.Package) bool { return slices.Contains(p.Restarts, servercare.ServiceRedis) }) {
		err = j.mendRedis(ctx, nil)
	}
	if err == nil && cutsBackup(databases) {
		err = j.backupOver(ctx)
	}
	if err != nil {
		j.packages.Tidy()
		return err
	}
	j.forget()
	j.step(servercare.StepInstalling)
	critical := context.WithoutCancel(ctx)
	if len(all) > 0 {
		if err = j.install(critical, found.Packages, groups); err == nil {
			err = j.renew(critical, databases, running)
		}
		j.packages.Tidy()
		err = errors.Join(err, j.count(critical, all))
	}
	switch {
	case redis == nil:
	case err != nil:
		fmt.Fprintf(j.out, "Redis stays at %s, because the packages did not work.\n", redis.From)
	default:
		err = j.replaceRedis(critical, *redis)
	}
	j.step(servercare.StepChecking)
	down := j.wait(ctx, running)
	j.lookAgain(critical, boot)
	// A service that is down is the worse news. About Redis the error says more than that,
	// unless it is its data.
	if reasonOf(err) == servercare.FailedRedisDown && reasonOf(down) != servercare.FailedRedisData {
		return errors.Join(err, down)
	}
	return errors.Join(down, err)
}

// download fetches all, and makes sure that installing want still means the same.
func (j *Job) download(ctx context.Context, boot Boot, plan, want, all []servercare.Package) error {
	// The image of Redis has taken its room by now.
	if err := j.packages.Fits(ctx, all); err != nil {
		return err
	}
	if err := j.packages.Download(ctx, all); err != nil {
		j.packages.Tidy()
		if reasonOf(err) != servercare.FailedOffline || ctx.Err() != nil {
			return err
		}
		// Package servers drop old versions. New lists tell that from a server that
		// does not answer.
		agreed := j.details().Updates
		if j.look(ctx, boot, true) == nil && j.details().Updates != agreed {
			return errChanged
		}
		return err
	}
	// The lists may be new ones by now.
	now, err := j.resolve(ctx, plan, want, j.run.Databases)
	if ctx.Err() != nil {
		j.packages.Tidy()
		return ctx.Err()
	}
	if err != nil || !slices.EqualFunc(now, all, same) {
		j.packages.Tidy()
		return errors.Join(j.changed(ctx, boot), err)
	}
	return nil
}

func (j *Job) install(ctx context.Context, plan []servercare.Package, groups [][]servercare.Package) error {
	for i, group := range groups {
		if i > 0 && cutsBackup(group) { // one can have begun since the first group
			if err := j.backupOver(ctx); err != nil {
				return err
			}
			j.step(servercare.StepInstalling)
		}
		now, err := j.resolve(ctx, plan, group, i > 0 || j.run.Databases && len(groups) == 1)
		if err == nil {
			err = j.packages.Install(ctx, now)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// count says how many of all are installed, and fails when some are missing.
func (j *Job) count(ctx context.Context, all []servercare.Package) error {
	done, err := j.packages.Done(ctx, all)
	j.run.Updated = done
	if err == nil && done < len(all) {
		err = fail(servercare.FailedPackages, fmt.Errorf("%d of %d packages are installed", done, len(all)))
	}
	return err
}

// resolve says what installing these packages would do in all, and fails when
// that is more than the owner has seen or agreed to.
func (j *Job) resolve(ctx context.Context, plan, want []servercare.Package, databases bool) ([]servercare.Package, error) {
	all, err := j.packages.Resolve(ctx, want)
	if err != nil {
		return nil, err
	}
	for _, p := range all {
		i := slices.IndexFunc(plan, func(q servercare.Package) bool { return same(p, q) })
		if i < 0 {
			return nil, fail(servercare.FailedPackages, fmt.Errorf("these updates need %s %s, which was not in the list", p.Name, p.To))
		}
		if !databases && len(plan[i].Restarts) > 0 {
			return nil, fail(servercare.FailedPackages, fmt.Errorf("these updates need %s, which restarts %s", p.Name, plan[i].Restarts[0]))
		}
	}
	return all, nil
}

// memoryAfter is until when the memory has to wait, or nil. It goes by the note of
// the job, which only root writes.
func (j *Job) memoryAfter() *time.Time {
	ago, known := j.ago(memoryFreed)
	if !known || ago >= servercare.MemoryPause {
		return nil
	}
	after := time.Now().Add(servercare.MemoryPause - ago).UTC()
	return &after
}

func (j *Job) clean(ctx context.Context, boot Boot) error {
	if j.packages == nil {
		return noPackages()
	}
	onlyMemory := slices.Equal(j.run.Parts, []servercare.Part{servercare.PartMemory})
	if after := j.memoryAfter(); onlyMemory && after != nil {
		return fail(servercare.FailedTooSoon, fmt.Errorf("the memory has to wait until %s", after.Format(time.RFC3339)))
	}
	j.step(servercare.StepLooking)
	agreed := j.details()
	left, err := j.leftovers(ctx)
	if err != nil {
		return err
	}
	same := agreed.Plan == j.run.Plan
	for _, part := range j.run.Parts {
		_, what := left.describe(part)
		same = same && agreed.Clean[part] == digest(what)
	}
	if !same {
		return j.changed(ctx, boot)
	}
	if left.cache < 0 && onlyMemory {
		return fail(servercare.FailedUnsupported, errors.New("the memory cannot be freed on this server"))
	}
	running := j.runningServices(ctx)
	j.forget()
	j.step(servercare.StepRemoving)
	var failed error
	count := func(n int, bytes int64, err error) {
		j.run.Removed += n
		j.run.Freed += bytes
		failed = errors.Join(failed, err)
	}
	// Files first: they make the room that the removal of packages may need. The
	// memory comes last, because all the others read files.
	for _, part := range []servercare.Part{servercare.PartDownloads, servercare.PartCrashes, servercare.PartImages, servercare.PartPackages, servercare.PartMemory} {
		if !slices.Contains(j.run.Parts, part) || ctx.Err() != nil {
			continue
		}
		switch part {
		case servercare.PartDownloads:
			if len(left.downloads) > 0 {
				count(j.packages.RemoveDownloads(ctx, left.downloads))
			}
		case servercare.PartCrashes:
			count(remove(j.sys, crashes, left.crashes))
		case servercare.PartImages:
			count(0, 0, j.removeImages(ctx, left.images))
		case servercare.PartPackages:
			if len(left.packages) == 0 {
				continue
			}
			if err := j.packages.Remove(ctx, left.packages); err != nil {
				count(0, 0, err)
				continue
			}
			for _, p := range left.packages {
				count(1, p.Bytes, nil)
			}
		case servercare.PartMemory:
			if left.cache < 0 {
				continue
			}
			// It waits. The rest was agreed to as well and does not have to.
			if j.memoryAfter() != nil {
				j.run.LeftOut = append(j.run.LeftOut, part)
				continue
			}
			// The note comes first: without it there would be no pause.
			if err := j.note(memoryFreed); err != nil {
				failed = errors.Join(failed, err)
				continue
			}
			before := j.sys.FileCache()
			failed = errors.Join(failed, j.sys.DropFileCache())
			j.run.FreedMemory = max(0, before-j.sys.FileCache())
		}
	}
	critical := context.WithoutCancel(ctx)
	j.step(servercare.StepChecking)
	down := j.wait(ctx, running)
	j.lookAgain(critical, boot)
	return errors.Join(down, failed, ctx.Err())
}
