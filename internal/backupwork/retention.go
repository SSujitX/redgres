package backupwork

import (
	"cmp"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/backup"
)

// StoredSet is what the rule about old backups looks at.
type StoredSet struct {
	ID    string
	At    time.Time // when it was complete
	By    By
	Bytes int64
	// Tested says that its restore test succeeded, and Verified names the databases whose
	// dumps it speaks for. Dumped names all that have one.
	Tested           bool
	Verified, Dumped []string
	Redis, Records   bool // it has them
	// Untested is what its inventory says about the test. The manifest speaks for the
	// databases alone, so only this tells that Redis did not load.
	Untested []backup.Gap
}

// proves reports whether a part beside the databases passed the restore test of the set.
func (s *StoredSet) proves(part string) bool {
	return s.Tested && !slices.ContainsFunc(s.Untested, func(gap backup.Gap) bool { return gap.Part == part })
}

// Retention is what the rule says about each backup. The rest stays.
type Retention struct {
	Old []string // these go, the oldest first
	// Spare are those that stay only because they are of the last RecentLife, the oldest
	// first. They go when there is no room for a new one.
	Spare []StoredSet
	// Good is when each database was last in a backup that passed its test. One whose date
	// is wrong does not count.
	Good map[string]time.Time
}

// Retain is the rule of the job that removes old backups (ADR-025, point 6, and ADR-034).
// The console asks it too, to say what would go. These stay:
//
// Every backup of the last two days. The two newest of all, and one for each of the last
// keep days that have any: the newest that the timer made, or without one the newest that
// the owner made. So one by hand never takes the place of the one of the night. A day
// without a backup does not count: a server that was off, or a timer that runs once a week,
// must not lose what it has.
//
// The newest with a successful restore test, the newest with Redis and the newest with the
// records of Redgres, and of these two also the newest that passed the test: a Redis that
// does not load is in every new backup. For each database the newest with a verified dump of
// it: a database can fail for longer than all of that. When it has none, the newest dump of any kind
// counts. For a database that does not exist any more this ends when it is gone for
// DeletedLife: gone says since when. And those in always.
//
// Backups from the future, written while the clock was wrong, count as older than all
// others, or they would hold their place for good.
func Retain(sets []StoredSet, keep int, now time.Time, gone map[string]time.Time, always ...string) Retention {
	at := map[string]time.Time{}
	for _, set := range sets {
		at[set.ID] = set.At
		if set.At.After(now) {
			at[set.ID] = set.At.AddDate(-10000, 0, 0) // keeps their order
		}
	}
	sets = slices.SortedFunc(slices.Values(sets), func(a, b StoredSet) int { // newest first
		return cmp.Or(at[b.ID].Compare(at[a.ID]), strings.Compare(a.ID, b.ID))
	})
	kept := map[string]bool{}
	for _, id := range always {
		kept[id] = true
	}
	var tested, redis, records, goodRedis, goodRecords string
	good, dumped := map[string]string{}, map[string]string{} // database to backup
	first := func(found *string, id string) {
		if *found == "" {
			*found = id
		}
	}
	for i, set := range sets {
		kept[set.ID] = kept[set.ID] || i < 2
		if set.Tested {
			first(&tested, set.ID)
			for _, name := range set.Verified {
				if good[name] == "" {
					good[name] = set.ID
				}
			}
		}
		if set.Redis {
			first(&redis, set.ID)
			if set.proves(backup.PartRedis) {
				first(&goodRedis, set.ID)
			}
		}
		if set.Records {
			first(&records, set.ID)
			if set.proves(backup.PartRecords) {
				first(&goodRecords, set.ID)
			}
		}
		for _, name := range set.Dumped {
			if dumped[name] == "" {
				dumped[name] = set.ID
			}
		}
	}
	for _, id := range []string{tested, redis, records, goodRedis, goodRecords} {
		kept[id] = true
	}

	ofDay, byTimer := map[string]string{}, map[string]bool{}
	for _, set := range sets {
		day, timer := at[set.ID].Local().Format(time.DateOnly), set.By != ByOwner
		switch {
		case ofDay[day] == "" && len(ofDay) >= keep:
		case ofDay[day] == "" || timer && !byTimer[day]:
			ofDay[day], byTimer[day] = set.ID, timer
		}
	}
	for id := range maps.Values(ofDay) {
		kept[id] = true
	}

	out := Retention{Good: map[string]time.Time{}}
	for name, id := range dumped {
		if last := good[name]; last != "" {
			if id = last; at[id].After(time.Time{}) {
				out.Good[name] = at[id]
			}
		}
		if since, deleted := gone[name]; !deleted || now.Sub(since) < DeletedLife {
			kept[id] = true
		}
	}
	for _, set := range slices.Backward(sets) {
		switch {
		case kept[set.ID]:
		case now.Sub(at[set.ID]) < RecentLife:
			out.Spare = append(out.Spare, set)
		default:
			out.Old = append(out.Old, set.ID)
		}
	}
	return out
}

// ForRoom returns the first of spare that have to go until want bytes are free, or least
// when all of them would not be enough for that. It is empty when they would not be enough
// for least either: then none may go for nothing.
func ForRoom(spare []StoredSet, free, least, want int64) []StoredSet {
	for _, goal := range []int64{want, least} {
		have := free
		for n := 0; ; n++ {
			if have >= goal {
				return spare[:n]
			}
			if n == len(spare) {
				break
			}
			have += spare[n].Bytes
		}
	}
	return nil
}
