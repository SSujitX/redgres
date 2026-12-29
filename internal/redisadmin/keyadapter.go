package redisadmin

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/redis/go-redis/v9"
)

func (c goRedisClient) ScanKeys(ctx context.Context, cursor uint64, pattern, keyType string, count int64) ([]string, uint64, error) {
	if c.inner == nil {
		return nil, 0, ErrUnavailable
	}
	if keyType != "" {
		return c.inner.ScanType(ctx, cursor, pattern, count, keyType).Result()
	}
	return c.inner.Scan(ctx, cursor, pattern, count).Result()
}

func (c goRedisClient) DescribeKeys(ctx context.Context, names []string, headBytes int64) ([]KeyFacts, error) {
	if c.inner == nil {
		return nil, ErrUnavailable
	}
	out := make([]KeyFacts, len(names))
	types := make([]*redis.StatusCmd, len(names))
	ttls := make([]*redis.Cmd, len(names))
	sizes := make([]*redis.IntCmd, len(names))
	err := pipelined(ctx, c.inner, func(pipe redis.Pipeliner) {
		for i, name := range names {
			types[i] = pipe.Type(ctx, name)
			// PTTL as a duration overflows for a far expiry.
			ttls[i] = pipe.Do(ctx, "pttl", name)
			sizes[i] = pipe.MemoryUsage(ctx, name)
		}
	})
	if err != nil {
		return nil, err
	}
	lengths := make([]*redis.IntCmd, len(names))
	heads := make([]*redis.StringCmd, len(names))
	queued := false
	for i, name := range names {
		ttl, err := ttls[i].Int64()
		if err != nil {
			return nil, err
		}
		out[i] = KeyFacts{Name: name, Type: types[i].Val(), TTLMS: ttl, Size: sizes[i].Val()}
		// The key can run out between the three commands.
		if ttl == -2 || errors.Is(sizes[i].Err(), redis.Nil) {
			out[i].Type = typeNone
		}
		queued = queued || knownKeyType(out[i].Type)
	}
	if !queued {
		return out, nil
	}
	err = pipelined(ctx, c.inner, func(pipe redis.Pipeliner) {
		for i, name := range names {
			switch out[i].Type {
			case TypeString:
				lengths[i] = pipe.StrLen(ctx, name)
				heads[i] = pipe.GetRange(ctx, name, 0, headBytes-1)
			case TypeHash:
				lengths[i] = pipe.HLen(ctx, name)
			case TypeList:
				lengths[i] = pipe.LLen(ctx, name)
			case TypeSet:
				lengths[i] = pipe.SCard(ctx, name)
			case TypeZSet:
				lengths[i] = pipe.ZCard(ctx, name)
			case TypeStream:
				lengths[i] = pipe.XLen(ctx, name)
			}
		}
	})
	// A key replaced by another type in this moment is listed without a length.
	if err != nil && !redis.HasErrorPrefix(err, "WRONGTYPE") {
		return nil, err
	}
	for i := range names {
		if lengths[i] != nil {
			out[i].Length = lengths[i].Val()
		}
		if heads[i] != nil {
			out[i].Head = heads[i].Val()
		}
	}
	return out, nil
}

type pipeliner interface {
	Pipelined(ctx context.Context, fn func(redis.Pipeliner) error) ([]redis.Cmder, error)
}

// pipelined returns the first error that is not a missing value. NOPERM wins,
// because one refused command explains the rest.
func pipelined(ctx context.Context, on pipeliner, queue func(redis.Pipeliner)) error {
	cmds, err := on.Pipelined(ctx, func(pipe redis.Pipeliner) error {
		queue(pipe)
		return nil
	})
	if err == nil {
		return nil
	}
	return firstError(cmds, err)
}

func firstError(cmds []redis.Cmder, fallback error) error {
	var first error
	for _, cmd := range cmds {
		err := cmd.Err()
		if err == nil || errors.Is(err, redis.Nil) {
			continue
		}
		if redis.HasErrorPrefix(err, "NOPERM") {
			return err
		}
		if first == nil {
			first = err
		}
	}
	if first == nil && !errors.Is(fallback, redis.Nil) {
		return fallback
	}
	return first
}

