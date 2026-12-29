package carejob

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupops"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/SSujitX/redgres/internal/servercare"
)

// RedisImage is the container of Redis, which no package manager knows. It is
// backupops.RedisImage, or another one in tests.
type RedisImage interface {
	// Versions says what runs here and the patch that this release brings, or nothing.
	Versions(ctx context.Context) (from, to string, err error)
	// Fetch downloads the image while Redis goes on working.
	Fetch(ctx context.Context) error
	// Replace makes the container again with that image. When that does not work, the one
	// from before comes back, with an error.
	Replace(ctx context.Context) error
	// Answers waits until Redis works after a start, for as long as it reads its data.
	Answers(ctx context.Context) error
	// WriteAnew brings the file of a Redis in order that left out a damaged end at its start,
	// and waits for that. For one that still reads its data it waits as long as wait says yes,
	// and without wait not at all.
	WriteAnew(ctx context.Context, wait func() bool) error
}

// redisRoom is what the image takes: the download, which Docker 29 keeps, and what it
// becomes. The same as in redgres_image_room of deploy/lib/mutate.sh.
const redisRoom = 240 << 20

// registryText is what Docker says when Docker Hub cannot be reached, is too slow or lets
// this server load no more for now.
var registryText = regexp.MustCompile(`(?i)https://[a-z0-9.-]*docker\.(?:io|com)|dial tcp|read tcp|i/o timeout|TLS handshake timeout|error from registry|unexpected HTTP status|too ?many ?requests|download failed after attempts|unexpected EOF|Docker Hub is too slow`)

// updates is what the package manager offers, and in front of it the patch of Redis: a
// list that is too long is cut at its end. With refresh it asks the package servers first.
func (j *Job) updates(ctx context.Context, refresh bool) (updates, error) {
	// Redis comes before the packages. To ask for it also has it run again after a patch
	// that was cut off, and that must not depend on package servers.
	found, err := j.redisUpdate(ctx)
	if err == nil && refresh {
		err = j.packages.Refresh(ctx)
	}
	if err != nil {
		return found, err
	}
	system, err := j.packages.Updates(ctx)
	found.Packages = append(found.Packages, system.Packages...)
	found.HeldBack = append(found.HeldBack, system.HeldBack...)
	return found, err
}

// redisUpdate is what the list says about Redis. That it does not answer is no reason to
// hide the updates of the system, but the console has to say it.
func (j *Job) redisUpdate(ctx context.Context) (found updates, err error) {
	ours := j.sys.Exists(docker) && j.sys.Exists(redisFile)
	if !j.dockerRuns(ctx) {
		found.RedisUnknown = ours
		return found, nil
	}
	from, to, err := j.redisImage.Versions(ctx)
	switch {
	case ctx.Err() != nil:
		return found, ctx.Err()
	case errors.Is(err, backupops.ErrRedisForeign), errors.Is(err, backupops.ErrRedisUsers):
		found.HeldBack = []string{servercare.RedisName}
		found.RedisUsers = errors.Is(err, backupops.ErrRedisUsers)
	case err != nil:
		j.log.Warn("whether Redis needs an update is not known", "error", err)
		found.RedisUnknown = true
	case to != "":
		found.Packages = []servercare.Package{{
			Name: servercare.RedisName, From: from, To: to, Security: release.RedisHasHoles(from),
			Restarts: []servercare.Service{servercare.ServiceRedis}, Image: true,
		}}
	default:
		// Nothing is also the answer when its container is gone.
		here, running := j.redis(ctx)
		found.RedisUnknown = here && !running
	}
	return found, nil
}

func (j *Job) fetchRedis(ctx context.Context, patch servercare.Package) error {
	if err := j.roomForRedis(ctx, patch.To); err != nil {
		return err
	}
	fmt.Fprintf(j.out, "Loading Redis %s from Docker Hub.\n", patch.To)
	err := j.redisImage.Fetch(ctx)
	switch {
	case err == nil || ctx.Err() != nil:
		return ctx.Err()
	case spaceText.MatchString(err.Error()):
		return fail(servercare.FailedNoSpace, err)
	case registryText.MatchString(err.Error()):
		// What Docker says can look like a secret, and then the output hides it.
		fmt.Fprintln(j.out, "Docker Hub does not answer, or lets this server load no more for now.")
		return fail(servercare.FailedOffline, err)
	case errors.Is(err, backupops.ErrRedisDown):
		return fail(servercare.FailedRedisDown, err)
	}
	return fail(servercare.FailedRedis, err)
}

