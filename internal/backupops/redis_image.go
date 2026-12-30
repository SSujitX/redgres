package backupops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/release"
)

// RedisImage is the Redis container of this install and the version it runs. The job that
// looks after the server brings the patches of Redis with it: a newer version of the same
// series, with the image that this release was tested with (ADR-020). Only one of its calls
// may run at a time.
type RedisImage struct {
	redis *redisRestorer
	dir   string // of the lock and of the note
	// patience is how long Replace waits for a backup.
	patience time.Duration
}

var (
	// ErrRedisForeign is for a Redis that is not as the installer made it. A container that
	// is made again from other files could come without its users or its data.
	ErrRedisForeign = errors.New("this Redis is not as the installer made it")
	// ErrRedisUsers is for a Redis of an installer before 1.3.0 that has no file for its
	// users. Every container that is made again would come without them.
	ErrRedisUsers = errors.New("the users of this Redis are only in memory")
	// ErrRedisBusy says that a restore is at work, or a backup for longer than Replace waits.
	ErrRedisBusy = errors.New("Redis cannot be changed now")
	// ErrRedisDown says that neither version works, or that nobody knows whether one does.
	// With any other error Redis runs as before.
	ErrRedisDown = errors.New("Redis may not work now")
	// ErrRedisData is for a Redis that ends at every start, because of its own files.
	ErrRedisData = errors.New("Redis cannot read its data")
)

func redisDown(err error) error { return fmt.Errorf("%w: %w", ErrRedisDown, err) }

const (
	imageCommand = "care run" // what the other jobs read as the holder of the lock

	// redisPause is how long applications cannot write, unless Redis is stopped before.
	redisPause = 30 * time.Second
)

// redisLook is what a look takes at most. A Redis that hangs must not hold it up.
var redisLook = 10 * time.Second

// redisHeeds is enough for Redis to act on a stop. It looks for one ten times a second.
var redisHeeds = time.Second

// NewRedisImage reads nothing yet.
func NewRedisImage() *RedisImage {
	return &RedisImage{redis: newRedisRestorer(config.Config{Environment: config.EnvironmentProduction}), dir: backupwork.PrivateDir, patience: serverWait}
}

// Versions returns what runs here and the patch that this release brings, such as 8.2.9
// and 8.2.13. Both are empty when there is nothing to do, and also without a container of
// Redis. With ErrRedisForeign and ErrRedisUsers there is a newer one that waits for the
// owner. Any other error says that nobody knows.
//
// What a Replace left open that was cut off is brought to an end first, so Redis runs
// again also when nobody asks for the patch any more. As long as it still reads its data
// after that, the answer is the change that is open. With ErrRedisDown that did not work.
func (r *RedisImage) Versions(ctx context.Context) (from, to string, err error) {
	open, err := r.settleAlone(ctx)
	if err != nil {
		return "", "", err
	}
	if open != nil {
		return release.RedisImageVersion(open.From), release.RedisImageVersion(open.To), nil
	}
	p, err := r.find(ctx)
	return p.from, p.to, err
}

// Fetch downloads the image for Replace, unless it is here. Redis goes on working.
func (r *RedisImage) Fetch(ctx context.Context) error {
	p, err := r.find(ctx)
	if err != nil || p.to == "" {
		return err
	}
	return pullImage(ctx, p.image)
}

