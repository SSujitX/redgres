package hostlogs

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"slices"
	"strings"
	"time"
)

// record is one entry of a log before filtering, with the positions that lead
// to its older and its newer neighbour.
type record struct {
	id     string
	time   time.Time
	level  string
	origin string
	text   string
	lines  int
	// skip marks a record that is passed over but moves the position on.
	skip bool
	// before and after are positions just older and just newer than the record.
	before, after string
}

// stream returns the records of a log one after another, away from where it
// started. The end is io.EOF, a used up budget errBudget.
type stream interface {
	next(ctx context.Context) (record, error)
	close()
}

var errBudget = errors.New("looked long enough")

// timeSlack allows for lines that several processes wrote slightly out of order.
const timeSlack = time.Minute

// collect fills a page from a stream. forward says that the stream runs from
// old to new; start is the position it began at.
func collect(ctx context.Context, s stream, q Query, now time.Time, forward bool, start string) (Page, error) {
	page := Page{Entries: []Entry{}}
	var cutoff time.Time
	if window := sinceWindows[q.Since]; window > 0 {
		cutoff = now.Add(-window)
	}
	search := strings.ToLower(q.Search)
	worst := len(levels)
	if q.Level != "" {
		worst = slices.Index(levels, q.Level) + 1
	}

	// first and last are the outer edges of what was looked at.
	first, last := start, start
	if forward {
		page.Older = start
	}
	seen, lines, size, ended := false, 0, 0, false
	for {
		r, err := s.next(ctx)
		if errors.Is(err, io.EOF) {
			ended = true
			break
		}
		if errors.Is(err, errBudget) || (err != nil && ctx.Err() != nil) {
			if !seen {
				return Page{}, errors.New("nothing could be read in time")
			}
			page.Partial = true
			break
		}
		if err != nil {
			return Page{}, err
		}
		if len(page.Entries) == q.Limit {
			break
		}
		if lines >= maxLines {
			page.Partial = true
			break
		}
		if !forward && !cutoff.IsZero() && r.time.Before(cutoff.Add(-timeSlack)) {
			if !seen {
				first = r.after
			}
			ended = true
			break
		}
		if !r.skip && slices.Index(levels, r.level) < worst && !r.time.Before(cutoff) {
			if entry, ok := finish(r, search); ok {
				raw, err := json.Marshal(entry)
				if err != nil {
					return Page{}, err
				}
				if size+len(raw)+1 > maxAnswer {
					page.Partial = true
					break
				}
				size += len(raw) + 1
				page.Entries = append(page.Entries, entry)
			}
		}
		lines += max(r.lines, 1)
		if forward {
			last = r.after
		} else {
			if !seen {
				first = r.after
			}
			last = r.before
		}
		seen = true
	}
	if forward {
		page.Newest = last
		return page, nil
	}
	slices.Reverse(page.Entries)
	page.Newest = first
	if !ended {
		page.Older = last
	}
	return page, nil
}

// finish hides secrets, applies the search to what is left and cuts the text.
// The search must come after hiding: it would otherwise answer guesses.
func finish(r record, search string) (Entry, bool) {
	text, origin := hideSecrets(r.text), hideSecrets(r.origin)
	if search != "" && !strings.Contains(strings.ToLower(text), search) && !strings.Contains(strings.ToLower(origin), search) {
		return Entry{}, false
	}
	entry := Entry{ID: r.id, Time: r.time.UTC().Format("2006-01-02T15:04:05.000000Z"), Level: r.level}
	entry.Text, entry.Cut = cutText(text, maxText)
	entry.Origin, _ = cutText(origin, maxOrigin)
	return entry, true
}
