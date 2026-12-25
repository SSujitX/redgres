package backupops

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/SSujitX/redgres/internal/securefile"
)

var (
	// redis88Image is the one that the installer takes (deploy/lib/pins.sh).
	redis88Image = "redis:8.8.2@sha256:c514823c0ec1a40764df434efc2dc4ab5ec669c71c1cb00e4f7b1a694cee9fc3"

	// The folder belongs to root, and only root can make files in it.
	redisComposeFile = "/etc/redgres/redis-compose.yml"
	redisSettings    = config.DefaultEnvFile

	redisImage     = regexp.MustCompile(`^redis:8\.[28]\.[0-9]+(@sha256:[0-9a-f]{64})?$`)
	redisImageLine = regexp.MustCompile(`(?m)^    image: redis:8\.[28]\.[0-9]+(@sha256:[0-9a-f]{64})?$`)
)

// changeSeries makes an empty Redis 8.2 a Redis 8.8, for a backup that only 8.8 can
// read (ADR-025, point 24). The users stay. When it fails, Redis 8.2 runs as before.
// After a power cut it is called again and goes on from there.
func (r *redisRestorer) changeSeries(ctx context.Context) error {
	if err := r.recover(ctx); err != nil {
		return err
	}
	series, err := r.series(ctx)
	if err != nil {
		return err
	}
	if series == "8.8" { // a change that was cut off may not have come to the settings
		if err := config.PersistRedisSeries(redisSettings, series); err != nil {
			return failedf(backupwork.FailedInternal, "write the settings of Redis: %w", err)
		}
		return nil
	}
	keys, err := r.countKeys(ctx)
	if err != nil {
		return err
	}
	functions, err := r.ask(ctx, "FUNCTION LIST")
	if err != nil {
		return err
	}
	if keys > 0 || strings.TrimSpace(functions) != "" {
		return failedf(backupwork.FailedNotAllowed, "Redis is not empty, so its version stays")
	}
	raw, present, err := r.compose(ctx)
	if err != nil {
		return err
	}
	if err := pullImage(ctx, redis88Image); err != nil {
		return err
	}
	if answer, err := r.ask(ctx, "ACL SAVE"); err != nil || answer != "OK" {
		return errors.Join(failedf(backupwork.FailedRedis, "Redis did not write its user file"), err)
	}
	ctx = context.WithoutCancel(ctx)
	if err := r.runImage(ctx, raw, redis88Image, "8.8"); err != nil {
		return errors.Join(err, r.runImage(ctx, raw, present, "8.2"))
	}
	return nil
}

// compose returns the compose file and the image that Redis runs with. It refuses a file
// in which the image cannot be changed.
func (r *redisRestorer) compose(ctx context.Context) (file []byte, image string, err error) {
	file, err = securefile.ReadRegular(redisComposeFile, nil)
	if err != nil {
		return nil, "", failedf(backupwork.FailedUnsupported, "read the compose file of Redis: %w", err)
	}
	image, err = docker(ctx, nil, "inspect", "--type=container", "--format={{.Config.Image}}", r.container)
	if err != nil {
		return nil, "", failedf(backupwork.FailedRedis, "look for the image of Redis: %w", err)
	}
	image = strings.TrimSpace(image)
	if len(redisImageLine.FindAll(file, -1)) != 1 || !redisImage.MatchString(image) {
		return nil, "", failedf(backupwork.FailedUnsupported, "%s is not as the installer made it", redisComposeFile)
	}
	return file, image, nil
}

// runImage makes the container again with image, whose version the console has to
// expect: it does not start with another one.
func (r *redisRestorer) runImage(ctx context.Context, compose []byte, image, series string) error {
	ctx, cancel := context.WithTimeout(ctx, redisLoadTimeout)
	defer cancel()
	if err := errors.Join(config.PersistRedisSeries(redisSettings, series),
		replaceFile(redisComposeFile, redisImageLine.ReplaceAllLiteral(compose, []byte("    image: "+image)))); err != nil {
		return failedf(backupwork.FailedInternal, "write the settings of Redis: %w", err)
	}
	// Docker Compose makes a container again under another name first. Cut off there, it
	// keeps that name for ever, and nothing finds Redis any more. So the old one goes
	// before the new one is made. When it is gone already there is nothing to stop, and
	// when it does not go, its version is still the wrong one below.
	_ = r.stop(ctx)
	_, _ = docker(ctx, nil, "rm", "--force", r.container)
	if err := r.makeAgain(ctx); err != nil {
		return err
	}
	if _, err := r.start(ctx, nil); err != nil {
		return err
	}
	if got, err := r.series(ctx); err != nil || got != series {
		return errors.Join(failedf(backupwork.FailedRedis, "Redis has version %s instead of %s", got, series), err)
	}
	return nil
}

// makeAgain makes the container of Redis from its compose file when it is not there.
func (r *redisRestorer) makeAgain(ctx context.Context) error {
	there, err := docker(ctx, nil, "container", "ls", "--all", "--quiet", "--filter=name=^/"+r.container+"$")
	if err == nil && there == "" {
		err = tool{path: dockerBinary, clean: true, stdout: io.Discard, args: []string{"compose", "-f", redisComposeFile, "up", "-d", "redis"}}.run(ctx)
	}
	if err != nil {
		return failedf(backupwork.FailedRedis, "make the container of Redis again: %w", err)
	}
	return nil
}

func (r *redisRestorer) series(ctx context.Context) (string, error) {
	info, err := r.info(ctx, "server")
	if err != nil {
		return "", err
	}
	series, err := release.RedisSeriesFromVersion(info["redis_version"])
	if err != nil {
		return "", failedf(backupwork.FailedUnsupported, "Redis %q is not supported", info["redis_version"])
	}
	return series, nil
}

// pullImage takes an image by its digest, unless it is here.
func pullImage(ctx context.Context, image string) error {
	ctx, cancel := context.WithTimeout(ctx, redisSaveTimeout)
	defer cancel()
	if _, err := docker(ctx, nil, "image", "inspect", image); err == nil {
		return nil
	}
	if err := (tool{path: dockerBinary, clean: true, stdout: io.Discard, args: []string{"pull", "--quiet", image}}).run(ctx); err != nil {
		return failedf(backupwork.FailedRedis, "download Redis 8.8: %w", err)
	}
	return nil
}

// replaceFile gives a file of root another content in one step. It keeps its owner,
// its mode and its SELinux label.
func replaceFile(path string, content []byte) error {
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	file, err := os.CreateTemp(filepath.Dir(path), filepath.Base(path)+".")
	if err != nil {
		return err
	}
	defer os.Remove(file.Name())
	_, err = file.Write(content)
	if err = errors.Join(err, file.Chmod(info.Mode().Perm()), ownLike(file, info, path), file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := os.Rename(file.Name(), path); err != nil {
		return err
	}
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return syncDir(dir)
}
