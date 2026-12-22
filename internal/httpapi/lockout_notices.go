package httpapi

import (
	"sync"
	"time"
)

const maxLockoutNotices = 4096

// lockoutNotices remembers which sign-in lockouts are already in the audit log.
// A locked-out client can keep sending requests, and one row per request would
// let it grow the control database without limit.
type lockoutNotices struct {
	mu    sync.Mutex
	until map[string]time.Time
}

// first reports whether key has no lockout on record yet, and records it.
func (n *lockoutNotices) first(key string, now time.Time, remaining time.Duration) bool {
	n.mu.Lock()
	defer n.mu.Unlock()
	if now.Before(n.until[key]) {
		return false
	}
	if n.until == nil {
		n.until = map[string]time.Time{}
	}
	if len(n.until) >= maxLockoutNotices {
		for k, until := range n.until {
			if !now.Before(until) {
				delete(n.until, k)
			}
		}
		if len(n.until) >= maxLockoutNotices {
			clear(n.until)
		}
	}
	n.until[key] = now.Add(remaining)
	return true
}
