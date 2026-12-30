package redisadmin

import (
	"context"
	"errors"
	"net"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/redis/go-redis/v9"
)

// ErrBackupPermission names the commands a custom administrator is missing.
var ErrBackupPermission = errors.New("Redis administrator needs BGSAVE, LASTSAVE, TIME, INFO, CONFIG GET and ACL LIST")

const backupPoll = 500 * time.Millisecond

// BackupClient is the narrow persistence client used by the backup command.
type BackupClient struct{ inner *redis.Client }

// Snapshot describes one completed BGSAVE.
type Snapshot struct {
	// Path is the RDB path as the Redis server sees it.
	Path string
	// SavedAt is the server time just before the save started.
	SavedAt time.Time
	// MinKeys and MaxKeys are the key counts right before and after the fork.
	MinKeys, MaxKeys int64
	// ACL is the live ACL in users.acl format, one user per entry. It comes from
	// ACL LIST because a server without an aclfile holds users only in memory.
	ACL []string
}

// OpenBackup connects to the configured server, which must be on this host.
func OpenBackup(ctx context.Context, cfg config.Config) (*BackupClient, error) {
	if !cfg.RedisConfigured() {
		return nil, ErrNotConfigured
	}
	opts, err := adminOptions(cfg, maxUsersBytes)
	if err != nil {
		return nil, err
	}
	host, _, _ := net.SplitHostPort(opts.Addr)
	if ip := net.ParseIP(host); host != "localhost" && (ip == nil || !ip.IsLoopback()) {
		return nil, ErrNotConfigured
	}
	client := &BackupClient{inner: redis.NewClient(opts)}
	// The first question opens the connection, which checks what it has reached.
	if _, err := client.info(ctx, "server"); err != nil {
		client.Close()
		return nil, err
	}
	return client, nil
}

func (c *BackupClient) Close() { _ = c.inner.Close() }

// UsedMemory bounds the size of the dump.
func (c *BackupClient) UsedMemory(ctx context.Context) (int64, error) {
	info, err := c.info(ctx, "memory")
	if err != nil {
		return 0, err
	}
	return strconv.ParseInt(parseInfo(info)["used_memory"], 10, 64)
}

// Version is what the server calls itself, such as 8.2.9.
func (c *BackupClient) Version(ctx context.Context) (string, error) {
	info, err := c.info(ctx, "server")
	if err != nil {
		return "", err
	}
	return parseInfo(info)["redis_version"], nil
}

// Save runs BGSAVE and returns only after the server proves it: LASTSAVE moved
// and the last background save reported ok.
func (c *BackupClient) Save(ctx context.Context) (Snapshot, error) {
	var snapshot Snapshot
	settings, err := c.inner.ConfigGet(ctx, "dir").Result()
	if err != nil {
		return Snapshot{}, backupError(ctx, err)
	}
	dir := settings["dir"]
	if settings, err = c.inner.ConfigGet(ctx, "dbfilename").Result(); err != nil {
		return Snapshot{}, backupError(ctx, err)
	}
	if !path.IsAbs(dir) || settings["dbfilename"] == "" {
		return Snapshot{}, errors.New("Redis does not report where it saves")
	}
	snapshot.Path = path.Join(dir, settings["dbfilename"])

	before, err := c.startSave(ctx, &snapshot)
	if err != nil {
		return Snapshot{}, err
	}
	for {
		if err := sleep(ctx, backupPoll); err != nil {
			return Snapshot{}, err
		}
		info, err := c.info(ctx, "persistence")
		if err != nil {
			return Snapshot{}, err
		}
		state := parseInfo(info)
		if state["rdb_bgsave_in_progress"] != "0" {
			continue
		}
		last, err := c.inner.LastSave(ctx).Result()
		if err != nil {
			return Snapshot{}, backupError(ctx, err)
		}
		if state["rdb_last_bgsave_status"] != "ok" || last == before {
			return Snapshot{}, errors.New("Redis background save failed")
		}
		break
	}
	if snapshot.ACL, err = c.inner.ACLList(ctx).Result(); err != nil {
		return Snapshot{}, backupError(ctx, err)
	}
	return snapshot, nil
}

// startSave begins a BGSAVE, waiting out a save or AOF rewrite already running,
// and returns the previous LASTSAVE.
func (c *BackupClient) startSave(ctx context.Context, snapshot *Snapshot) (int64, error) {
	for {
		now, err := c.inner.Time(ctx).Result()
		if err != nil {
			return 0, backupError(ctx, err)
		}
		before, err := c.inner.LastSave(ctx).Result()
		if err != nil {
			return 0, backupError(ctx, err)
		}
		// LASTSAVE counts whole seconds; saving twice in one would hide the
		// second. It can lie ahead of now when the clock was set back.
		if now.Unix() != before {
			// One pipeline, so the counts surround the fork without a gap.
			pipe := c.inner.Pipeline()
			first := pipe.Info(ctx, "keyspace")
			save := pipe.BgSave(ctx)
			second := pipe.Info(ctx, "keyspace")
			_, _ = pipe.Exec(ctx)
			if save.Err() == nil && strings.HasPrefix(save.Val(), "Background saving started") {
				a, b := totalKeys(first.Val()), totalKeys(second.Val())
				if first.Err() != nil || second.Err() != nil {
					return 0, ErrUnavailable
				}
				snapshot.SavedAt, snapshot.MinKeys, snapshot.MaxKeys = now, min(a, b), max(a, b)
				return before, nil
			}
			if err := save.Err(); err != nil && !strings.Contains(err.Error(), "in progress") &&
				!strings.Contains(err.Error(), "BGSAVE") {
				return 0, backupError(ctx, err)
			}
		}
		if err := sleep(ctx, backupPoll); err != nil {
			return 0, err
		}
	}
}

func totalKeys(info string) (total int64) {
	for key, value := range parseInfo(info) {
		if !strings.HasPrefix(key, "db") {
			continue
		}
		count, _, _ := strings.Cut(strings.TrimPrefix(value, "keys="), ",")
		n, _ := strconv.ParseInt(count, 10, 64)
		total += n
	}
	return total
}

func (c *BackupClient) info(ctx context.Context, section string) (string, error) {
	info, err := c.inner.Info(ctx, section).Result()
	if err != nil {
		return "", backupError(ctx, err)
	}
	return info, nil
}

// backupError drops the server's text, which can quote configuration.
func backupError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if strings.HasPrefix(err.Error(), "NOPERM") {
		return ErrBackupPermission
	}
	return classifyRedisError(err)
}

func sleep(ctx context.Context, d time.Duration) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(d):
		return nil
	}
}