// Replace makes the container again with the newer image. Redis is away until it has read
// its data. When it does not come back with all it had, the version from before runs
// again, and the error says so. When that one does not run either, it is ErrRedisDown.
// Without a newer version nothing happens.
//
// It takes the lock of the jobs for backups, so no backup and no restore works meanwhile.
// A restore holds that lock while it waits for the job that looks after the server, so
// Replace does not wait for one: it returns ErrRedisBusy.
func (r *RedisImage) Replace(ctx context.Context) error {
	unlock, err := r.lock(ctx)
	if err != nil {
		return err
	}
	defer unlock()
	open, err := r.settle(ctx)
	if err != nil {
		return err
	}
	if err := r.signIn(); err != nil {
		if open != nil { // the new one is there, and nobody can ask it
			err = redisDown(err)
		}
		return err
	}
	if open != nil {
		ctx = context.WithoutCancel(ctx)
		return r.conclude(ctx, *open, r.whole(ctx, open.Before))
	}

	p, err := r.find(ctx)
	if err != nil || p.to == "" {
		return err
	}
	if err := pullImage(ctx, p.image); err != nil {
		return err
	}
	if err := r.ready(ctx, p); err != nil {
		return err
	}
	// To stop here would mean to go back, which takes as long as to go on.
	ctx = context.WithoutCancel(ctx)
	networks := r.redis.networks(ctx)
	before, err := r.redis.hold(ctx)
	if err != nil {
		return err
	}
	change := imageChange{From: p.present, To: p.image, Before: before, Networks: networks}
	if err := writeRecord(r.note(), change); err != nil {
		r.redis.letGo(ctx)
		return fmt.Errorf("write down what is about to be done: %w", err)
	}
	if err = r.redis.runImage(ctx, p.compose, p.image); err == nil {
		err = r.whole(ctx, before)
	}
	return r.conclude(ctx, change, err)
}

// ready makes sure that Redis can be stopped: it knows all of its data, writes everything
// into its files and finds that again after a restart. Somebody may have changed the
// settings file since its last start.
func (r *RedisImage) ready(ctx context.Context, p patch) error {
	if err := r.loaded(ctx); err != nil {
		if ctx.Err() == nil && !errors.Is(err, errSignIn) { // it did not work before either
			err = redisDown(err)
		}
		return err
	}
	if err := r.redis.save(ctx); err != nil {
		return err
	}
	if err := r.redis.afterRestart(ctx); err != nil {
		return err
	}
	if err := writeImage(p.compose, p.present); err != nil { // so it can be written later as well
		return err
	}
	return ctx.Err()
}

// unreadable is what Redis says about its files before it ends.
var unreadable = regexp.MustCompile(`reading the append only file|the truncated file is not the last file|Internal error in RDB reading|Error reading the RDB|Unable to obtain the AOF file|FATAL AOF MANIFEST FILE ERROR`)

// Answers waits until Redis works after a start. It may take long to read its data, and that is
// no error. One that ends again and again is, with ErrRedisData when its files are the reason.
func (r *RedisImage) Answers(ctx context.Context) error {
	if err := r.signIn(); err != nil {
		return err
	}
	reading, cancel := context.WithTimeout(ctx, redisLoadTimeout)
	defer cancel()
	_, err := r.redis.start(reading, nil)
	// After a power cut while Redis wrote its file anew it repairs the older part at its first
	// start and ends, in the middle of a transaction twice. Then it works.
	for try := 1; try < 3 && errors.Is(err, errUnreadable); try++ {
		_, err = r.redis.start(reading, nil)
	}
	switch {
	case errors.Is(err, errSignIn): // it answers, although not to this password
		return nil
	case ctx.Err() == nil && reading.Err() != nil: // it answers, and still reads
		return nil
	case errors.Is(err, errUnreadable):
		// One start writes about 80 lines, and the next one has written some meanwhile. Docker
		// shows nothing behind a place in this log that the same power cut has damaged, so
		// fewer lines come first.
		for _, count := range []int{100, 300} {
			for _, line := range slices.Backward(r.redis.lastLines(ctx, count, 15<<10)) {
				if unreadable.MatchString(line) {
					return fmt.Errorf("%w: %s", ErrRedisData, line)
				}
			}
		}
		return r.redis.withLog(ctx, errors.New("Redis ends at every start"))
	}
	return err
}

