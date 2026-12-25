package backupops

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/release"
)

// Redis reads its data once, at its start, from the append-only file in /data. A dump
// can be the first part of that file, so a restore puts it there while Redis is
// stopped and moves the present data into another folder.
//
// Everything in /data is done by a container without network and rights, as the
// account that owns it. The folder belongs to Redis, which reads foreign data, so
// root follows no path in it.
const (
	redisData  = "appendonlydir"
	redisUsers = "users.acl"
	// newData is what comes in, while it is made ready. While data from a folder takes
	// the place of the present one, that lies in swapPrefix and the name of the folder:
	// this is the record from which recover sees what was under way.
	newData    = "restore.new"
	swapPrefix = "swap."

	// The dump is the first part of the append-only file, and the only one. Redis adds
	// the others itself.
	redisBase     = "appendonly.aof.1.base.rdb"
	redisManifest = "file " + redisBase + " seq 1 type b\n"

	redisStopTimeout = 3 * time.Minute
)

// dumpVersions is the newest form of a dump that each series reads.
var dumpVersions = map[string]int{"8.2": 12, "8.8": 14}

// redisRestorer exchanges the data in the Redis container of this server. Only one of
// its calls may run at a time.
type redisRestorer struct {
	cfg       config.Config // how the administrator signs in
	container string
	// leftOut names the users of the last replace that did not come back, because
	// Redgres gives nobody what they were allowed to do.
	leftOut []backupwork.Left
	dump    *checkedDump
}

// checkedDump is what check has seen, so that replace takes the same bytes.
type checkedDump struct {
	size, keys, used int64
	sum              [sha256.Size]byte
}

func newRedisRestorer(cfg config.Config) *redisRestorer {
	return &redisRestorer{cfg: cfg, container: redisContainer}
}

// check says whether this Redis can take the dump, how many keys it has and how much
// memory they took. It changes nothing.
func (r *redisRestorer) check(ctx context.Context, rdb *os.File) (keys, usedBytes int64, err error) {
	ctx, cancel := context.WithTimeout(ctx, redisSaveTimeout)
	defer cancel()
	r.dump = nil
	stat, err := rdb.Stat()
	if err != nil {
		return 0, 0, failed(backupwork.FailedInternal, err)
	}
	head, err := readDumpHead(io.NewSectionReader(rdb, 0, stat.Size()))
	if err != nil {
		return 0, 0, failed(backupwork.FailedDamaged, err)
	}
	info, err := r.info(ctx, "server memory")
	if err != nil {
		return 0, 0, err
	}
	series, _ := release.RedisSeriesFromVersion(info["redis_version"])
	newest, known := dumpVersions[series]
	if !known {
		return 0, 0, failedf(backupwork.FailedUnsupported, "Redis %q is not supported", info["redis_version"])
	}
	if head.version > newest {
		return 0, 0, &restoreError{code: backupwork.FailedRedisOld, detail: head.redis,
			err: fmt.Errorf("the dump has form %d, and Redis %s reads up to %d", head.version, info["redis_version"], newest)}
	}
	if err := fitsMemory(head.used, info); err != nil {
		return 0, 0, err
	}
	dump := &checkedDump{size: stat.Size(), used: head.used}
	if err := r.checkRDB(ctx, rdb, dump); err != nil {
		return 0, 0, err
	}
	r.dump = dump
	return dump.keys, dump.used, nil
}

var (
	rdbGood = regexp.MustCompile(`(?m)^\[offset ([0-9]+)\] \\o/ RDB looks OK! \\o/$`)
	rdbKeys = regexp.MustCompile(`(?m)^\[info\] ([0-9]+) keys read$`)
)

