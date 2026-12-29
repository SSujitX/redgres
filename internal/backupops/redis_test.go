package backupops

import (
	"testing"
	"time"
)

// Measured on a server with 250 ticks a second: Redis said 06:42:50.000365, and its file had 06:42:49.999373.
func TestOlderThanSave(t *testing.T) {
	second := time.Date(2026, 12, 29, 6, 42, 50, 0, time.UTC)
	for name, c := range map[string]struct {
		file, saved time.Time
		older       bool
	}{
		"in the same second":                  {second, second.Add(700 * time.Millisecond), false},
		"a long save":                         {second.Add(time.Hour), second, false},
		"in the first moment of a second":     {second.Add(-time.Second), second.Add(365 * time.Microsecond), false},
		"the dump of another server, or none": {second.Add(-2 * time.Second), second.Add(365 * time.Microsecond), true},
		"from yesterday":                      {second.AddDate(0, 0, -1), second, true},
	} {
		if got := olderThanSave(c.file, c.saved); got != c.older {
			t.Errorf("%s: older = %t", name, got)
		}
	}
}