// WriteAnew has Redis write its file anew when it left out a damaged end at its last start, and
// waits until that is done. Such an end can be in the middle of a transaction. Redis then writes
// behind the open transaction, and its next start would drop all of that with it.
//
// It waits for a Redis that still reads its data as well, for as long as wait says yes. Without
// wait Redis is about to be stopped: one that still reads has written nothing yet, and for one
// that says nothing a restart is the way out.
// It starts none that somebody stopped. An error says that what Redis wrote since its start may
// not outlive the next one.
func (r *RedisImage) WriteAnew(ctx context.Context, wait func() bool) error {
	ctx, cancel := context.WithTimeout(ctx, redisLoadTimeout)
	defer cancel()
	if r.signIn() != nil {
		return nil
	}
	for damaged, asked := false, false; ; {
		asking, cancel := context.WithTimeout(ctx, redisLook)
		status, restarts, _, err := r.redis.inspect(asking)
		// Two ends can be the repair of its files, see Answers. One that goes on ending never works.
		if asking.Err() == nil && (err != nil || status != "running" && (status != "restarting" || restarts > 2)) {
			cancel()
			return nil
		}
		info, err := r.redis.info(asking, "persistence memory")
		cancel()
		switch {
		case errors.Is(err, errSignIn):
			return nil
		case err != nil || info["loading"] != "0":
			if wait == nil {
				return ctx.Err()
			}
		case info["aof_last_rewrite_time_sec"] != "-1" && info["aof_last_bgrewrite_status"] == "ok":
			return nil
		case !damaged && !r.leftOut(ctx):
			return nil
		case info["aof_rewrite_in_progress"] != "0" || info["aof_rewrite_scheduled"] != "0":
			damaged = true
		case asked:
			return r.redis.withLog(ctx, errors.New("Redis could not write its file anew"))
		default:
			damaged, asked = true, true
			if err := r.fits(ctx, info); err != nil {
				return err
			}
			if _, err := r.redis.ask(ctx, "BGREWRITEAOF"); err != nil {
				return err
			}
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(redisPoll):
		}
		if wait != nil && !wait() {
			return nil
		}
	}
}

// fits makes sure that the new file has room beside the one that is there. PostgreSQL stops on
// a disk that is full.
func (r *RedisImage) fits(ctx context.Context, info map[string]string) error {
	need, err := strconv.ParseInt(info["used_memory"], 10, 64)
	if err != nil {
		return fmt.Errorf("read the memory of Redis: %w", err)
	}
	answer, err := docker(ctx, nil, "exec", "--user="+strconv.Itoa(redisUID), r.redis.container, "df", "-B1", "--output=avail", "/data")
	if err != nil {
		return fmt.Errorf("read the free space: %w", err)
	}
	var header string
	var free int64
	if _, err := fmt.Sscan(answer, &header, &free); err != nil {
		return fmt.Errorf("read the free space: %w", err)
	}
	if need += spareBytes; free < need {
		return fmt.Errorf("Redis has not enough free space to write its file anew: %d MB needed, %d MB free", need>>20, free>>20)
	}
	return nil
}

// leftOut says whether Redis left out the end of its file at its last start.
func (r *RedisImage) leftOut(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, redisLook)
	defer cancel()
	since, err := docker(ctx, nil, "inspect", "--type=container", "--format={{.State.StartedAt}}", r.redis.container)
	if err != nil {
		return true
	}
	var log headBuffer
	_ = runDocker(tool{path: dockerBinary, both: true, stdout: &log, args: []string{"logs", "--since=" + strings.TrimSpace(since), r.redis.container}}, ctx)
	// A power cut damages the log as well, and Docker then shows nothing of what came later.
	// Where this start is not in it, Redis writes its file anew to be sure.
	return !bytes.Contains(log.data, []byte("Ready to accept connections")) || bytes.Contains(log.data, []byte("loaded anyway because aof-load-"))
}

// headBuffer keeps the first part of a log.
type headBuffer struct{ data []byte }

func (b *headBuffer) Write(p []byte) (int, error) {
	const keep = 64 << 10
	b.data = append(b.data, p[:min(len(p), keep-len(b.data))]...)
	return len(p), nil
}

// loaded waits until Redis has read its data.
func (r *RedisImage) loaded(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, redisLoadTimeout)
	defer cancel()
	_, err := r.redis.start(ctx, nil)
	return err
}

// whole waits for Redis as well, and says whether it has come back with all it had.
func (r *RedisImage) whole(ctx context.Context, before contents) error {
	if err := r.loaded(ctx); err != nil {
		return err
	}
	now, err := r.redis.contents(ctx)
	if err != nil {
		return err
	}
	return now.lost(before)
}

