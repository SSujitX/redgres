package platform

import (
	"cmp"
	"slices"
	"strings"
)

// BestNames returns the names with q in them, upper and lower case alike, and whether there
// are more than limit. The name that is q stands first, then what begins with it: with
// thousands of names the one that was typed in full must not be below the limit.
func BestNames(names []string, q string, limit int) ([]string, bool) {
	type match struct {
		name string
		rank int
	}
	found := []match{}
	needle := strings.ToLower(q)
	for _, name := range names {
		at := -1
		if needle != "" {
			at = strings.Index(strings.ToLower(name), needle)
		}
		switch {
		case name == q:
			found = append(found, match{name, 0})
		case at == 0 && len(name) == len(q):
			found = append(found, match{name, 1})
		case at == 0:
			found = append(found, match{name, 2})
		case at > 0:
			found = append(found, match{name, 3})
		}
	}
	slices.SortFunc(found, func(a, b match) int {
		return cmp.Or(cmp.Compare(a.rank, b.rank), strings.Compare(a.name, b.name))
	})
	more := limit > 0 && len(found) > limit
	if more {
		found = found[:limit]
	}
	best := make([]string, 0, len(found))
	for _, one := range found {
		best = append(best, one.name)
	}
	return best, more
}
