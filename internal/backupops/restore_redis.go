package backupops

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"maps"
	"math"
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
	// redisAnswer is what Redis gets for one answer while it is watched.
	redisAnswer = 30 * time.Second

	// The settings that this relies on, as the installer wrote them.
	redisConf  = "/usr/local/etc/redis/redis.conf"
	roomToMove = 16 << 20 // for the files that Redis makes at its start
)

var redisAsInstalled = map[string]string{"dir": "/data", "appendonly": "yes", "appenddirname": redisData, "appendfilename": "appendonly.aof", "aclfile": "/data/" + redisUsers}

// redisSilence is how long Redis may say nothing. It answers while it loads its data,
// but not while it runs a function library from them, for which it has no time limit.
var redisSilence = 5 * time.Minute

// redisPoll is how often a start is looked at.
var redisPoll = 200 * time.Millisecond

// dumpVersions is the newest form of a dump that each series reads.
var dumpVersions = map[string]int{"8.2": 12, "8.8": 14, "8.12": 17}

// newestHelps says that this series cannot read a dump of that form and the newest one can.
func newestHelps(series string, form int) bool {
	newest, known := dumpVersions[series]
	return known && form > newest && form <= dumpVersions[release.NewestRedis]
}

// redisRestorer exchanges the data in the Redis container of this server. Only one of
// its calls may run at a time.
type redisRestorer struct {
	cfg       config.Config // how the administrator signs in
	container string
	// look is set for one that only looks at this Redis while a job can be at work.
	look bool
	// leftOut names the users of the last replace that did not come back, because
	// Redgres gives nobody what they were allowed to do.
	leftOut []backupwork.Left
	dump    *checkedDump
}

// checkedDump is what check has seen, so that replace takes the same bytes.
type checkedDump struct {
	size, used    int64
	keys, expired int64 // Redis loads the expired ones too, and then removes them
	sum           [sha256.Size]byte
}

func newRedisRestorer(cfg config.Config) *redisRestorer {
	return &redisRestorer{cfg: cfg, container: redisContainer}
}

// check says whether this Redis can take the dump, how many keys come back with it and
// how much memory they took. It changes nothing, and Redis need not run for it.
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
	version, settings, err := r.settings(ctx)
	if err != nil {
		return 0, 0, err
	}
	series, _ := release.RedisSeriesFromVersion(version)
	newest, known := dumpVersions[series]
	if !known {
		return 0, 0, failedf(backupwork.FailedUnsupported, "Redis %q is not supported", version)
	}
	if head.version > newest {
		return 0, 0, &restoreError{code: backupwork.FailedRedisOld, detail: head.redis,
			err: fmt.Errorf("the dump has form %d, and Redis %s reads up to %d", head.version, version, newest)}
	}
	limit, ok := redisBytes(settings["maxmemory"])
	if !ok {
		return 0, 0, failedf(backupwork.FailedUnsupported, "Redis has maxmemory %q", settings["maxmemory"])
	}
	if err := fitsMemory(head.used, limit); err != nil {
		return 0, 0, err
	}
	dump := &checkedDump{size: stat.Size(), used: head.used}
	if err := r.checkRDB(ctx, rdb, dump); err != nil {
		return 0, 0, err
	}
	r.dump = dump
	return dump.keys - dump.expired, dump.used, nil
}

var (
	rdbGood    = regexp.MustCompile(`(?m)^\[offset ([0-9]+)\] \\o/ RDB looks OK! \\o/$`)
	rdbKeys    = regexp.MustCompile(`(?m)^\[info\] ([0-9]+) keys read$`)
	rdbExpired = regexp.MustCompile(`(?m)^\[info\] ([0-9]+) already expired$`)
)

// aboutRedis is a script that prints the version of Redis and its settings file.
const aboutRedis = `redis-server --version
[ ! -e "$1" ] || cat "$1"`

// settings returns the version of Redis and what its settings file says. It asks no
// running Redis, and after a restart nothing else counts.
func (r *redisRestorer) settings(ctx context.Context) (version string, settings map[string]string, err error) {
	answer, err := r.box(ctx, aboutRedis, redisConf)
	if err != nil {
		return "", nil, err
	}
	version, settings = readAbout(answer)
	return version, settings, nil
}