// conclude ends a change. After an error the image from before comes back. When that does
// not work either, the note stays, and the next look tries it again.
func (r *RedisImage) conclude(ctx context.Context, change imageChange, why error) error {
	if why == nil {
		r.redis.join(ctx, change.Networks)
		// The new one works, and an error would say that the old one runs. A note that
		// stays is taken away by the next look, which also says when it cannot.
		_ = removeRecord(r.note())
		return nil
	}
	why = r.redis.withLog(ctx, why)
	from, to := release.RedisImageVersion(change.From), release.RedisImageVersion(change.To)
	file, _, err := composeFile()
	if err == nil {
		err = r.redis.runImage(ctx, file, change.From)
	}
	if err != nil {
		return redisDown(errors.Join(fmt.Errorf("Redis %s does not work here: %w", to, why), fmt.Errorf("Redis %s does not run again either: %w", from, err)))
	}
	r.redis.join(ctx, change.Networks)
	why = fmt.Errorf("Redis %s does not work here, so %s runs again: %w", to, from, why)
	return errors.Join(why, removeRecord(r.note()))
}

// patch is a newer version of the series that runs here.
type patch struct {
	from, to       string // versions
	present, image string
	compose        []byte
}

// find asks no running Redis, because it may hang. Without a newer version the patch is
// empty.
func (r *RedisImage) find(parent context.Context) (none patch, err error) {
	ctx, cancel := context.WithTimeout(parent, redisLook)
	defer cancel()
	status, _, _, err := r.redis.inspect(ctx)
	if parent.Err() != nil {
		return none, parent.Err()
	}
	if err != nil { // also without a container, and only that is an answer
		if there, lookErr := r.redis.exists(ctx); there || lookErr != nil {
			return none, err
		}
		return none, nil
	}
	if status != "running" {
		return none, redisDown(fmt.Errorf("its container is %s", status))
	}
	answer, err := docker(ctx, nil, "exec", "--user="+strconv.Itoa(redisUID), r.redis.container, "sh", "-euc", aboutRedis, "sh", redisConf)
	if err != nil {
		return none, fmt.Errorf("ask for the version of Redis: %w", err)
	}
	version, settings := readAbout(answer)
	series, _ := release.RedisSeriesFromVersion(version)
	p := patch{from: version, image: imageOf(series)}
	if p.to = release.RedisImageVersion(p.image); !release.NewerRedis(p.to, p.from) {
		return none, nil
	}
	if settings["aclfile"] == "" { // before all else: nobody may make this container again
		return patch{from: p.from, to: p.to}, ErrRedisUsers
	}
	if p.compose, p.present, err = r.redis.compose(ctx); err == nil {
		err = asInstalled(settings)
	}
	if err == nil && release.RedisImageVersion(p.present) != version {
		err = failedf(backupwork.FailedUnsupported, "the image %q has version %s", p.present, version)
	}
	if err == nil && !hasLine(p.compose, "    image: "+p.present) {
		err = failedf(backupwork.FailedUnsupported, "somebody has written another image into %s", redisComposeFile)
	}
	switch {
	case err == nil:
		return p, nil
	case reasonOf(err).code == backupwork.FailedUnsupported:
		return patch{from: p.from, to: p.to}, fmt.Errorf("%w: %w", ErrRedisForeign, err)
	}
	return none, err
}

// imageChange is on the disk from before Redis is stopped until it works again. In between
// there is a moment without any container, and a container that was stopped does not start
// with the server.
type imageChange struct {
	From   string   `json:"from"`
	To     string   `json:"to"`
	Before contents `json:"before"`
	// Networks are those of Docker that Redis was in.
	Networks []string `json:"networks,omitempty"`
}

func (r *RedisImage) note() string { return r.dir + "/redis-image.json" }

// settleAlone is settle for a look, which waits for nobody. A restore makes the container
// again itself. A backup only reads from it, and needs it as well.
func (r *RedisImage) settleAlone(ctx context.Context) (open *imageChange, err error) {
	var change imageChange
	if err := readIfThere(r.note(), &change); err != nil || change.To == "" {
		return nil, err
	}
	unlock, err := lockAs(ctx, r.dir, imageCommand, 0)
	var busy *busyError
	switch {
	case errors.As(err, &busy) && busy.by(backupCommand):
	case errors.As(err, &busy):
		return nil, nil
	case err != nil:
		return nil, err
	default:
		defer unlock()
	}
	return r.settle(ctx)
}

