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

// aclLinesAtOnce bounds how much Redis answers in one go.
const aclLinesAtOnce = 100

func (c goRedisClient) ACLUsernames(ctx context.Context) ([]string, error) {
	if c.inner == nil {
		return nil, ErrUnavailable
	}
	names, err := c.inner.Do(ctx, "ACL", "USERS").StringSlice()
	if err == nil || !lacksRight(err) {
		return names, err
	}
	// An administrator that somebody made by hand may have ACL LIST only.
	lines, err := c.ACLList(ctx)
	if err != nil {
		return nil, err
	}
	names = make([]string, 0, len(lines))
	for _, line := range lines {
		if name, _, ok := cutACLLine(line); ok {
			names = append(names, name)
		}
	}
	return names, nil
}

func (c goRedisClient) ACLUserLines(ctx context.Context, usernames ...string) ([]string, error) {
	if c.inner == nil {
		return nil, ErrUnavailable
	}
	out := make([]string, 0, len(usernames))
	for some := range slices.Chunk(usernames, aclLinesAtOnce) {
		pipe := c.inner.Pipeline()
		answers := make([]*redis.Cmd, 0, len(some))
		for _, username := range some {
			answers = append(answers, pipe.Do(ctx, "ACL", "GETUSER", username))
		}
		_, _ = pipe.Exec(ctx) // each answer has its own error
		for i, answer := range answers {
			user, err := answer.Result()
			switch {
			case err == nil:
				out = append(out, aclLine(some[i], user))
			case errors.Is(err, redis.Nil):
			case lacksRight(err):
				lines, err := c.ACLList(ctx)
				return linesOf(lines, usernames), err
			default:
				return nil, err
			}
		}
	}
	return out, nil
}

func lacksRight(err error) bool { return strings.HasPrefix(err.Error(), "NOPERM") }

// linesOf picks the lines of these users from those of ACL LIST.
func linesOf(lines, usernames []string) []string {
	of := make(map[string]string, len(usernames))
	for _, username := range usernames {
		of[username] = ""
	}
	for _, line := range lines {
		if name, _, ok := cutACLLine(line); ok {
			if _, wanted := of[name]; wanted {
				of[name] = line
			}
		}
	}
	out := make([]string, 0, len(usernames))
	for _, username := range usernames {
		if of[username] != "" {
			out = append(out, of[username])
		}
	}
	return out
}

// aclLine writes an answer of ACL GETUSER the way ACL LIST writes this user, so that one
// parser reads both.
func aclLine(username string, answer any) string {
	fields := replyFields(answer)
	line := []string{"user", username}
	for _, flag := range replyTexts(fields["flags"]) {
		line = append(line, flag)
	}
	for _, hash := range replyTexts(fields["passwords"]) {
		line = append(line, "#"+hash)
	}
	line = append(line, aclGrants(fields))
	selectors, _ := fields["selectors"].([]any)
	for _, selector := range selectors {
		line = append(line, "("+aclGrants(replyFields(selector))+")")
	}
	return strings.Join(line, " ")
}

func aclGrants(fields map[string]any) string {
	keys, _ := fields["keys"].(string)
	channels, _ := fields["channels"].(string)
	commands, _ := fields["commands"].(string)
	if channels != "&*" {
		channels = strings.TrimSuffix("resetchannels "+channels, " ")
	}
	return strings.TrimPrefix(keys+" "+channels+" "+commands, " ")
}

func replyTexts(list any) []string {
	out := []string{}
	items, _ := list.([]any)
	for _, item := range items {
		if text, ok := item.(string); ok {
			out = append(out, text)
		}
	}
	return out
}

func (c goRedisClient) ACLSetUser(ctx context.Context, username string, rules ...string) error {
	if c.inner == nil {
		return ErrUnavailable
	}
	return orLost(c.inner.ACLSetUser(ctx, username, rules...).Err())
}

// orLost tells an answer that was lost from a refusal: Redis may have done it then.
func orLost(err error) error {
	var refused redis.Error
	if err == nil || errors.As(err, &refused) {
		return err
	}
	return fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
}

func (c goRedisClient) ACLDelUser(ctx context.Context, username string) (int64, error) {
	if c.inner == nil {
		return 0, ErrUnavailable
	}
	n, err := c.inner.ACLDelUser(ctx, username).Result()
	return n, orLost(err)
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

// replyFields takes an answer as a map, as RESP3 has it, and as names and values in turn.
func replyFields(raw any) map[string]any {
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
	return fields
}

func aclLogEntry(raw any) ACLLogEntry {
	fields := replyFields(raw)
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

// Open refuses settings that cannot work, and asks Redis nothing: the console has to start
// also while Redis does not answer. Every connection checks which Redis it has reached.
func Open(cfg config.Config) (*Service, func(), error) {
	noop := func() {}
	if !cfg.RedisConfigured() {
		if cfg.Production() {
			return nil, noop, errors.New("REDGRES_REDIS_ADMIN_URL_FILE: production requires a complete administrative URL file")
		}
		return nil, noop, nil
	}
	opts, err := adminOptions(cfg, maxReplyBytes)
	if err != nil {
		return nil, noop, err
	}
	client := redis.NewClient(opts)
	return &Service{client: goRedisClient{inner: client}, adminUser: opts.Username}, func() { _ = client.Close() }, nil
}

func adminOptions(cfg config.Config, mostBytes int) (*redis.Options, error) {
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
	opts.ReadTimeout = EverybodyTimeout // Every question brings its own limit, too.
	opts.OnConnect = func(ctx context.Context, conn *redis.Conn) error {
		info, err := conn.Info(ctx, "server").Result()
		if err != nil {
			return err
		}
		if err := checkServerSeries(info, cfg.RedisExpectedSeries); err != nil {
			// The client passes on only what is inside of the error.
			return fmt.Errorf("version of Redis: %w", err)
		}
		return nil
	}
	onlyRedis(opts)
	boundReplies(opts, mostBytes)
	return opts, nil
}

// checkServerSeries refuses a Redis that nobody tested Redgres with, and one that is not
// the one that the settings expect. Its series is no secret, so the message may name it.
func checkServerSeries(info, expected string) error {
	series, err := release.RedisSeriesFromVersion(parseInfo(info)["redis_version"])
	message := ""
	switch {
	case err != nil:
		message = "Redis does not say which version it is, so Redgres does not use it."
	case !release.SupportedRedisSeries(series):
		message = "Redis " + series + " runs, and this version of Redgres does not work with it."
	case expected != "" && expected != series:
		message = "Redis " + series + " runs, but the settings of Redgres expect " + expected + " (REDGRES_REDIS_EXPECTED_SERIES)."
	default:
		return nil
	}
	return Unavailable{Reason: ReasonWrongVersion, Message: message}
}