func readAbout(answer string) (version string, settings map[string]string) {
	first, file, _ := strings.Cut(answer, "\n")
	for _, word := range strings.Fields(first) {
		if v, ok := strings.CutPrefix(word, "v="); ok {
			version = v
		}
	}
	return version, redisSettingsIn(file)
}

// redisSettingsIn reads the settings that have one value. Of two lines the last counts.
func redisSettingsIn(file string) map[string]string {
	settings := map[string]string{"maxmemory": "0", "appenddirname": redisData, "appendfilename": "appendonly.aof"}
	for line := range strings.Lines(file) {
		if fields := strings.Fields(line); len(fields) == 2 {
			settings[strings.ToLower(fields[0])] = strings.Trim(fields[1], `"'`)
		}
	}
	return settings
}

// redisBytes reads a size as a settings file of Redis has it.
func redisBytes(text string) (int64, bool) {
	text = strings.ToLower(text)
	number := strings.TrimRight(text, "bkmg")
	unit, known := map[string]int64{"": 1, "b": 1, "k": 1e3, "kb": 1 << 10, "m": 1e6, "mb": 1 << 20, "g": 1e9, "gb": 1 << 30}[text[len(number):]]
	n, err := strconv.ParseInt(number, 10, 64)
	return n * unit, known && err == nil && n >= 0 && n <= math.MaxInt64/unit
}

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
	good, keys, expired := rdbGood.FindAllSubmatch(out.data, -1), rdbKeys.FindAllSubmatch(out.data, -1), rdbExpired.FindAllSubmatch(out.data, -1)
	if err != nil || len(good) == 0 || len(keys) == 0 || len(expired) == 0 {
		return failedf(backupwork.FailedDamaged, "Redis cannot read the dump")
	}
	// Redis would run whatever stands behind the end of the dump as commands, with all
	// rights.
	if end := string(good[len(good)-1][1]); end != strconv.FormatInt(dump.size, 10) {
		return failedf(backupwork.FailedDamaged, "the dump ends at byte %s of %d", end, dump.size)
	}
	dump.keys, err = strconv.ParseInt(string(keys[len(keys)-1][1]), 10, 64)
	if err == nil {
		dump.expired, err = strconv.ParseInt(string(expired[len(expired)-1][1]), 10, 64)
	}
	sum.Sum(dump.sum[:0])
	return err
}