// settle has Redis run again after a change that was cut off. When the new container was
// not made yet, or its Redis ends again and again or has lost something, it takes the
// change back. open is a change to a new one of which nobody knows yet whether it works.
func (r *RedisImage) settle(ctx context.Context) (open *imageChange, err error) {
	var change imageChange
	if err := readIfThere(r.note(), &change); err != nil || change.To == "" {
		return nil, err
	}
	defer func() {
		if err != nil {
			err = redisDown(err)
		}
	}()
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	status, image, err := r.redis.found(ctx)
	if err != nil {
		return nil, fmt.Errorf("look for the container of Redis: %w", err)
	}
	if status == "" {
		image = change.From
	}
	if image != change.From && image != change.To { // somebody has made another one meanwhile
		return nil, removeRecord(r.note())
	}
	works, bad := true, status == "dead" // that is one that Docker could not remove as a whole
	if image == change.To && !bad {
		works, bad = r.try(ctx, change.Before)
	}
	if bad {
		status, image = "", change.From
	} else if !works {
		open = &change
	}
	file, written, err := composeFile()
	if err != nil {
		return nil, err
	}
	if written != image && (written == change.From || written == change.To) {
		if err := writeImage(file, image); err != nil {
			return nil, err
		}
	}
	if bad { // not before the file is right: on a full disk there would be none at all
		if _, err := docker(ctx, nil, "rm", "--force", r.redis.container); err != nil {
			// It is also an error when the job that was killed has told Docker so already.
			if there, lookErr := r.redis.exists(ctx); there || lookErr != nil {
				return nil, fmt.Errorf("remove the container of Redis: %w", err)
			}
		}
	}
	settled := true
	if status == "running" && image == change.From {
		status, settled = r.afterStop(ctx)
	}
	if err := r.redis.makeAgain(ctx); err != nil {
		return nil, err
	}
	if status == "exited" || status == "created" {
		if _, err := docker(ctx, nil, "start", r.redis.container); err != nil {
			return nil, fmt.Errorf("start Redis: %w", err)
		}
	}
	r.redis.join(ctx, change.Networks)
	if open == nil && settled {
		err = removeRecord(r.note())
	}
	return open, err
}

// afterStop waits for a stop that a job was cut off in, and returns the status after it. Docker
// goes on with such a stop, and nobody would start Redis again. A Redis that does not end in that
// time and does not answer either is not settled: the note stays, and the next look asks again.
func (r *RedisImage) afterStop(ctx context.Context) (status string, settled bool) {
	ctx, cancel := context.WithTimeout(ctx, redisLook)
	defer cancel()
	for {
		select {
		case <-ctx.Done():
			return "running", false
		case <-time.After(redisHeeds):
		}
		status, _, err := r.redis.found(ctx)
		if err == nil && status != "running" {
			return status, true
		}
		if r.signIn() != nil {
			return "running", true
		}
		if _, err := r.redis.info(ctx, "server"); err == nil || errors.Is(err, errSignIn) { // one that ends does not answer
			return "running", true
		}
	}
}

// try starts Redis and says whether it has come back whole, or never will. One that ends
// again and again is started by Docker only once a minute after some time.
func (r *RedisImage) try(ctx context.Context, before contents) (works, bad bool) {
	err := r.signIn()
	if err == nil {
		ctx, cancel := context.WithTimeout(ctx, redisLook)
		defer cancel()
		err = r.whole(ctx, before)
	}
	if err == nil {
		return true, false
	}
	if status, _, err := r.redis.found(ctx); err == nil {
		switch status {
		case "restarting", "created", "exited", // Docker cannot start the last two at all
			"", "dead": // it went only now
			return false, true
		}
	}
	return false, errors.Is(err, errUnreadable) || errors.Is(err, errLost)
}

