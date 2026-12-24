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
	found, err := j.packages.Updates(ctx)
	if err != nil {
		return err
	}
	if agreed.Plan != j.run.Plan || agreed.Updates != digest(found.Packages) {
		return j.changed(ctx, boot)
	}
	// What restarts nothing comes first, so that the databases are down for their
	// own packages only.
	var calm, databases []servercare.Package
	for _, p := range found.Packages {
		switch {
		case j.run.Scope == servercare.SecurityOnly && !p.Security:
		case len(p.Restarts) == 0:
			calm = append(calm, p)
		case j.run.Databases:
			databases = append(databases, p)
		}
	}
	want := append(slices.Clone(calm), databases...)
	all, err := j.resolve(ctx, found.Packages, want, j.run.Databases)
	if err != nil || len(all) == 0 {
		return err
	}
	groups := [][]servercare.Package{want}
	if len(calm) > 0 && len(databases) > 0 {
		if _, err := j.resolve(ctx, found.Packages, calm, false); err == nil {
			groups = [][]servercare.Package{calm, databases}
		}
	}
	if err := j.packages.Fits(ctx, all); err != nil {
		return err
	}
	running := j.runningServices(ctx)

	j.step(servercare.StepDownloading)
	if err := j.packages.Download(ctx, all); err != nil {
		j.packages.Tidy()
		if reasonOf(err) != servercare.FailedOffline || ctx.Err() != nil {
			return err
		}
		// Package servers drop old versions. New lists tell that from a server that
		// does not answer.
		if j.look(ctx, boot, true) == nil && j.details().Updates != agreed.Updates {
			return errChanged
		}
		return err
	}
	// The lists may be new ones by now.
	now, err := j.resolve(ctx, found.Packages, want, j.run.Databases)
	if ctx.Err() != nil {
		j.packages.Tidy()
		return ctx.Err()
	}
	if err != nil || !slices.EqualFunc(now, all, same) {
		j.packages.Tidy()
		return errors.Join(j.changed(ctx, boot), err)
	}
	j.forget()
	j.step(servercare.StepInstalling)
	critical := context.WithoutCancel(ctx)
	for i, group := range groups {
		if now, err = j.resolve(critical, found.Packages, group, i > 0 || j.run.Databases && len(groups) == 1); err == nil {
			err = j.packages.Install(critical, now)
		}
		if err != nil {
			break
		}
	}
	if err == nil {
		err = j.renew(critical, databases, running)
	}
	j.packages.Tidy()
	j.step(servercare.StepChecking)
	down := j.wait(critical, running)
	done, countErr := j.packages.Done(critical, all)
	j.run.Updated = done
	if err == nil && countErr == nil && done < len(all) {
		err = fail(servercare.FailedPackages, fmt.Errorf("%d of %d packages are installed", done, len(all)))
	}
	j.lookAgain(critical, boot)
	// A service that is down is the worse news.
	return errors.Join(down, err, countErr)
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
	down := j.wait(critical, running)
	j.lookAgain(critical, boot)
	return errors.Join(down, failed, ctx.Err())
}
