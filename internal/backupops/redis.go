package backupops

import (
	"archive/tar"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
	"github.com/SSujitX/redgres/internal/backupwork"
	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

const (
	dockerBinary = "/usr/bin/docker"
	// Container names of the full-stack layout and of the disposable copy.
	redisContainer     = "redgres-redis"
	throwawayContainer = "redgres-restore-test"
	// throwawayUser exists only in the disposable copy, which has no network.
	throwawayUser = "redgres-restore-test"
	redisUID      = 999

	dockerTimeout    = 2 * time.Minute
	redisSaveTimeout = 30 * time.Minute
	redisLoadTimeout = time.Hour
)

// errNoMemory says that a second copy of Redis does not fit into the memory now.
var errNoMemory = errors.New("not enough free memory")

type redisSource struct {
	cfg      config.Config
	image    string
	version  string
	memory   int64 // bytes in use before the save
	snapshot redisadmin.Snapshot
}

func (r *redisSource) saveLimit() time.Duration { return growing(redisSaveTimeout, r.memory) }
func (r *redisSource) loadLimit() time.Duration { return growing(redisLoadTimeout, r.memory) }

func (r *redisSource) part() string { return backup.PartRedis }

func (r *redisSource) prepare(ctx context.Context) (space, error) {
	ctx, cancel := context.WithTimeout(ctx, dockerTimeout)
	defer cancel()
	if _, err := os.Stat(dockerBinary); err != nil {
		return space{}, failuref(backup.FailureRedisUnavailable, "Docker is not installed on this host; %s", scopeNote)
	}
	answer, err := docker(ctx, nil, "inspect", "--type=container", "--format={{.State.Running}} {{.Image}}", redisContainer)
	if err != nil {
		if ctx.Err() != nil {
			return space{}, ctx.Err()
		}
		return space{}, failuref(backup.FailureRedisUnavailable, "the %s container was not found; %s", redisContainer, scopeNote)
	}
	running, image, _ := strings.Cut(strings.TrimSpace(answer), " ")
	if running != "true" || image == "" {
		return space{}, failuref(backup.FailureRedisUnavailable, "the %s container is not running", redisContainer)
	}
	r.image = image
	client, err := redisadmin.OpenBackup(ctx, r.cfg)
	if err != nil {
		if errors.Is(err, redisadmin.ErrNotConfigured) {
			return space{}, failuref(backup.FailureRedisUnavailable, "Redis is not configured on this host; %s", scopeNote)
		}
		return space{}, failuref(backup.FailureRedisUnavailable, "connect to Redis: %w", err)
	}
	defer client.Close()
	used, err := client.UsedMemory(ctx)
	if err != nil {
		return space{}, failuref(backup.FailureRedisUnavailable, "read Redis memory use: %w", err)
	}
	if r.version, err = client.Version(ctx); err != nil {
		return space{}, failuref(backup.FailureRedisUnavailable, "read the version of Redis: %w", err)
	}
	r.memory = used
	return space{set: used, scratch: used}, nil
}

func (r *redisSource) capture(ctx context.Context, set *backupSet, _ string) error {
	set.progress.at(backupwork.StepRedis, 0, 0)
	ctx, cancel := context.WithTimeout(ctx, r.saveLimit())
	defer cancel()
	client, err := redisadmin.OpenBackup(ctx, r.cfg)
	if err != nil {
		return failuref(backup.FailureRedisUnavailable, "connect to Redis: %w", err)
	}
	defer client.Close()
	if r.snapshot, err = client.Save(ctx); err != nil {
		return failuref(backup.FailureRedisBackup, "save Redis: %w", err)
	}
	_, err = set.add(ctx, backup.ArtifactKindRedisRDB, "rdb", "redis.rdb", func(ctx context.Context, file *os.File) error {
		return r.copyRDB(ctx, file)
	})
	if err != nil {
		return failuref(backup.FailureRedisBackup, "copy the Redis dump: %w", err)
	}
	_, err = set.add(ctx, backup.ArtifactKindRedisACL, "acl", "redis-users.acl", func(_ context.Context, file *os.File) error {
		_, err := file.WriteString(strings.Join(r.snapshot.ACL, "\n") + "\n")
		return err
	})
	if err != nil {
		return failuref(backup.FailureRedisBackup, "write the Redis ACL: %w", err)
	}
	return nil
}

// copyRDB reads the dump through Docker. The bind-mounted host path sits below
// a directory the application user can rename, so root must not walk it.
func (r *redisSource) copyRDB(ctx context.Context, file *os.File) error {
	reader, writer := io.Pipe()
	go func() {
		writer.CloseWithError(dockerTool(nil, writer, "cp", redisContainer+":"+r.snapshot.Path, "-").run(ctx))
	}()
	defer reader.Close()
	archive := tar.NewReader(reader)
	header, err := archive.Next()
	if err != nil {
		return err
	}
	if header.Typeflag != tar.TypeReg {
		return errors.New("the dump is not a regular file")
	}
	if olderThanSave(header.ModTime, r.snapshot.SavedAt) {
		return fmt.Errorf("the dump in %s is older than the save, so it is not the configured server's data directory", redisContainer)
	}
	if _, err := io.Copy(file, archive); err != nil {
		return err
	}
	_, err = io.Copy(io.Discard, reader)
	return err
}

// olderThanSave tells a dump of another server from the one that was just saved. Linux gives a
// file the time of its last tick, which lies up to 10 ms behind the clock that Redis reads, and
// the archive has whole seconds only: a save in the first moment of a second seems to be from
// the second before.
func olderThanSave(file, savedAt time.Time) bool {
	return file.Before(savedAt.Add(-time.Second).Truncate(time.Second))
}

func (r *redisSource) restoreTest(ctx context.Context, set *backupSet, _ string, guarded guard) error {
	return guarded(ctx, r.memory, func(ctx context.Context) error { return r.testCopy(ctx, set) })
}

func (r *redisSource) testCopy(ctx context.Context, set *backupSet) (err error) {
	free, err := availableMemory()
	if err != nil {
		return err
	}
	if free < r.memory {
		return fmt.Errorf("%w to load a second copy of Redis: %d MiB needed, %d MiB available", errNoMemory, r.memory>>20, free>>20)
	}
	ctx, cancel := context.WithTimeout(ctx, r.loadLimit())
	defer cancel()
	remove := func() error {
		// Cleanup must also run after cancellation.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), dockerTimeout)
		defer cancel()
		_, err := docker(ctx, nil, "rm", "--force", "--volumes", throwawayContainer)
		return err
	}
	_ = remove() // left by a run cut off by a crash
	if _, err := docker(ctx, nil, "create", "--name="+throwawayContainer, "--network=none", "--pull=never",
		"--cap-drop=ALL", "--security-opt=no-new-privileges", "--pids-limit=128", "--restart=no",
		"--oom-score-adj=1000", // when memory runs out, this copy goes first, not the real Redis
		"--user="+strconv.Itoa(redisUID), r.image,
		"redis-server", "--port", "0", "--unixsocket", "/data/redis.sock", "--dir", "/data", "--dbfilename", "dump.rdb",
		"--appendonly", "no", "--save", "", "--aclfile", "/data/users.acl"); err != nil {
		return fmt.Errorf("create the throwaway Redis: %w", err)
	}
	defer func() { err = errors.Join(err, remove()) }()
	if err := r.fillThrowaway(ctx, set); err != nil {
		return fmt.Errorf("copy the dump into the throwaway Redis: %w", err)
	}
	if _, err := docker(ctx, nil, "start", throwawayContainer); err != nil {
		return fmt.Errorf("start the throwaway Redis: %w", err)
	}
	state, err := waitLoaded(ctx)
	if err != nil {
		return err
	}
	// Keys that expired since the save are dropped on load but were in the dump.
	loaded, err1 := strconv.ParseInt(state["rdb_last_load_keys_loaded"], 10, 64)
	expired, err2 := strconv.ParseInt(state["rdb_last_load_keys_expired"], 10, 64)
	if err1 != nil || err2 != nil {
		return errors.New("the throwaway Redis did not report its key count")
	}
	if keys := loaded + expired; keys < r.snapshot.MinKeys || keys > r.snapshot.MaxKeys {
		return fmt.Errorf("Redis restored %d keys, expected %d to %d", keys, r.snapshot.MinKeys, r.snapshot.MaxKeys)
	}
	answer, err := throwawayCLI(ctx, "ACL", "USERS")
	if err != nil {
		return err
	}
	var want []string
	for _, rule := range r.snapshot.ACL {
		if fields := strings.Fields(rule); len(fields) > 1 {
			want = append(want, fields[1])
		}
	}
	got := slices.DeleteFunc(strings.Fields(answer), func(name string) bool { return name == throwawayUser })
	slices.Sort(want)
	slices.Sort(got)
	if len(want) == 0 || !slices.Equal(want, got) {
		return fmt.Errorf("Redis restored %d ACL users, expected %d", len(got), len(want))
	}
	return nil
}

func (r *redisSource) fillThrowaway(ctx context.Context, set *backupSet) error {
	var files []*os.File
	for _, kind := range []string{backup.ArtifactKindRedisRDB, backup.ArtifactKindRedisACL} {
		artifacts := set.artifacts(kind)
		if len(artifacts) != 1 {
			return errors.New("Redis artifacts are missing from the set")
		}
		file, err := set.open(ctx, artifacts[0])
		if err != nil {
			return err
		}
		defer file.Close()
		files = append(files, file)
	}
	acl, err := io.ReadAll(files[1])
	if err != nil {
		return err
	}
	acl = append(acl, "user "+throwawayUser+" on nopass ~* &* +@all\n"...)
	info, err := files[0].Stat()
	if err != nil {
		return err
	}
	reader, writer := io.Pipe()
	go func() {
		archive := tar.NewWriter(writer)
		header := tar.Header{Typeflag: tar.TypeReg, Mode: 0o600, Uid: redisUID, Gid: redisUID}
		rdb, users := header, header
		rdb.Name, rdb.Size = "dump.rdb", info.Size()
		users.Name, users.Size = "users.acl", int64(len(acl))
		err := archive.WriteHeader(&rdb)
		if err == nil {
			_, err = io.Copy(archive, files[0])
		}
		if err == nil {
			err = archive.WriteHeader(&users)
		}
		if err == nil {
			_, err = archive.Write(acl)
		}
		writer.CloseWithError(errors.Join(err, archive.Close()))
	}()
	defer reader.Close()
	_, err = docker(ctx, reader, "cp", "-", throwawayContainer+":/data")
	return err
}

func waitLoaded(ctx context.Context) (map[string]string, error) {
	for {
		running, err := docker(ctx, nil, "inspect", "--type=container", "--format={{.State.Running}}", throwawayContainer)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(running) != "true" {
			return nil, errors.New("the throwaway Redis could not load the dump or the ACL")
		}
		if answer, err := throwawayCLI(ctx, "INFO", "persistence"); err == nil {
			state := map[string]string{}
			for _, line := range strings.Split(answer, "\n") {
				if key, value, ok := strings.Cut(strings.TrimSpace(line), ":"); ok {
					state[key] = value
				}
			}
			if state["loading"] == "0" {
				return state, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func throwawayCLI(ctx context.Context, args ...string) (string, error) {
	return docker(ctx, nil, append([]string{"exec", throwawayContainer, "redis-cli", "-e", "-s", "/data/redis.sock",
		"--user", throwawayUser, "--pass", "none", "--no-auth-warning"}, args...)...)
}

func dockerTool(stdin io.Reader, stdout io.Writer, args ...string) tool {
	return tool{path: dockerBinary, args: args, stdin: stdin, stdout: stdout}
}

// runDocker is another function in tests.
var runDocker = tool.run

func docker(ctx context.Context, stdin io.Reader, args ...string) (string, error) {
	var out bytes.Buffer
	err := runDocker(dockerTool(stdin, &out, args...), ctx)
	return out.String(), err
}