// checkRDB has the program that comes with this Redis read the whole dump.
func (r *redisRestorer) checkRDB(ctx context.Context, rdb *os.File, dump *checkedDump) error {
	sum := sha256.New()
	dumped := func() io.Reader {
		sum.Reset()
		return io.TeeReader(contextReader{ctx, io.NewSectionReader(rdb, 0, dump.size)}, sum)
	}
	var out tailBuffer
	// It holds one key at a time, and one key can be nearly everything.
	err := r.run(ctx, dumped, &out, []string{"--read-only", "--memory=" + strconv.FormatInt(dump.used+256<<20, 10), "--entrypoint=redis-check-rdb"}, "/dev/stdin")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil && !bytes.Contains(out.data, []byte("keys read")) {
		return failedf(backupwork.FailedRedis, "check the dump: %w", err)
	}
	good, keys := rdbGood.FindAllSubmatch(out.data, -1), rdbKeys.FindAllSubmatch(out.data, -1)
	if err != nil || len(good) == 0 || len(keys) == 0 {
		return failedf(backupwork.FailedDamaged, "Redis cannot read the dump")
	}
	// Redis would run whatever stands behind the end of the dump as commands, with all
	// rights.
	if end := string(good[len(good)-1][1]); end != strconv.FormatInt(dump.size, 10) {
		return failedf(backupwork.FailedDamaged, "the dump ends at byte %s of %d", end, dump.size)
	}
	dump.keys, err = strconv.ParseInt(string(keys[len(keys)-1][1]), 10, 64)
	sum.Sum(dump.sum[:0])
	return err
}

// replace puts the dump in the place of the present data. users is an ACL LIST from a
// backup: its users take the place of all present ones but default, which is how this
// server signs in. Without it the present users stay. keep is the name of the folder
// in /data for what was there; empty removes it. When replace fails, Redis runs with
// what was there.
func (r *redisRestorer) replace(ctx context.Context, rdb *os.File, users io.Reader, keep string) (keys int64, err error) {
	if keep != "" && !validKeep(keep) {
		return 0, failedf(backupwork.FailedInternal, "%q cannot be the name of kept data", keep)
	}
	if err := r.recover(ctx); err != nil {
		return 0, err
	}
	if r.dump == nil {
		if _, _, err := r.check(ctx, rdb); err != nil {
			return 0, err
		}
	}
	r.leftOut = nil
	var list string
	var names []string
	if users != nil {
		present, err := r.ask(ctx, "ACL LIST")
		if err != nil {
			return 0, err
		}
		if list, names, r.leftOut, err = userFile(present, users); err != nil {
			return 0, err
		}
	}
	if err := r.prepare(ctx, keep, r.dump.size+int64(len(list))); err != nil {
		return 0, err
	}
	if err := r.fill(ctx, rdb, list); err != nil {
		return 0, err
	}
	err = r.change(ctx, newData, keep, func(ctx context.Context, state map[string]string) error {
		if loaded := state["rdb_last_load_keys_loaded"]; loaded != strconv.FormatInt(r.dump.keys, 10) {
			return failedf(backupwork.FailedRedis, "Redis loaded %q keys of %d", loaded, r.dump.keys)
		}
		if users == nil {
			return nil
		}
		answer, err := r.ask(ctx, "ACL USERS")
		if err != nil {
			return err
		}
		if got := strings.Fields(answer); !slices.Equal(slices.Sorted(slices.Values(got)), slices.Sorted(slices.Values(names))) {
			return failedf(backupwork.FailedRedis, "Redis has %d users instead of %d", len(got), len(names))
		}
		return nil
	})
	if err != nil {
		return 0, err
	}
	return r.dump.keys, nil
}

// exchange lets the kept data and the present data change places. Users that were
// kept with the data go with it.
func (r *redisRestorer) exchange(ctx context.Context, keep string) (keys int64, err error) {
	if err := r.recover(ctx); err != nil {
		return 0, err
	}
	if _, err := r.sizeOf(ctx, keep); err != nil {
		return 0, err
	}
	if err := r.prepare(ctx, "", 0); err != nil {
		return 0, err
	}
	err = r.change(ctx, keep, keep, func(ctx context.Context, _ map[string]string) (err error) {
		keys, err = r.countKeys(ctx)
		return err
	})
	return keys, err
}

// forget deletes kept data. That it is gone already is no error.
func (r *redisRestorer) forget(ctx context.Context, keep string) error {
	if !validKeep(keep) {
		return failedf(backupwork.FailedKept, "%q is not the name of kept data", keep)
	}
	_, err := r.box(ctx, `rm -rf restore.gone
if [ -e "$1" ]; then mv -T "$1" restore.gone; rm -rf restore.gone; fi
sync -f .`, keep)
	return err
}