// replace puts the dump in the place of the present data. users is an ACL LIST from a
// backup: its users take the place of all present ones but default, which is how this
// server signs in. Without it the present users stay. keep is the name of the folder
// in /data for what was there; empty removes it. When replace fails, Redis has again
// what was there. A Redis that cannot read its own files gets the dump as well.
func (r *redisRestorer) replace(ctx context.Context, rdb *os.File, users io.Reader, keep string) (keys int64, err error) {
	if keep != "" && !validKeep(keep) {
		return 0, failedf(backupwork.FailedInternal, "%q cannot be the name of kept data", keep)
	}
	if r.dump == nil {
		if _, _, err := r.check(ctx, rdb); err != nil {
			return 0, err
		}
	}
	if err := r.prepare(ctx, keep, r.dump.size); err != nil {
		return 0, err
	}
	r.leftOut = nil
	var list string
	var names []string
	if users != nil {
		present, err := r.box(ctx, `grep '^user default ' `+redisUsers+` || true`)
		if err != nil {
			return 0, err
		}
		if list, names, r.leftOut, err = userFile(present, users); err != nil {
			return 0, err
		}
	}
	if err := r.fill(ctx, rdb, list); err != nil {
		// Half a dump is in the way when the disk is full.
		_, gone := r.box(context.WithoutCancel(ctx), `rm -rf `+newData+`
sync -f .`)
		return 0, errors.Join(err, gone)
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
	return r.dump.keys - r.dump.expired, nil
}

// exchange lets the kept data and the present data change places. Users that were
// kept with the data go with it.
func (r *redisRestorer) exchange(ctx context.Context, keep string) (keys int64, err error) {
	if err := r.prepare(ctx, "", 0); err != nil {
		return 0, err
	}
	if _, err := r.sizeOf(ctx, keep); err != nil {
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
// replace made is in its folder. It can be called at any time. That Redis cannot read
// what was there before is no error: nothing is open then, and replace can help.
func (r *redisRestorer) recover(ctx context.Context) error {
	if _, err := r.undo(ctx); !errors.Is(err, errUnreadable) {
		return err
	}
	return nil
}

// undo brings back what was there when an exchange is not finished, and says whether
// one was open.
func (r *redisRestorer) undo(ctx context.Context) (open bool, err error) {
	ctx, cancel := context.WithTimeout(ctx, redisLoadTimeout)
	defer cancel()
	if err := r.makeAgain(ctx); err != nil { // changeSeries may have been cut off
		return false, err
	}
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
	if _, err := r.start(ctx, nil); err != nil {
		return open, fmt.Errorf("start with what was there: %w", err)
	}
	return open, nil
}

// prepare ends what was under way. It makes sure that Redis is what this can work with,
// that everything it knows is in its files, and that there is room for size bytes.
func (r *redisRestorer) prepare(ctx context.Context, keep string, size int64) error {
	switch _, err := r.undo(ctx); {
	case errors.Is(err, errUnreadable): // it knows nothing, and its files stay as they are
	case err != nil:
		return err
	default:
		if err := r.save(ctx); err != nil {
			return err
		}
	}
	if err := r.afterRestart(ctx); err != nil {
		return err
	}
	answer, err := r.box(ctx, `[ -z "$1" ] || [ ! -e "$1" ] || { echo "$1 is there already" >&2; exit 1; }
df -B1 --output=avail . | tail -n 1`, keep)
	if err != nil {
		return err
	}
	free, err := strconv.ParseInt(answer, 10, 64)
	if err != nil {
		return failedf(backupwork.FailedRedis, "read the free space: %w", err)
	}
	need := int64(roomToMove)
	if size > 0 {
		need = size + spareBytes
	}
	if free < need {
		return &restoreError{code: backupwork.FailedNoSpace, need: need, free: free,
			err: fmt.Errorf("not enough free disk space for Redis: %d MiB needed, %d MiB free", need>>20, free>>20)}
	}
	return nil
}

// afterRestart looks at the settings that Redis gets with its next start.
func (r *redisRestorer) afterRestart(ctx context.Context) error {
	_, settings, err := r.settings(ctx)
	if err != nil {
		return err
	}
	if err := asInstalled(settings); err != nil {
		return fmt.Errorf("after a restart: %w", err)
	}
	return nil
}

func asInstalled(settings map[string]string) error {
	for name, want := range redisAsInstalled {
		if settings[name] != want {
			return failedf(backupwork.FailedUnsupported, "Redis has %s %q instead of %q", name, settings[name], want)
		}
	}
	return nil
}

// save makes sure that a running Redis writes everything into its files.
func (r *redisRestorer) save(ctx context.Context) error {
	answer, err := r.ask(ctx, "CONFIG GET "+strings.Join(slices.Sorted(maps.Keys(redisAsInstalled)), " "))
	if err != nil {
		return err
	}
	settings := map[string]string{}
	for pair := range slices.Chunk(strings.Split(answer, "\n"), 2) {
		if len(pair) == 2 {
			settings[pair[0]] = pair[1]
		}
	}
	if err := asInstalled(settings); err != nil {
		return err
	}
	return r.saveUsers(ctx)
}

// saveUsers writes the users into their file. Those that are only in memory would be gone
// after the restart.
func (r *redisRestorer) saveUsers(ctx context.Context) error {
	if answer, err := r.ask(ctx, "ACL SAVE"); err != nil || answer != "OK" {
		return errors.Join(failedf(backupwork.FailedRedis, "Redis did not write its user file"), err)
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
	state, err := r.start(ctx, holds)
	if err != nil {
		return err
	}
	if state["aof_enabled"] != "1" {
		return failedf(backupwork.FailedRedis, "Redis started without its append-only file")
	}
	if err := right(ctx, state); err != nil {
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

// holds looks at the memory of Redis while it loads. What a dump says about that is
// foreign, and the limit does not hold before everything is loaded.
func holds(info map[string]string) error {
	used, err1 := strconv.ParseInt(info["used_memory"], 10, 64)
	limit, err2 := strconv.ParseInt(info["maxmemory"], 10, 64)
	if err := errors.Join(err1, err2); err != nil {
		return failedf(backupwork.FailedRedis, "read the memory of Redis: %w", err)
	}
	return fitsMemory(used, limit)
}

// fitsMemory compares with what Redis may hold. Beyond that it refuses every write. A
// tenth more is allowed: a Redis that was full when it was saved is a little above.
func fitsMemory(used, limit int64) error {
	if limit > 0 && used-limit > limit/10 {
		return &restoreError{code: backupwork.FailedMemory, need: used, free: limit,
			err: fmt.Errorf("the data needs at least %d MiB, and Redis may use %d MiB here", used>>20, limit>>20)}
	}
	return nil
}

// stop ends Redis without the dump that it writes on the way out: everything is in the
// append-only file, and the dump takes time and space. A Redis that does not answer
// does not end by itself either.
func (r *redisRestorer) stop(ctx context.Context) error {
	asking, cancel := context.WithTimeout(ctx, redisAnswer)
	defer cancel()
	patience := "120"
	if _, err := r.ask(asking, `CONFIG SET save ""`); err != nil {
		patience = "10"
	}
	ctx, cancel = context.WithTimeout(ctx, redisStopTimeout)
	defer cancel()
	if _, err := docker(ctx, nil, "stop", "-t", patience, r.container); err != nil {
		return failedf(backupwork.FailedRedis, "stop Redis: %w", err)
	}
	return nil
}

var errUnreadable = errors.New("Redis cannot read its files and starts again and again")

// start returns what Redis says about its data and its memory as soon as it has loaded
// them. fits, when there is one, looks at the same while it loads. A Redis that cannot
// read its files is started by Docker again and again, so a restart ends the waiting.
func (r *redisRestorer) start(ctx context.Context, fits func(map[string]string) error) (map[string]string, error) {
	first, answered := -1, time.Now()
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
			first, answered = restarts, time.Now()
			fallthrough
		default:
			if restarts > first {
				return nil, failed(backupwork.FailedRedis, errUnreadable)
			}
			asking, cancel := context.WithTimeout(ctx, redisAnswer)
			info, err := r.info(asking, "persistence memory")
			cancel()
			switch {
			case errors.Is(err, errSignIn):
				return nil, err
			case err != nil:
				if time.Since(answered) > redisSilence {
					return nil, failedf(backupwork.FailedRedis, "Redis runs, and does not answer")
				}
			default:
				answered = time.Now()
				if fits != nil {
					if err := fits(info); err != nil {
						return nil, err
					}
				}
				if info["loading"] == "0" {
					return info, nil
				}
			}
		}
		select {
		case <-ctx.Done():
			return nil, failedf(backupwork.FailedRedis, "wait for Redis: %w", ctx.Err())
		case <-time.After(redisPoll):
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

// run starts the image of Redis once, locked in, with one name for all that a job does.
// So whatever a killed one left running ends before the next one begins.
func (r *redisRestorer) run(ctx context.Context, stdin func() io.Reader, stdout io.Writer, options []string, args ...string) error {
	_, _, image, err := r.inspect(ctx)
	if err != nil {
		return err
	}
	name := r.container + "-restore"
	if r.look {
		name = r.container + "-look"
	}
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
		err := runDocker(command, ctx)
		if r.look && ctx.Err() != nil { // nobody has to come back for it
			ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
			_, _ = docker(ctx, nil, "rm", "--force", "--volumes", name)
			cancel()
		}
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
	if strings.HasPrefix(answer, "BUSY ") { // an application has a script that does not end
		return "", failedf(backupwork.FailedRedis, "Redis does nothing but run a script")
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