func (c goRedisClient) StringHead(ctx context.Context, name string, limit int64) (string, error) {
	if c.inner == nil {
		return "", ErrUnavailable
	}
	return c.inner.GetRange(ctx, name, 0, limit-1).Result()
}

func (c goRedisClient) ScanEntries(ctx context.Context, name, keyType string, cursor uint64, count int64) ([]RawEntry, uint64, error) {
	if c.inner == nil {
		return nil, 0, ErrUnavailable
	}
	if keyType == TypeSet {
		members, next, err := c.inner.SScan(ctx, name, cursor, "", count).Result()
		out := make([]RawEntry, 0, len(members))
		for _, member := range members {
			out = append(out, RawEntry{Field: member, Value: member})
		}
		return out, next, err
	}
	pairs, next, err := c.inner.HScan(ctx, name, cursor, "", count).Result()
	out := make([]RawEntry, 0, len(pairs)/2)
	for i := 0; i+1 < len(pairs); i += 2 {
		out = append(out, RawEntry{Field: pairs[i], Value: pairs[i+1]})
	}
	return out, next, err
}

func (c goRedisClient) Range(ctx context.Context, name, keyType string, start, count int64) ([]RawEntry, error) {
	if c.inner == nil {
		return nil, ErrUnavailable
	}
	if keyType == TypeZSet {
		found, err := c.inner.ZRangeWithScores(ctx, name, start, start+count-1).Result()
		out := make([]RawEntry, 0, len(found))
		for _, item := range found {
			member, _ := item.Member.(string)
			out = append(out, RawEntry{Field: member, Value: formatScore(item.Score)})
		}
		return out, err
	}
	items, err := c.inner.LRange(ctx, name, start, start+count-1).Result()
	out := make([]RawEntry, 0, len(items))
	for i, item := range items {
		out = append(out, RawEntry{Field: strconv.FormatInt(start+int64(i), 10), Value: item})
	}
	return out, err
}

// StreamAfter does not use XRange: that returns the fields as a map, which loses
// their order and repeated names.
func (c goRedisClient) StreamAfter(ctx context.Context, name, after string, count int64) ([]RawEntry, error) {
	if c.inner == nil {
		return nil, ErrUnavailable
	}
	start := "-"
	if after != "" {
		start = "(" + after
	}
	return streamRange(ctx, c.inner, name, start, "+", count)
}

type doer interface {
	Do(ctx context.Context, args ...any) *redis.Cmd
}

func streamRange(ctx context.Context, on doer, name, start, end string, count int64) ([]RawEntry, error) {
	items, err := on.Do(ctx, "xrange", name, start, end, "count", count).Slice()
	if err != nil {
		return nil, err
	}
	out := make([]RawEntry, 0, len(items))
	for _, item := range items {
		pair, _ := item.([]any)
		if len(pair) != 2 {
			return nil, ErrUnavailable
		}
		id, ok := pair[0].(string)
		raw, _ := pair[1].([]any)
		entry := RawEntry{Field: id, Fields: make([]string, 0, len(raw))}
		for _, part := range raw {
			text, isText := part.(string)
			ok = ok && isText
			entry.Fields = append(entry.Fields, text)
		}
		if !ok {
			return nil, ErrUnavailable
		}
		out = append(out, entry)
	}
	return out, nil
}

type goRedisTx struct {
	tx   *redis.Tx
	name string
}

func (t goRedisTx) Type(ctx context.Context) (string, error) {
	return t.tx.Type(ctx, t.name).Result()
}

