package backup

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestARunIsOnlyInterruptedAfterItsOwnLimit(t *testing.T) {
	now := time.Now().UTC()
	for name, tc := range map[string]struct {
		age   time.Duration
		limit string // as written into the file
		want  string
	}{
		"within the usual limit":                 {age: 11 * time.Hour, want: OutcomeRunning},
		"after the usual limit":                  {age: 13 * time.Hour, want: OutcomeFailed},
		"within a limit for more data":           {age: 13 * time.Hour, limit: `, "limit_seconds": 90000`, want: OutcomeRunning},
		"after a limit for more data":            {age: 26 * time.Hour, limit: `, "limit_seconds": 90000`, want: OutcomeFailed},
		"a limit never takes from the usual one": {age: 11 * time.Hour, limit: `, "limit_seconds": -5`, want: OutcomeRunning},
		"a limit that nothing can need":          {age: 91 * 24 * time.Hour, limit: `, "limit_seconds": 9000000000`, want: OutcomeFailed},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			raw := fmt.Sprintf(`{"last_run": {"started_at": %q, "outcome": "running"%s}}`, now.Add(-tc.age).Format(time.RFC3339), tc.limit)
			if err := os.WriteFile(filepath.Join(dir, StatusName), []byte(raw), 0o600); err != nil {
				t.Fatal(err)
			}
			status, err := LoadStatus(dir, now)
			if err != nil {
				t.Fatal(err)
			}
			if got := status.LastRun.Outcome; got != tc.want {
				t.Fatalf("outcome %q, want %q", got, tc.want)
			}
		})
	}
}

// 1.5.1 did not write when the last good copy was made.
func TestTheLastGoodCopyOfAnOlderRelease(t *testing.T) {
	for text, want := range map[string]string{
		`{"off_host": {"completed": true, "copied_at": "2026-12-22T02:41:00Z"}}`:                                                                     "2026-12-22T02:41:00Z",
		`{"off_host": {"completed": false, "copied_at": null}}`:                                                                                      "",
		`{"off_host": {"completed": false, "copied_at": null, "last_good_at": "2026-12-20T02:41:00Z", "failed": "command_failed"}}`:                  "2026-12-20T02:41:00Z",
		`{"off_host": {"completed": true, "copied_at": "2026-12-22T02:41:00Z", "last_good_at": "2026-12-22T02:41:00Z", "failed": ""}, "more": true}`: "2026-12-22T02:41:00Z",
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, StatusName), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		status, err := LoadStatus(dir, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		got := ""
		if at := status.OffHost.LastGoodAt; at != nil {
			got = at.Format(time.RFC3339)
		}
		if got != want {
			t.Errorf("%s: %q, want %q", text, got, want)
		}
	}
}
