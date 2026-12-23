package hostlogs

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/SSujitX/redgres/internal/logtidy"
)

// A page follows a log while the job that shortens it runs. The copy the job
// leaves holds only the end of the log, so nothing in it stands where it stood.
func TestFilePollWhileTidied(t *testing.T) {
	t.Parallel()
	const (
		limit  = 4 << 20
		share  = limit / 4 / 8
		rounds = 4
	)
	root := t.TempDir()
	l := newPgLog(t, 17)
	l.each = true
	l.path = filepath.Join(root, "var/log/postgresql/postgresql-18-main.log")
	if err := os.MkdirAll(filepath.Dir(l.path), 0o755); err != nil {
		t.Fatal(err)
	}
	h := testHelper(time.Now)
	l.write(20)

	var shown, wrote atomic.Int64
	done := make(chan struct{})
	work := func() {
		defer close(done)
		for range rounds {
			for size := int64(0); size <= share; {
				l.write(100)
				info, err := os.Stat(l.path)
				if err != nil {
					t.Error(err)
					return
				}
				size = info.Size()
			}
			// The page must have seen what the job is about to cut off.
			wrote.Store(int64(len(l.want)))
			for wait := time.Now(); shown.Load() < wrote.Load(); time.Sleep(5 * time.Millisecond) {
				if time.Since(wait) > 10*time.Second {
					t.Error("the page does not catch up")
					return
				}
			}
			l.write(40)
			var out bytes.Buffer
			if err := logtidy.Run(context.Background(), root, limit, &out); err != nil || strings.Count(out.String(), "shortened ") != 1 {
				t.Errorf("tidy: %v %s", err, &out)
				return
			}
			l.fresh = true
			l.write(40)
			time.Sleep(20 * time.Millisecond)
		}
		wrote.Store(int64(len(l.want)))
	}
	var got []Entry
	q := Query{Limit: 500}
	started, finished := false, time.Time{}
	for {
		page, err := h.readFile(context.Background(), l.path, postgresFormat, q)
		if err != nil {
			t.Fatal(err)
		}
		got = append(got, page.Entries...)
		shown.Store(int64(len(got)))
		q.After = page.Newest
		if q.After == "" {
			got = nil
		} else if !started {
			started = true
			go work()
		}
		select {
		case <-done:
			if finished.IsZero() {
				finished = time.Now()
			}
		default:
		}
		if !finished.IsZero() && time.Since(finished) > 4*settle {
			break
		}
	}
	sameEntries(t, "poll", got, l.want)

	// Back from the newest entry through the copy.
	back, _ := allBack(t, func(q Query) (Page, error) { return h.readFile(context.Background(), l.path, postgresFormat, q) }, Query{Limit: 100})
	if len(back) < 80 || back[len(back)-1].Text != got[len(got)-1].Text {
		t.Fatalf("%d entries back", len(back))
	}
}