// sizeOf is what kept data takes on the disk.
func (r *redisRestorer) sizeOf(ctx context.Context, keep string) (int64, error) {
	if !validKeep(keep) {
		return 0, failedf(backupwork.FailedKept, "%q is not the name of kept data", keep)
	}
	answer, err := r.box(ctx, `[ ! -d "$1/`+redisData+`" ] || du -sb "$1" | cut -f1`, keep)
	if err != nil {
		return 0, err
	}
	if answer == "" {
		return 0, failedf(backupwork.FailedKept, "%s is not in /data", keep)
	}
	bytes, err := strconv.ParseInt(answer, 10, 64)
	if err != nil {
		return 0, failedf(backupwork.FailedRedis, "measure the kept data: %w", err)
	}
	return bytes, nil
}

// recover ends what a power cut or a kill left in the middle: Redis runs, with what
// was there before when the exchange was not finished. Kept data that a finished
// replace made is in its folder. It can be called at any time.
func (r *redisRestorer) recover(ctx context.Context) error {
	_, err := r.undo(ctx)
	return err
}

// undo brings back what was there when an exchange is not finished, and says whether
// one was open.
func (r *redisRestorer) undo(ctx context.Context) (open bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, redisLoadTimeout)
	defer cancel()
	found, err := r.box(ctx, `for swap in `+swapPrefix+`*; do [ ! -d "$swap" ] || echo "$swap"; done`)
	if err != nil {
		return false, err
	}
	if open = found != ""; open {
		if err := r.stop(ctx); err != nil {
			return open, err
		}
	}
	// Each file is either in the folder with what was there, or in its place already.
	// What took its place goes back to where it came from. When that is there as well,
	// a Redis without data has made a file.
	if _, err := r.box(ctx, `for swap in `+swapPrefix+`*; do
  [ -d "$swap" ] || continue
  from=${swap#`+swapPrefix+`}
  for f in `+redisData+` `+redisUsers+`; do
    [ -e "$swap/$f" ] || continue
    if [ -e "$f" ]; then
      if [ -e "$from/$f" ]; then rm -rf "$f"; else mkdir -p "$from"; mv -T "$f" "$from/$f"; fi
    fi
    mv -T "$swap/$f" "$f"
  done
  sync -f .
  rmdir "$swap"
done
rm -rf `+newData+` restore.gone
sync -f .`); err != nil {
		return open, err
	}
	_, err = r.start(ctx)
	return open, err
}

// prepare makes sure that Redis is what this can work with, and that size bytes and
// the reserve are free.
func (r *redisRestorer) prepare(ctx context.Context, keep string, size int64) error {
	answer, err := r.ask(ctx, "CONFIG GET dir appendonly appenddirname appendfilename aclfile")
	if err != nil {
		return err
	}
	settings := map[string]string{}
	for pair := range slices.Chunk(strings.Split(answer, "\n"), 2) {
		if len(pair) == 2 {
			settings[pair[0]] = pair[1]
		}
	}
	for name, want := range map[string]string{"dir": "/data", "appendonly": "yes", "appenddirname": redisData, "appendfilename": "appendonly.aof", "aclfile": "/data/" + redisUsers} {
		if settings[name] != want {
			return failedf(backupwork.FailedUnsupported, "Redis has %s %q instead of %q", name, settings[name], want)
		}
	}
	info, err := r.info(ctx, "server")
	if err != nil {
		return err
	}
	// Users that are only in memory would be gone after the restart.
	if answer, err := r.ask(ctx, "ACL SAVE"); err != nil || answer != "OK" {
		return errors.Join(failedf(backupwork.FailedRedis, "Redis did not write its user file"), err)
	}
	answer, err = r.box(ctx, `grep -Eqx 'appendonly[[:space:]]+yes[[:space:]]*' "$1" && echo file || echo memory
[ -z "$2" ] || [ ! -e "$2" ] || { echo "$2 is there already" >&2; exit 1; }
df -B1 --output=avail . | tail -n 1`, info["config_file"], keep)
	if err != nil {
		return err
	}
	var from string
	var have int64
	if _, err := fmt.Sscan(answer, &from, &have); err != nil {
		return failedf(backupwork.FailedRedis, "read the free space: %w", err)
	}
	if from != "file" { // then a restart would take the data from dump.rdb
		return failedf(backupwork.FailedUnsupported, "appendonly is on, but not in the settings file of Redis")
	}
	if need := size + spareBytes; have < need {
		return &restoreError{code: backupwork.FailedNoSpace, need: need, free: have,
			err: fmt.Errorf("not enough free disk space for Redis: %d MiB needed, %d MiB free", need>>20, have>>20)}
	}
	return nil
}