// signIn reads how the console signs in to Redis. Without that nobody can ask it, and that
// would look like a Redis that does not answer.
func (r *RedisImage) signIn() error {
	const address, plaintext = "REDGRES_REDIS_ADMIN_URL_FILE", "REDGRES_REDIS_ALLOW_PLAINTEXT"
	values, err := config.InstalledValues(redisSettings, address, plaintext)
	if err != nil {
		return fmt.Errorf("read the settings of the console: %w", err)
	}
	r.redis.cfg.RedisAdminURLFile = values[address]
	r.redis.cfg.RedisAllowPlaintext = slices.Contains([]string{"1", "true", "yes", "on"}, strings.ToLower(values[plaintext]))
	_, err = r.redis.cfg.RedisAdminURL()
	return err
}

func (r *RedisImage) lock(ctx context.Context) (unlock func(), err error) {
	for deadline := time.Now().Add(r.patience); ; {
		unlock, err := lockAs(ctx, r.dir, imageCommand, 0)
		var busy *busyError
		if !errors.As(err, &busy) {
			return unlock, err
		}
		if busy.by(restoreCommand) || time.Now().After(deadline) {
			return nil, fmt.Errorf("%w: %w", ErrRedisBusy, busy)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(lockPoll):
		}
	}
}

// contents is what Redis has to come back with.
type contents struct {
	Keys      int64    `json:"keys"`
	Functions int64    `json:"functions"`
	Users     []string `json:"users"`
	// gone is how many keys can have gone since the start without being lost: they ran
	// out, or went with a write of the applications, which are back at once.
	gone int64
}

// hold keeps the applications from writing until Redis is stopped, and counts what it has.
func (r *redisRestorer) hold(ctx context.Context) (contents, error) {
	answer, err := r.ask(ctx, fmt.Sprintf("CLIENT PAUSE %d WRITE", redisPause.Milliseconds()))
	if err != nil || answer != "OK" {
		return contents{}, errors.Join(failedf(backupwork.FailedRedis, "Redis does not hold the writes back"), err)
	}
	now, err := r.contents(ctx)
	if err != nil {
		r.letGo(ctx)
	}
	return now, err
}

func (r *redisRestorer) letGo(ctx context.Context) { _, _ = r.ask(ctx, "CLIENT UNPAUSE") }

func (r *redisRestorer) contents(ctx context.Context) (c contents, err error) {
	if c.Keys, err = r.countKeys(ctx); err != nil {
		return c, err
	}
	users, err := r.ask(ctx, "ACL USERS")
	if err != nil {
		return c, err
	}
	c.Users = strings.Fields(users)
	writes, err := r.ask(ctx, "ACL CAT write")
	if err != nil {
		return c, err
	}
	// After the keys, so that it has every write that can have taken one of them.
	info, err := r.info(ctx, "stats memory commandstats")
	if err != nil {
		return c, err
	}
	number := func(text string) int64 { n, _ := strconv.ParseInt(text, 10, 64); return n }
	if c.Functions, err = strconv.ParseInt(info["number_of_functions"], 10, 64); err != nil {
		return c, failedf(backupwork.FailedRedis, "count the functions of Redis: %w", err)
	}
	c.gone = number(info["expired_keys"]) + number(info["expired_subkeys"]) + number(info["evicted_keys"])
	for command := range strings.FieldsSeq(writes) {
		calls, _, _ := strings.Cut(strings.TrimPrefix(info["cmdstat_"+command], "calls="), ",")
		c.gone += number(calls)
	}
	return c, nil
}

var errLost = errors.New("Redis has not come back with all it had")

// lost compares with before. One command that deletes many keys in the first moment looks
// like a loss. Then the version from before comes back, and nothing is lost by that.
func (c contents) lost(before contents) error {
	for _, user := range before.Users {
		if !slices.Contains(c.Users, user) {
			return failedf(backupwork.FailedRedis, "%w: the user %q is missing", errLost, user)
		}
	}
	if c.Functions < before.Functions {
		return failedf(backupwork.FailedRedis, "%w: %d functions instead of %d", errLost, c.Functions, before.Functions)
	}
	if before.Keys-c.Keys > c.gone {
		return failedf(backupwork.FailedRedis, "%w: %d keys instead of %d", errLost, c.Keys, before.Keys)
	}
	return nil
}
