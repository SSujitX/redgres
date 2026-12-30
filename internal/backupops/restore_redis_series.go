package backupops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/SSujitX/redgres/internal/securefile"
)

var (
	// The folder belongs to root, and only root can make files in it.
	redisComposeFile = "/etc/redgres/redis-compose.yml"
	redisConfFile    = "/etc/redgres/redis.conf"
	redisSettings    = config.DefaultEnvFile

	// imageOf is another function in tests.
	imageOf = release.RedisImage

	redisImage     = regexp.MustCompile(`^redis:[0-9]+\.[0-9]+\.[0-9]+(@sha256:[0-9a-f]{64})?$`)
	redisImageLine = regexp.MustCompile(`(?m)^    image: redis:[0-9]+\.[0-9]+\.[0-9]+(@sha256:[0-9a-f]{64})?$`)
)

// changeSeries makes an empty Redis one of the newest series, for a backup that its own
// series cannot read (ADR-025, point 24). The users stay. When it fails, Redis runs as
// before. After a power cut it is called again and goes on from there.
func (r *redisRestorer) changeSeries(ctx context.Context) error {
	file, present, series, err := r.agree(ctx)
	if err != nil {
		return err
	}
	if series == release.NewestRedis {
		allowTail()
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
	image := imageOf(release.NewestRedis)
	if err := pullImage(ctx, image); err != nil {
		return err
	}
	if err := r.saveUsers(ctx); err != nil {
		return err
	}
	ctx = context.WithoutCancel(ctx)
	networks := r.networks(ctx)
	err = r.runSeries(ctx, file, image, release.NewestRedis)
	if err != nil {
		err = errors.Join(r.withLog(ctx, err), r.runSeries(ctx, file, present, series))
	} else {
		allowTail()
	}
	r.join(ctx, networks)
	return err
}

// redisTail is what redgres_redis_tail_conf of deploy/lib/mutate.sh writes.
const redisTail = `# Redgres (ADR-034): after a power cut Redis leaves out a damaged end of up to 16 MB, and starts.
aof-load-corrupt-tail-max-size 16777216
`

// allowTail writes the line into the settings of Redis that a new installation has from the
// start. Series 8.2 does not start with it, so it comes only once the newest one runs. Redis
// works without it as well: when that fails, the next update of Redgres brings the line.
func allowTail() {
	file, err := securefile.ReadRegular(redisConfFile, nil)
	if err != nil {
		return
	}
	if _, there := redisSettingsIn(string(file))["aof-load-corrupt-tail-max-size"]; !there {
		_ = replaceFile(redisConfFile, append(append(bytes.TrimRight(file, "\n"), '\n'), redisTail...))
	}
}

// agree has Redis run, and the compose file and the console expect the one that is there.
// A change that was cut off may have left them at another one.
func (r *redisRestorer) agree(ctx context.Context) (file []byte, image, series string, err error) {
	if err = r.recover(ctx); err != nil {
		return nil, "", "", err
	}
	if file, image, err = r.compose(ctx); err != nil {
		return nil, "", "", err
	}
	series, _ = release.RedisSeriesFromVersion(release.RedisImageVersion(image))
	if err = writeImage(file, image); err == nil {
		err = expectSeries(series)
	}
	return file, image, series, err
}

// runSeries runs an image of another series. The console has to expect it first: it does
// not start with another one.
func (r *redisRestorer) runSeries(ctx context.Context, compose []byte, image, series string) error {
	if err := expectSeries(series); err != nil {
		return err
	}
	return r.runImage(ctx, compose, image)
}

func expectSeries(series string) error {
	if err := config.PersistRedisSeries(redisSettings, series); err != nil {
		return failedf(backupwork.FailedInternal, "write the settings of Redis: %w", err)
	}
	return nil
}

// compose returns the compose file and the image that Redis runs with. It refuses a file
// from which another container would come.
func (r *redisRestorer) compose(ctx context.Context) (file []byte, image string, err error) {
	file, _, err = composeFile()
	if err != nil {
		return nil, "", err
	}
	answer, err := docker(ctx, nil, "inspect", "--type=container", `--format={{.Config.Image}} {{range .Mounts}}{{if eq .Destination "/data"}}{{or .Name .Source}}{{end}}{{end}}`, r.container)
	if err != nil {
		return nil, "", failedf(backupwork.FailedRedis, "look for the image of Redis: %w", err)
	}
	image, data, _ := strings.Cut(strings.TrimSpace(answer), " ")
	if !hasLine(file, "    container_name: "+r.container) || !hasLine(file, "      - "+data+":/data") ||
		!redisImage.MatchString(image) || release.RedisImageVersion(image) == "" {
		return nil, "", errComposeFile()
	}
	if err := networkIsOurs(ctx, file); err != nil {
		return nil, "", err
	}
	return file, image, nil
}

// networkIsOurs looks at the network for containers (ADR-029), which Docker Compose makes with
// the container when it is not there. It refuses one of somebody else with the same name, and
// then there would be no Redis any more.
func networkIsOurs(ctx context.Context, compose []byte) error {
	const network = "redgres"
	if !hasLine(compose, "    name: "+network) {
		return nil
	}
	answer, err := docker(ctx, nil, "network", "ls", `--format={{.Name}} {{.Label "com.docker.compose.project"}} {{.Label "com.docker.compose.network"}}`)
	if err != nil {
		return failedf(backupwork.FailedRedis, "look for the network of Redis: %w", err)
	}
	for line := range strings.Lines(answer) {
		if name, by, _ := strings.Cut(strings.TrimSpace(line), " "); name == network && by != network+" "+network {
			return failedf(backupwork.FailedUnsupported, "somebody else has made the Docker network %q", network)
		}
	}
	return nil
}

// networks returns those of Docker that the container is in. The compose file names only what
// Redgres made: the owner joins Redis to a network for each website (ADR-029, point 12).
func (r *redisRestorer) networks(ctx context.Context) []string {
	ctx, cancel := context.WithTimeout(ctx, redisAnswer)
	defer cancel()
	answer, err := docker(ctx, nil, "inspect", "--type=container", `--format={{range $name, $_ := .NetworkSettings.Networks}}{{$name}} {{end}}`, r.container)
	if err != nil {
		return nil
	}
	return strings.Fields(answer)
}

// join puts a container that was made again into the networks it had before. One that is gone,
// or that Docker refuses, is no reason to take a Redis back that works.
func (r *redisRestorer) join(ctx context.Context, before []string) {
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	now := r.networks(ctx)
	for _, network := range before {
		if !slices.Contains(now, network) {
			_, _ = docker(ctx, nil, "network", "connect", network, r.container)
		}
	}
}

// composeFile returns the compose file and the image that stands in it. It refuses one in
// which the image cannot be changed.
func composeFile() (file []byte, image string, err error) {
	file, err = securefile.ReadRegular(redisComposeFile, nil)
	if err != nil {
		return nil, "", failedf(backupwork.FailedUnsupported, "read the compose file of Redis: %w", err)
	}
	lines := redisImageLine.FindAll(file, -1)
	if len(lines) != 1 {
		return nil, "", errComposeFile()
	}
	return file, strings.TrimPrefix(string(lines[0]), "    image: "), nil
}

func errComposeFile() error {
	return failedf(backupwork.FailedUnsupported, "%s is not as the installer made it", redisComposeFile)
}

func hasLine(file []byte, line string) bool {
	return slices.Contains(strings.Split(string(file), "\n"), line)
}

func writeImage(compose []byte, image string) error {
	if err := replaceFile(redisComposeFile, redisImageLine.ReplaceAllLiteral(compose, []byte("    image: "+image))); err != nil {
		return failedf(backupwork.FailedInternal, "write the compose file of Redis: %w", err)
	}
	return nil
}

// runImage makes the container again with image, and waits until Redis has loaded its data.
func (r *redisRestorer) runImage(ctx context.Context, compose []byte, image string) error {
	ctx, cancel := context.WithTimeout(ctx, redisLoadTimeout)
	defer cancel()
	if err := writeImage(compose, image); err != nil {
		return err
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
	version, _, err := r.running(ctx)
	if want := release.RedisImageVersion(image); err != nil || version != want {
		return errors.Join(failedf(backupwork.FailedRedis, "Redis has version %q instead of %s", version, want), err)
	}
	return nil
}

// foreignText is what a line of the log can have from the settings or the data of Redis:
// it stands in quotes, or is the memory after a crash.
var foreignText = regexp.MustCompile(`(^|\s)["'].*["']|[0-9A-Fa-f]{16,}`)

// withLog adds the last lines of the log of Redis to an error. The next image takes the
// place of this container, and then nobody could learn any more why it did not work.
func (r *redisRestorer) withLog(ctx context.Context, err error) error {
	lines := r.lastLines(ctx, 50, 8<<10)
	if lines == nil {
		return err
	}
	return fmt.Errorf("%w\nThe last lines of the log of Redis:\n  %s", err, strings.Join(lines, "\n  "))
}

// lastLines returns the end of the log of Redis. most is less than the 16 KB that a tailBuffer
// keeps, so a line that it cut goes as a whole.
func (r *redisRestorer) lastLines(ctx context.Context, count, most int) (lines []string) {
	ctx, cancel := context.WithTimeout(ctx, redisAnswer)
	defer cancel()
	var out tailBuffer
	if runDocker(tool{path: dockerBinary, both: true, stdout: &out, args: []string{"logs", "--tail=" + strconv.Itoa(count), r.container}}, ctx) != nil {
		return nil
	}
	log := string(out.data)
	if len(log) > most {
		_, log, _ = strings.Cut(log[len(log)-most:], "\n")
	}
	for line := range strings.Lines(log) {
		line = strings.Map(func(c rune) rune {
			if c == utf8.RuneError || !unicode.IsPrint(c) {
				return -1
			}
			return c
		}, line)
		if line != "" {
			lines = append(lines, foreignText.ReplaceAllString(line, "${1}[hidden]"))
		}
	}
	return lines
}

// makeAgain makes the container of Redis from its compose file when it is not there.
func (r *redisRestorer) makeAgain(ctx context.Context) error {
	there, err := r.exists(ctx)
	if err == nil && !there {
		err = dockerDo(ctx, "compose", "-f", redisComposeFile, "up", "-d", "redis")
	}
	if err != nil {
		return failedf(backupwork.FailedRedis, "make the container of Redis again: %w", err)
	}
	return nil
}

func (r *redisRestorer) exists(ctx context.Context) (bool, error) {
	status, _, err := r.found(ctx)
	return status != "", err
}

// found returns the status and the image of the container, both empty without one. A job
// that was killed may have told Docker to remove it, so it waits for one that goes. The
// list of Docker is not enough for that: it says so too late.
func (r *redisRestorer) found(ctx context.Context) (status, image string, err error) {
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	for {
		there, err := docker(ctx, nil, "container", "ls", "--all", "--quiet", "--filter=name=^/"+r.container+"$")
		if err != nil || strings.TrimSpace(there) == "" {
			return "", "", err
		}
		answer, err := docker(ctx, nil, "inspect", "--type=container", "--format={{.State.Status}} {{.Config.Image}}", r.container)
		if status, image, _ = strings.Cut(strings.TrimSpace(answer), " "); err == nil && status != "removing" {
			return status, image, nil
		}
		select {
		case <-ctx.Done():
			return "", "", errors.New("the container of Redis goes and does not end")
		case <-time.After(redisPoll):
		}
	}
}

// running returns the version and the series of the Redis that answers.
func (r *redisRestorer) running(ctx context.Context) (version, series string, err error) {
	info, err := r.info(ctx, "server")
	if err != nil {
		return "", "", err
	}
	version = info["redis_version"]
	if series, err = release.RedisSeriesFromVersion(version); err != nil {
		return "", "", failedf(backupwork.FailedUnsupported, "Redis %q is not supported", version)
	}
	return version, series, nil
}

// errSlowPull is the end of a download that stands still: Docker itself waits for ever.
var errSlowPull = errors.New("Docker Hub is too slow")

// pullImage takes an image by its digest, unless it is here.
func pullImage(ctx context.Context, image string) error {
	ctx, cancel := context.WithTimeoutCause(ctx, redisSaveTimeout, errSlowPull)
	defer cancel()
	if _, err := docker(ctx, nil, "image", "inspect", image); err == nil {
		return nil
	}
	if err := threeTries(ctx, 5*time.Second, func() error { return dockerDo(ctx, "pull", "--quiet", image) }); err != nil {
		return notLoaded(image, err)
	}
	// Docker does not wait for the disk. After a power cut the image could have empty files,
	// and Redis would not start with it. The owner may have moved the folder to a larger disk.
	folder, _ := docker(ctx, nil, "info", "--format", "{{.DockerRootDir}}")
	imagesToDisk(strings.TrimSpace(folder))
	return nil
}

func notLoaded(image string, err error) error {
	err = fmt.Errorf("download Redis %s: %w", release.RedisImageVersion(image), err)
	if errors.Is(err, syscall.ENOSPC) {
		return failed(backupwork.FailedNoSpace, err)
	}
	return &restoreError{code: backupwork.FailedRedis, detail: backupwork.DetailDownload, err: err}
}

// useless is what Docker says when another try soon after cannot help. The code
// "toomanyrequests" comes only from its older store of images.
var useless = regexp.MustCompile(`(?i)no space left on device|too ?many ?requests|pull rate limit`)

// threeTries is for a download, because a registry fails now and then. Each try begins
// from the start. The second break is twice as long as the first. When ctx ends a try,
// the fault before it says more, and otherwise the cause.
func threeTries(ctx context.Context, pause time.Duration, do func() error) (err error) {
	for try := 1; ; try++ {
		before := err
		if err = do(); err != nil && ctx.Err() != nil {
			if before != nil {
				return before
			}
			return context.Cause(ctx)
		}
		if err == nil || try == 3 || useless.MatchString(err.Error()) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(try) * pause):
		}
	}
}

// dockerDo is for what sees no data, so the error may say what Docker said.
func dockerDo(ctx context.Context, args ...string) error {
	return runDocker(tool{path: dockerBinary, clean: true, stdout: io.Discard, args: args}, ctx)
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
