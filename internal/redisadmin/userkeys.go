package redisadmin

import (
	"context"
	"slices"
	"strings"
	"time"
)

const (
	// A look at the keys of one user goes through all names of Redis, in small steps that
	// let everybody else in between.
	usageBudget     = 2 * time.Second
	maxUsageScanned = 2_000_000
	// Redis says the size of a key only for one key at a time, so the size of the rest is
	// reckoned from these.
	usageSamples     = 2_000
	usageStepSamples = 25

	clearStep = MaxKeyDeletes
)

// clearBudget stays below the time that the browser gets for an answer. A variable, so that
// tests do not wait for it.
var clearBudget = 60 * time.Second

// UserKeys is what the keys of one user take. Complete is false when there was no time to
// see every key: then Keys and Bytes are at least that much.
type UserKeys struct {
	Prefix    string
	Keys      int64
	Bytes     int64
	Complete  bool
	Databases []int
	// Others may use some of these keys as well, because their prefixes overlap.
	Others []string
}

type ClearedKeys struct {
	Prefix   string
	Deleted  int64
	Complete bool
}

// userPrefix returns the user and the prefix that all of its keys have. Without one there
// is ErrNoPrefix: nobody can say which keys are its own.
func (s *Service) userPrefix(ctx context.Context, username string) (user User, prefix string, others []string, err error) {
	if s.Protected(username) {
		return User{}, "", nil, ErrProtectedUser
	}
	users, err := s.loadUsers(ctx)
	if err != nil {
		return User{}, "", nil, err
	}
	at := slices.IndexFunc(users, func(u User) bool { return u.Username == username })
	if at < 0 {
		return User{}, "", nil, ErrNotFound
	}
	user = users[at]
	if prefix, err = ownPrefix(user.KeyPattern); err != nil {
		return user, "", nil, err
	}
	others = []string{}
	for _, other := range users {
		if other.Username == username || other.Protected || other.KeyPattern == "" {
			continue
		}
		start := other.KeyPattern
		if glob := strings.IndexAny(start, `*?[\`); glob >= 0 {
			start = start[:glob]
		}
		if strings.HasPrefix(start, prefix) || strings.HasPrefix(prefix, start) {
			others = append(others, other.Username)
		}
	}
	return user, prefix, others, nil
}

// UserKeys counts the keys below the prefix of a user in every database, and reckons what
// they take.
func (s *Service) UserKeys(ctx context.Context, username string) (UserKeys, error) {
	_, prefix, others, err := s.userPrefix(ctx, username)
	if err != nil {
		return UserKeys{}, err
	}
	out := UserKeys{Prefix: prefix, Complete: true, Databases: []int{}, Others: others}
	start, scanned := time.Now(), int64(0)
	sampled, sampledBytes := int64(0), int64(0)
	err = s.eachDatabase(ctx, func(number int, keys KeyClient) error {
		before := out.Keys
		var cursor uint64
		for step := int64(scanStep); ; {
			if scanned >= maxUsageScanned || time.Since(start) >= usageBudget {
				out.Complete = false
				break
			}
			names, next, used, err := scanStepOf(ctx, keys, cursor, KeyFilter{Prefix: prefix}, step)
			if err != nil {
				return err
			}
			step = used
			scanned += used
			out.Keys += int64(len(names))
			if want := min(len(names), usageStepSamples, int(usageSamples-sampled)); want > 0 {
				sizes, err := keys.KeySizes(ctx, names[:want])
				if err != nil {
					return classifyKeyError(err)
				}
				for _, size := range sizes {
					sampled++
					sampledBytes += size
				}
			}
			if cursor = next; cursor == 0 {
				break
			}
		}
		if out.Keys > before {
			out.Databases = append(out.Databases, number)
		}
		return nil
	})
	if err != nil {
		return UserKeys{}, err
	}
	if sampled > 0 {
		out.Bytes = int64(float64(sampledBytes) / float64(sampled) * float64(out.Keys))
	}
	return out, nil
}

// ClearUserKeys deletes every key below the prefix of a user, in every database. prefix is
// what the owner confirmed: when the user has another one by now, nothing is deleted. After
// an error, or when the time ends, Deleted says how many are gone.
func (s *Service) ClearUserKeys(ctx context.Context, username, prefix string) (ClearedKeys, error) {
	_, own, _, err := s.userPrefix(ctx, username)
	if err != nil {
		return ClearedKeys{}, err
	}
	out := ClearedKeys{Prefix: own}
	if typed, err := NormalizePrefix(prefix); err != nil || typed != own+"*" {
		return out, ErrConflict
	}
	start := time.Now()
	out.Complete = true
	err = s.eachDatabase(ctx, func(_ int, keys KeyClient) error {
		var cursor uint64
		for step := int64(scanStep); ; {
			if time.Since(start) >= clearBudget {
				out.Complete = false
				return nil
			}
			names, next, used, err := scanStepOf(ctx, keys, cursor, KeyFilter{Prefix: own}, step)
			if err != nil {
				return err
			}
			step = used
			for some := range slices.Chunk(names, clearStep) {
				deleted, err := keys.UnlinkKeys(ctx, some)
				if err != nil {
					return classifyKeyError(err)
				}
				out.Deleted += deleted
			}
			if cursor = next; cursor == 0 {
				return nil
			}
		}
	})
	if err != nil {
		out.Complete = false
	}
	return out, err
}

// eachDatabase goes through the databases that hold keys. A pattern of a user counts in all
// of them, and Laravel, for one, keeps its cache in the database 1.
func (s *Service) eachDatabase(ctx context.Context, do func(number int, keys KeyClient) error) error {
	numbers, err := s.client.Databases(ctx)
	if err != nil {
		return classifyRedisError(err)
	}
	for _, number := range numbers {
		keys, done := s.client.InDatabase(number)
		err := do(number, keys)
		done()
		if err != nil {
			return err
		}
	}
	return nil
}

// scanStepOf is one step of names that match, each once. Names that do not fit into one
// answer are asked for again in smaller steps.
func scanStepOf(ctx context.Context, keys KeyClient, cursor uint64, filter KeyFilter, step int64) ([]string, uint64, int64, error) {
	names, next, used, err := scanNames(ctx, keys, cursor, filter, step)
	if err != nil {
		return nil, 0, used, err
	}
	slices.Sort(names)
	names = slices.DeleteFunc(slices.Compact(names), func(name string) bool { return !filter.matches(name) })
	return names, next, used, nil
}