// fill puts the dump, and the users when there are some, into newData.
func (r *redisRestorer) fill(ctx context.Context, rdb *os.File, users string) error {
	ctx, cancel := context.WithTimeout(ctx, redisSaveTimeout)
	defer cancel()
	reader, writer := io.Pipe()
	go func() {
		archive := tar.NewWriter(writer)
		folder := func(name string) error {
			return archive.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: name, Mode: 0o700, Uid: redisUID, Gid: redisUID})
		}
		file := func(name string, size int64, body io.Reader) error {
			err := archive.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o600, Uid: redisUID, Gid: redisUID})
			if err == nil {
				_, err = io.Copy(archive, contextReader{ctx, body})
			}
			return err
		}
		sum := sha256.New()
		err := errors.Join(folder(newData), folder(newData+"/"+redisData),
			file(newData+"/"+redisData+"/"+redisBase, r.dump.size, io.TeeReader(io.NewSectionReader(rdb, 0, r.dump.size), sum)),
			file(newData+"/"+redisData+"/appendonly.aof.manifest", int64(len(redisManifest)), strings.NewReader(redisManifest)))
		if err == nil && users != "" {
			err = file(newData+"/"+redisUsers, int64(len(users)), strings.NewReader(users))
		}
		if err == nil && [sha256.Size]byte(sum.Sum(nil)) != r.dump.sum {
			err = failedf(backupwork.FailedDamaged, "the dump changed after it was checked")
		}
		if err == nil {
			err = archive.Close()
		}
		writer.CloseWithError(err) // without its end, Docker takes no archive
	}()
	defer reader.Close()
	if _, err := docker(ctx, reader, "cp", "-", r.container+":/data"); err != nil {
		var known *restoreError
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case errors.As(err, &known): // from the other end of the pipe
			return known
		}
		return failedf(backupwork.FailedRedis, "copy the dump into Redis: %w", err)
	}
	_, err := r.box(ctx, `sync -f .`)
	return err
}

// change stops Redis, puts the data in the folder from into the place of the present
// one, which goes to keep, and starts Redis. right says whether it came back as it
// should; otherwise everything goes back.
func (r *redisRestorer) change(ctx context.Context, from, keep string, right func(context.Context, map[string]string) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	// To stop here would mean to go back, which takes as long as to go on.
	ctx = context.WithoutCancel(ctx)
	err := r.exchangeFiles(ctx, from, keep, right)
	if err == nil {
		return nil
	}
	open, undoErr := r.undo(ctx)
	if !open && undoErr == nil && errors.Is(err, errKeeping) {
		return nil // the last step was done, only its answer was lost
	}
	return errors.Join(err, undoErr)
}

// errKeeping is about the step that makes an exchange final.
var errKeeping = errors.New("put away what was there")

func (r *redisRestorer) exchangeFiles(ctx context.Context, from, keep string, right func(context.Context, map[string]string) error) error {
	ctx, cancel := context.WithTimeout(ctx, redisLoadTimeout)
	defer cancel()
	if err := r.stop(ctx); err != nil {
		return err
	}
	if _, err := r.box(ctx, `mkdir "`+swapPrefix+`$1"
for f in `+redisData+` `+redisUsers+`; do
  [ -e "$1/$f" ] || continue
  mv -T "$f" "`+swapPrefix+`$1/$f"
  mv -T "$1/$f" "$f"
done
sync -f .`, from); err != nil {
		return err
	}
	state, err := r.start(ctx)
	if err != nil {
		return err
	}
	if state["aof_enabled"] != "1" {
		return failedf(backupwork.FailedRedis, "Redis started without its append-only file")
	}
	info, err := r.info(ctx, "memory")
	if err != nil {
		return err
	}
	used, err := strconv.ParseInt(info["used_memory"], 10, 64)
	if err != nil {
		return failedf(backupwork.FailedRedis, "read the memory of Redis: %w", err)
	}
	if err := errors.Join(fitsMemory(used, info), right(ctx, state)); err != nil {
		return err
	}
	if keep == "" {
		keep = "restore.gone"
	}
	// One rename makes it final. What Redis saved in dump.rdb is from before, and it
	// does not read that file.
	if _, err := r.box(ctx, `mv -T "`+swapPrefix+`$1" "$2"
sync -f .
rm -rf `+newData+` restore.gone dump.rdb || true`, from, keep); err != nil {
		return fmt.Errorf("%w: %w", errKeeping, err)
	}
	return nil
}