func (t goRedisTx) Read(ctx context.Context, keyType string, wants []KeyWant) ([]KeyHave, error) {
	out := make([]KeyHave, len(wants))
	reads := make([]redis.Cmder, len(wants))
	var ttls *redis.IntSliceCmd
	err := pipelined(ctx, t.tx, func(pipe redis.Pipeliner) {
		fields := make([]string, 0, len(wants))
		for i, want := range wants {
			fields = append(fields, want.Field)
			switch keyType {
			case TypeString:
				reads[i] = pipe.GetRange(ctx, t.name, 0, maxCompareBytes)
			case TypeHash:
				if want.Value {
					reads[i] = pipe.HGet(ctx, t.name, want.Field)
				}
			case TypeList:
				reads[i] = pipe.Do(ctx, "lindex", t.name, want.Field)
			case TypeZSet:
				reads[i] = pipe.ZScore(ctx, t.name, want.Field)
			case TypeSet:
				reads[i] = pipe.SIsMember(ctx, t.name, want.Field)
			case TypeStream:
				reads[i] = pipe.XRange(ctx, t.name, want.Field, want.Field)
			}
		}
		if keyType == TypeHash {
			ttls = pipe.HPTTL(ctx, t.name, fields...)
		}
	})
	if err != nil {
		return nil, err
	}
	if ttls != nil && len(ttls.Val()) != len(wants) {
		return nil, ErrUnavailable
	}
	for i := range wants {
		have := KeyHave{TTLMS: -1}
		if reads[i] != nil {
			have.Exists = reads[i].Err() == nil
		}
		switch cmd := reads[i].(type) {
		case *redis.StringCmd:
			have.Value = cmd.Val()
		case *redis.Cmd:
			have.Value, _ = cmd.Val().(string)
		case *redis.FloatCmd:
			have.Value = formatScore(cmd.Val())
		case *redis.BoolCmd:
			have.Exists = cmd.Val()
		case *redis.XMessageSliceCmd:
			have.Exists = len(cmd.Val()) == 1
		}
		if ttls != nil {
			have.TTLMS = ttls.Val()[i]
			have.Exists = have.TTLMS != -2 && (reads[i] == nil || have.Exists)
		}
		out[i] = have
	}
	return out, nil
}

// probeTransaction makes sure that the administrative user may run MULTI. The
// client sends a transaction in one go; were only MULTI refused, Redis would run
// the commands after it one by one.
func (c goRedisClient) probeTransaction(ctx context.Context, name string) error {
	cmds, err := c.inner.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		pipe.Type(ctx, name)
		return nil
	})
	if err != nil {
		return firstError(cmds, err)
	}
	return nil
}

func (c goRedisClient) ChangeKey(ctx context.Context, name string, plan func(KeyTx) ([]KeyWrite, error)) (bool, error) {
	if c.inner == nil {
		return false, ErrUnavailable
	}
	if err := c.probeTransaction(ctx, name); err != nil {
		return false, err
	}
	exists := true
	err := c.inner.Watch(ctx, func(tx *redis.Tx) error {
		writes, err := plan(goRedisTx{tx: tx, name: name})
		if err != nil || len(writes) == 0 {
			return err
		}
		var after *redis.StatusCmd
		var kept []*redis.IntCmd
		cmds, err := tx.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
			for _, write := range writes {
				if cmd := queueWrite(ctx, pipe, name, write); cmd != nil {
					kept = append(kept, cmd)
				}
			}
			after = pipe.Type(ctx, name)
			return nil
		})
		if err != nil {
			return changeError(cmds, err)
		}
		for _, cmd := range kept {
			if cmd.Val() != 1 {
				return ErrOutcomeUnknown
			}
		}
		exists = after.Val() != typeNone
		return nil
	}, name)
	return exists, err
}

