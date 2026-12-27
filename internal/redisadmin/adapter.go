package redisadmin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/config"
	"github.com/SSujitX/redgres/internal/release"
	"github.com/redis/go-redis/v9"
)

type discardLog struct{}

func (discardLog) Printf(context.Context, string, ...any) {}

func init() {
	// Discard library logs globally. Calling SetLogger from Open races with
	// leftover pool dials from a previous client (go-redis logger is process-wide).
	redis.SetLogger(discardLog{})
}

const redisInfoTimeout = 2 * time.Second

type goRedisClient struct {
	inner *redis.Client
}

func (c goRedisClient) Ping(ctx context.Context) error {
	if c.inner == nil {
		return ErrUnavailable
	}
	return c.inner.Ping(ctx).Err()
}

func (c goRedisClient) Info(ctx context.Context) (string, error) {
	if c.inner == nil {
		return "", ErrUnavailable
	}
	return c.inner.Info(ctx, "server", "clients", "memory", "stats", "persistence").Result()
}

func (c goRedisClient) DBSize(ctx context.Context) (int64, error) {
	if c.inner == nil {
		return 0, ErrUnavailable
	}
	return c.inner.DBSize(ctx).Result()
}

func (c goRedisClient) ACLList(ctx context.Context) ([]string, error) {
	if c.inner == nil {
		return nil, ErrUnavailable
	}
	return c.inner.ACLList(ctx).Result()
}

func (c goRedisClient) ACLSetUser(ctx context.Context, username string, rules ...string) error {
	if c.inner == nil {
		return ErrUnavailable
	}
	return c.inner.ACLSetUser(ctx, username, rules...).Err()
}

func (c goRedisClient) ACLDelUser(ctx context.Context, username string) (int64, error) {
	if c.inner == nil {
		return 0, ErrUnavailable
	}
	return c.inner.ACLDelUser(ctx, username).Result()
}

func (c goRedisClient) ACLSave(ctx context.Context) error {
	if c.inner == nil {
		return ErrUnavailable
	}
	return c.inner.Do(ctx, "ACL", "SAVE").Err()
}

func (c goRedisClient) ACLFile(ctx context.Context) (string, error) {
	if c.inner == nil {
		return "", ErrUnavailable
	}
	values, err := c.inner.ConfigGet(ctx, "aclfile").Result()
	if err != nil {
		return "", err
	}
	path, ok := values["aclfile"]
	if !ok {
		return "", ErrUnavailable
	}
	return path, nil
}

// KillUser also ends connections of the user that wait for a message or a job.
func (c goRedisClient) KillUser(ctx context.Context, username string) (int64, error) {
	if c.inner == nil {
		return 0, ErrUnavailable
	}
	return c.inner.ClientKillByFilter(ctx, "USER", username).Result()
}

// aclLogLength is how many entries Redis keeps, unless somebody has changed that.
const aclLogLength = 128

// ACLLog reads the entries itself: the client library refuses an entry with a field that it
// does not know, and new series of Redis bring new ones.
func (c goRedisClient) ACLLog(ctx context.Context) ([]ACLLogEntry, error) {
	if c.inner == nil {
		return nil, ErrUnavailable
	}
	entries, err := c.inner.Do(ctx, "ACL", "LOG", aclLogLength).Slice()
	if err != nil {
		return nil, err
	}
	out := make([]ACLLogEntry, 0, len(entries))
	for _, entry := range entries {
		out = append(out, aclLogEntry(entry))
	}
	return out, nil
}

// aclLogEntry takes the entry as a map, as RESP3 has it, and as names and values in turn.
func aclLogEntry(raw any) ACLLogEntry {
	fields := map[string]any{}
	switch entry := raw.(type) {
	case map[any]any:
		for name, value := range entry {
			if name, ok := name.(string); ok {
				fields[name] = value
			}
		}
	case []any:
		for pair := range slices.Chunk(entry, 2) {
			if name, ok := pair[0].(string); ok && len(pair) == 2 {
				fields[name] = pair[1]
			}
		}
	}
	text := func(name string) string { value, _ := fields[name].(string); return value }
	number := func(name string) int64 { value, _ := fields[name].(int64); return value }
	out := ACLLogEntry{
		Count: number("count"), Reason: text("reason"), InScript: text("context") == "lua",
		Object: text("object"), Username: text("username"),
		First: time.UnixMilli(number("timestamp-created")).UTC(), Last: time.UnixMilli(number("timestamp-last-updated")).UTC(),
	}
	// The name that a program gave its connection stands in the same text and has no blanks.
	for field := range strings.FieldsSeq(text("client-info")) {
		if command, ok := strings.CutPrefix(field, "cmd="); ok {
			out.Command = command
		}
	}
	return out
}

func Open(ctx context.Context, cfg config.Config) (*Service, func(), error) {
	noop := func() {}
	if !cfg.RedisConfigured() {
		if cfg.Production() {
			return nil, noop, errors.New("REDGRES_REDIS_ADMIN_URL_FILE: production requires a complete administrative URL file")
		}
		return nil, noop, nil
	}
	opts, err := adminOptions(cfg)
	if err != nil {
		return nil, noop, err
	}
	adminUser := opts.Username
	client := redis.NewClient(opts)
	closer := func() { _ = client.Close() }
	probeCtx, cancel := context.WithTimeout(ctx, redisInfoTimeout)
	defer cancel()
	info, err := client.Info(probeCtx, "server").Result()
	if err != nil {
		closer()
		return nil, noop, ErrUnavailable
	}
	if err := checkServerSeries(info, cfg.RedisExpectedSeries); err != nil {
		closer()
		return nil, noop, err
	}
	return &Service{client: goRedisClient{inner: client}, adminUser: adminUser}, closer, nil
}

func adminOptions(cfg config.Config) (*redis.Options, error) {
	adminURL, err := cfg.RedisAdminURL()
	if err != nil {
		return nil, err
	}
	opts, err := redis.ParseURL(adminURL)
	if err != nil || (opts.TLSConfig != nil && opts.TLSConfig.InsecureSkipVerify) {
		return nil, errors.New("REDGRES_REDIS_ADMIN_URL_FILE: invalid value")
	}
	opts.MaxRetries = 1
	opts.ContextTimeoutEnabled = true
	boundReplies(opts)
	return opts, nil
}

func checkServerSeries(info, expected string) error {
	version := parseInfo(info)["redis_version"]
	series, err := release.RedisSeriesFromVersion(version)
	if err != nil || !release.SupportedRedisSeries(series) {
		return ErrUnavailable
	}
	if expected != "" && (expected != series || !release.SupportedRedisSeries(expected)) {
		return fmt.Errorf("%w: REDGRES_REDIS_EXPECTED_SERIES", ErrUnavailable)
	}
	return nil
}