// fitsMemory compares with what Redis may hold. It loads more than that without an
// error, and then refuses every write.
func fitsMemory(used int64, info map[string]string) error {
	limit, err := strconv.ParseInt(info["maxmemory"], 10, 64)
	if err != nil {
		return failedf(backupwork.FailedRedis, "read the memory limit of Redis: %w", err)
	}
	if limit > 0 && used > limit {
		return &restoreError{code: backupwork.FailedMemory, need: used, free: limit,
			err: fmt.Errorf("the data needs %d MiB, and Redis may use %d MiB here", used>>20, limit>>20)}
	}
	return nil
}

// stop ends Redis without the dump that it writes on the way out: everything is in the
// append-only file, and the dump takes time and space.
func (r *redisRestorer) stop(ctx context.Context) error {
	_, _ = r.ask(ctx, `CONFIG SET save ""`)
	ctx, cancel := context.WithTimeout(ctx, redisStopTimeout)
	defer cancel()
	if _, err := docker(ctx, nil, "stop", "-t", "120", r.container); err != nil {
		return failedf(backupwork.FailedRedis, "stop Redis: %w", err)
	}
	return nil
}

// start returns what Redis says about its data as soon as it has loaded it. A Redis
// that cannot read its files is started by Docker again and again, so a restart ends
// the waiting.
func (r *redisRestorer) start(ctx context.Context) (map[string]string, error) {
	first := -1
	for {
		status, restarts, _, err := r.inspect(ctx)
		if err != nil {
			return nil, err
		}
		switch {
		case status == "exited" || status == "created":
			// A stop that was under way can end it once more after this.
			if _, err := docker(ctx, nil, "start", r.container); err != nil {
				return nil, failedf(backupwork.FailedRedis, "start Redis: %w", err)
			}
			first = -1
		case status == "paused" || status == "dead" || status == "removing":
			return nil, failedf(backupwork.FailedRedis, "the container %s is %s", r.container, status)
		case first < 0:
			first = restarts
			fallthrough
		default:
			if restarts > first {
				return nil, failedf(backupwork.FailedRedis, "Redis cannot read its files and starts again and again")
			}
			state, err := r.info(ctx, "persistence")
			if errors.Is(err, errSignIn) {
				return nil, err
			}
			if err == nil && state["loading"] == "0" {
				return state, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, failedf(backupwork.FailedRedis, "wait for Redis: %w", ctx.Err())
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func (r *redisRestorer) inspect(ctx context.Context) (status string, restarts int, image string, err error) {
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	answer, err := docker(ctx, nil, "inspect", "--type=container", "--format={{.State.Status}} {{.RestartCount}} {{.Image}}", r.container)
	if err != nil {
		return "", 0, "", failedf(backupwork.FailedRedis, "look for the container %s: %w", r.container, err)
	}
	if _, err := fmt.Sscan(answer, &status, &restarts, &image); err != nil {
		return "", 0, "", failedf(backupwork.FailedRedis, "Docker says %q about %s", answer, r.container)
	}
	return status, restarts, image, nil
}

// box runs a shell script in the data folder of Redis, whether that runs or not. Any
// command that fails ends it.
func (r *redisRestorer) box(ctx context.Context, script string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, redisSaveTimeout)
	defer cancel()
	var out bytes.Buffer
	if err := r.run(ctx, nil, &out, []string{"--volumes-from=" + r.container, "--workdir=/data", "--entrypoint=/bin/sh"},
		append([]string{"-euc", script, "sh"}, args...)...); err != nil {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		return "", failedf(backupwork.FailedRedis, "work on the files of Redis: %w", err)
	}
	return strings.TrimSpace(out.String()), nil
}

// run starts the image of Redis once, locked in, with one name for all. So whatever a
// killed job left running ends before the next one begins.
func (r *redisRestorer) run(ctx context.Context, stdin func() io.Reader, stdout io.Writer, options []string, args ...string) error {
	_, _, image, err := r.inspect(ctx)
	if err != nil {
		return err
	}
	name := r.container + "-restore"
	all := []string{"run", "--rm", "--name=" + name, "--pull=never", "--network=none", "--cap-drop=ALL", "--security-opt=no-new-privileges",
		"--pids-limit=64", "--oom-score-adj=1000", "--log-driver=none", "--user=" + strconv.Itoa(redisUID) + ":" + strconv.Itoa(redisUID)}
	if stdin != nil {
		all = append(all, "--interactive")
	}
	for try := 1; ; try++ {
		// The image makes a volume for a container that brings none for /data.
		_, _ = docker(ctx, nil, "rm", "--force", "--volumes", name)
		command := tool{path: dockerBinary, stdout: stdout, clean: stdin == nil, args: slices.Concat(all, options, []string{image}, args)}
		if stdin != nil {
			command.stdin = stdin()
		}
		// 125 is from Docker, and nothing was started: it may still have been making
		// the container that a killed job had asked for.
		err := command.run(ctx)
		if err == nil || try == 5 || !strings.Contains(err.Error(), "exit status 125") {
			return err
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
}

var errSignIn = errors.New("Redis does not accept its administrator")

// ask runs one command as the administrator of this Redis. The password goes through
// the standard input, because everybody on the server can read arguments.
func (r *redisRestorer) ask(ctx context.Context, command string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	address, err := r.cfg.RedisAdminURL()
	if err != nil {
		return "", failed(backupwork.FailedRedis, err)
	}
	parsed, err := url.Parse(address)
	if err != nil {
		return "", failedf(backupwork.FailedRedis, "the administrator URL of Redis is not valid")
	}
	name := parsed.User.Username()
	if name == "" {
		name = "default"
	}
	password, _ := parsed.User.Password()
	answer, err := docker(ctx, strings.NewReader("AUTH "+quoteRedis(name)+" "+quoteRedis(password)+"\n"+command+"\n"),
		"exec", "--interactive", "--user="+strconv.Itoa(redisUID), r.container, "redis-cli", "-h", "127.0.0.1", "--raw", "--no-auth-warning")
	if err != nil {
		return "", failedf(backupwork.FailedRedis, "ask Redis: %w", err)
	}
	signedIn, answer, _ := strings.Cut(strings.ReplaceAll(answer, "\r", ""), "\n")
	if strings.HasPrefix(signedIn, "WRONGPASS ") {
		return "", failed(backupwork.FailedRedis, errSignIn)
	}
	if signedIn != "OK" {
		return "", failedf(backupwork.FailedRedis, "Redis does not answer")
	}
	return strings.TrimSuffix(answer, "\n"), nil
}

// quoteRedis writes any bytes as one word of redis-cli.
func quoteRedis(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, c := range []byte(s) {
		if c < ' ' || c > '~' || c == '"' || c == '\\' {
			fmt.Fprintf(&b, `\x%02x`, c)
		} else {
			b.WriteByte(c)
		}
	}
	return b.String() + `"`
}

func (r *redisRestorer) info(ctx context.Context, sections string) (map[string]string, error) {
	answer, err := r.ask(ctx, "INFO "+sections)
	if err != nil {
		return nil, err
	}
	values := map[string]string{}
	for line := range strings.Lines(answer) {
		if name, value, ok := strings.Cut(strings.TrimSpace(line), ":"); ok {
			values[name] = value
		}
	}
	return values, nil
}

// countKeys counts the keys of all databases.
func (r *redisRestorer) countKeys(ctx context.Context) (total int64, err error) {
	databases, err := r.info(ctx, "keyspace")
	if err != nil {
		return 0, err
	}
	for name, value := range databases {
		var keys int64
		if _, err := fmt.Sscanf(value, "keys=%d,", &keys); err != nil {
			return 0, failedf(backupwork.FailedRedis, "count the keys of %s: %w", name, err)
		}
		total += keys
	}
	return total, nil
}

// validKeep accepts names that are nothing else in /data and nothing for a shell.
func validKeep(name string) bool { return keepName.MatchString(name) && name != redisData }

var keepName = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