// mendRedis saves what Redis would lose at its next start, after one that left out a damaged end.
// It comes after each start of the server, and before the job stops Redis itself, then without
// wait.
func (j *Job) mendRedis(ctx context.Context, wait func() bool) error {
	if !j.sys.Exists(redisFile) || !j.dockerRuns(ctx) {
		return nil
	}
	err := j.redisImage.WriteAnew(ctx, wait)
	if err != nil && spaceText.MatchString(err.Error()) {
		return fail(servercare.FailedNoSpace, err)
	}
	return err
}

// roomForRedis fails when the image, if it is not here yet, would fill the disk.
// PostgreSQL stops on a full one.
func (j *Job) roomForRedis(ctx context.Context, version string) error {
	series, _ := release.RedisSeriesFromVersion(version)
	if _, err := j.ask(ctx, docker, "image", "inspect", "--format", "{{.Id}}", release.RedisImage(series)); err == nil {
		return nil
	}
	// Docker 29 leaves the images to containerd, except on a server that an older one had
	// put images on.
	info, err := j.ask(ctx, docker, "info", "--format", "{{.DockerRootDir}} {{.DriverStatus}}")
	if err != nil {
		return err
	}
	folder, driver, _ := strings.Cut(strings.TrimSpace(info), " ")
	if strings.Contains(driver, "containerd.snapshotter") {
		folder = containerdFolder()
	}
	_, free, err := j.sys.Free(folder)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	if err == nil && free < redisRoom+spareSpace {
		return fail(servercare.FailedNoSpace, fmt.Errorf("Redis needs %d MB, %d MB are free", (redisRoom+spareSpace)>>20, free>>20))
	}
	return nil
}

// containerdConfig is another file in tests.
var containerdConfig = "/etc/containerd/config.toml"

// movedRoot is where containerd keeps everything, when that was set. It has to stand before
// the first section.
var movedRoot = regexp.MustCompile(`^\s*root\s*=\s*["']([^"']+)["']`)

// containerdFolder is where containerd keeps its images: the owner may have moved them to a
// larger disk.
func containerdFolder() string {
	config, _ := os.ReadFile(containerdConfig)
	for line := range strings.Lines(string(config)) {
		if strings.HasPrefix(strings.TrimSpace(line), "[") {
			break
		}
		if root := movedRoot.FindStringSubmatch(line); root != nil {
			return root[1]
		}
	}
	return "/var/lib/containerd"
}

func (j *Job) replaceRedis(ctx context.Context, patch servercare.Package) error {
	// An update of Docker may have started it again a moment ago, and Replace leaves a Redis
	// alone that does not run.
	if err := j.wait(ctx, []servercare.Service{servercare.ServiceRedis}); err != nil {
		return err
	}
	if err := j.afterBackup(ctx); err != nil {
		return err
	}
	fmt.Fprintf(j.out, "Redis %s becomes %s. A backup that runs right now ends first.\n", patch.From, patch.To)
	err := j.redisImage.Replace(ctx)
	switch {
	case errors.Is(err, backupops.ErrRedisBusy):
		return fail(servercare.FailedRedisBusy, err)
	case errors.Is(err, backupops.ErrRedisDown):
		return fail(servercare.FailedRedisDown, err)
	case err != nil:
		return fail(servercare.FailedRedis, err)
	}
	// Replace finds nothing to do when somebody has changed the container meanwhile.
	_, left, err := j.redisImage.Versions(ctx)
	if left != "" {
		return fail(servercare.FailedRedis, fmt.Errorf("Redis still needs %s", left))
	}
	if err != nil {
		// No failure: Replace has seen the new version work.
		j.log.Warn("Redis was updated, and then did not say its version", "error", err)
	}
	fmt.Fprintf(j.out, "Redis %s runs, with its keys and users.\n", patch.To)
	j.run.Updated++
	return nil
}

// afterBackup waits for a backup that runs, so that the console can say so meanwhile.
// Replace waits as well, also for one that somebody began in a terminal, but tells nobody.
// A restore that has begun meanwhile waits for this job, and the backup can wait for it.
func (j *Job) afterBackup(ctx context.Context) error {
	for start := time.Now(); j.properties(ctx, backupUnit)["ActiveState"] == "activating"; {
		if j.restoring(ctx) {
			return fail(servercare.FailedRedisBusy, errors.New("a restore has begun"))
		}
		if time.Since(start) > j.patience {
			return fail(servercare.FailedRedisBusy, errors.New("a backup still runs"))
		}
		j.step(servercare.StepBackup)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * j.poll):
		}
	}
	j.step(servercare.StepInstalling)
	return nil
}