// queueWrite returns the command when its answer has to be checked.
func queueWrite(ctx context.Context, pipe redis.Pipeliner, name string, write KeyWrite) *redis.IntCmd {
	switch write.Op {
	case WriteString:
		pipe.SetArgs(ctx, name, write.Value, redis.SetArgs{Mode: "XX", KeepTTL: true})
	case WriteHashField:
		pipe.HSet(ctx, name, write.Field, write.Value)
	case WriteHashFieldKeepTTL:
		return pipe.HSetEXWithArgs(ctx, name, &redis.HSetEXOptions{
			Condition:      redis.HSetEXFXX,
			ExpirationType: redis.HSetEXExpirationKEEPTTL,
		}, write.Field, write.Value)
	case RemoveHashField:
		pipe.HDel(ctx, name, write.Field)
	case WriteListItem:
		pipe.Do(ctx, "lset", name, write.Field, write.Value)
	case WriteScore:
		pipe.Do(ctx, "zadd", name, write.Value, write.Field)
	case RemoveScore:
		pipe.ZRem(ctx, name, write.Field)
	case AddMember:
		pipe.SAdd(ctx, name, write.Field)
	case RemoveMember:
		pipe.SRem(ctx, name, write.Field)
	case RemoveStreamEntry:
		pipe.XDel(ctx, name, write.Field)
	case SetExpiry:
		pipe.Do(ctx, "expire", name, write.Value)
	case ClearExpiry:
		pipe.Persist(ctx, name)
	}
	return nil
}

// changeError says what a failed transaction means for the data. EXECABORT is a
// command refused before EXEC, so nothing ran. Everything else after that point
// leaves the outcome open.
func changeError(cmds []redis.Cmder, err error) error {
	if errors.Is(err, redis.TxFailedErr) {
		return ErrConflict
	}
	if redis.IsExecAbortError(err) {
		switch refused := classifyRedisError(firstError(cmds, err)); refused {
		case ErrPermissionDenied, ErrCannotSave:
			return refused
		}
		return ErrRefused
	}
	return fmt.Errorf("%w: %w", ErrOutcomeUnknown, err)
}

// UnlinkKeys runs in a transaction because the client repeats a lone command
// after a lost answer, and the count would then be wrong.
func (c goRedisClient) UnlinkKeys(ctx context.Context, names []string) (int64, error) {
	if c.inner == nil {
		return 0, ErrUnavailable
	}
	if err := c.probeTransaction(ctx, names[0]); err != nil {
		return 0, err
	}
	var deleted *redis.IntCmd
	cmds, err := c.inner.TxPipelined(ctx, func(pipe redis.Pipeliner) error {
		deleted = pipe.Unlink(ctx, names...)
		return nil
	})
	if err != nil {
		return 0, changeError(cmds, err)
	}
	return deleted.Val(), nil
}

func (c goRedisClient) KeySizes(ctx context.Context, names []string) ([]int64, error) {
	if c.inner == nil {
		return nil, ErrUnavailable
	}
	sizes := make([]*redis.IntCmd, len(names))
	if err := pipelined(ctx, c.inner, func(pipe redis.Pipeliner) {
		for i, name := range names {
			sizes[i] = pipe.MemoryUsage(ctx, name)
		}
	}); err != nil {
		return nil, err
	}
	out := make([]int64, 0, len(names))
	for _, size := range sizes {
		if size.Err() == nil {
			out = append(out, size.Val())
		}
	}
	return out, nil
}

// Databases reads INFO keyspace: "db0:keys=2,expires=0,avg_ttl=0".
func (c goRedisClient) Databases(ctx context.Context) ([]int, error) {
	if c.inner == nil {
		return nil, ErrUnavailable
	}
	info, err := c.inner.Info(ctx, "keyspace").Result()
	if err != nil {
		return nil, err
	}
	out := []int{}
	for name := range parseInfo(info) {
		if number, err := strconv.Atoi(strings.TrimPrefix(name, "db")); err == nil && strings.HasPrefix(name, "db") {
			out = append(out, number)
		}
	}
	slices.Sort(out)
	return out, nil
}

// InDatabase has connections of its own, because SELECT counts for a whole connection.
func (c goRedisClient) InDatabase(number int) (KeyClient, func()) {
	if c.inner == nil || number == c.inner.Options().DB {
		return c, func() {}
	}
	opts := *c.inner.Options()
	opts.DB, opts.PoolSize, opts.MinIdleConns = number, 2, 0
	other := redis.NewClient(&opts)
	return goRedisClient{inner: other}, func() { _ = other.Close() }
}
