package audit

import (
	"context"
	"database/sql"
	"errors"
	"slices"
	"time"
)

// Retention bounds the audit table (PRD NFR-006), beside the days that the owner
// chose. When the table is full, what others than the owner can cause without end
// goes first, down to a cap of its own, so that none of them can push the history
// of the rest out: rejected sign-ins, setup links and API keys, which anyone can
// send who reaches the console, and what each API key does.
const (
	RetentionRows         = 100_000
	RetentionRejectedRows = 20_000
	RetentionKeyRows      = 20_000

	// pruneBatch is how many events one statement deletes. There is one
	// connection to the state database, and requests take turns with the batches.
	pruneBatch = 2_000

	rejectedRows = `(action IN ('owner.login', 'owner.create') AND outcome <> 'success' OR action = 'apikey.refused' AND actor IS NULL)`
	// keyRows are what API keys did. At the sign-in page anyone can type "key NAME"
	// as a user name.
	keyRows = `(actor GLOB 'key *' AND action NOT GLOB 'owner.*')`
)

// Prune deletes events that are older than days or over the row caps, and reports
// how many went.
func (s Store) Prune(ctx context.Context, now time.Time, days int) (int64, error) {
	return s.prune(ctx, now, days, RetentionRows, RetentionRejectedRows, RetentionKeyRows)
}

func (s Store) prune(ctx context.Context, now time.Time, days, maxRows, maxRejected, maxKey int) (int64, error) {
	// A bare date sorts below every timestamp of that day, so the cutoff does not
	// depend on how many fractional digits created_at was stored with.
	total, err := s.deleteAll(ctx, `created_at < ?`, now.UTC().AddDate(0, 0, -days).Format(time.DateOnly))
	if err != nil {
		return total, err
	}
	if _, full, err := s.newestOver(ctx, maxRows, `true`); err != nil || !full {
		return total, err
	}
	keys, err := s.busyKeys(ctx, maxKey)
	if err != nil {
		return total, err
	}
	type rows struct {
		like string
		args []any
		keep int
	}
	caps := []rows{{like: rejectedRows, keep: maxRejected}}
	for _, key := range keys {
		caps = append(caps, rows{like: keyRows + ` AND actor = ?`, args: []any{key}, keep: maxKey})
	}
	caps = append(caps, rows{like: `true`, keep: maxRows})
	for _, c := range caps {
		newest, over, err := s.newestOver(ctx, c.keep, c.like, c.args...)
		if err != nil {
			return total, err
		}
		if !over {
			continue
		}
		n, err := s.deleteAll(ctx, c.like+` AND id <= ?`, append(c.args, newest)...)
		total += n
		if err != nil {
			return total, err
		}
	}
	return total, nil
}

// newestOver finds the newest event like these that is one too many.
func (s Store) newestOver(ctx context.Context, keep int, like string, args ...any) (id int64, over bool, err error) {
	err = s.DB.QueryRowContext(ctx, `SELECT id FROM audit_events WHERE `+like+` ORDER BY id DESC LIMIT 1 OFFSET ?`, append(args, keep)...).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return 0, false, nil
	}
	return id, err == nil, err
}

// deleteAll looks through the table once, deletes in batches and reports how many
// events went.
func (s Store) deleteAll(ctx context.Context, where string, args ...any) (int64, error) {
	ids, err := column[int64](ctx, s, `SELECT id FROM audit_events WHERE `+where+` ORDER BY id`, args...)
	if err != nil {
		return 0, err
	}
	var total int64
	for batch := range slices.Chunk(ids, pruneBatch) {
		res, err := s.DB.ExecContext(ctx, `DELETE FROM audit_events WHERE `+where+` AND id BETWEEN ? AND ?`, append(args, batch[0], batch[len(batch)-1])...)
		if err != nil {
			return total, err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// busyKeys names the API keys that have more events than that.
func (s Store) busyKeys(ctx context.Context, events int) ([]string, error) {
	return column[string](ctx, s, `SELECT actor FROM audit_events WHERE `+keyRows+` GROUP BY actor HAVING count(*) > ?`, events)
}

func column[T any](ctx context.Context, s Store, query string, args ...any) ([]T, error) {
	rows, err := s.DB.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []T
	for rows.Next() {
		var value T
		if err := rows.Scan(&value); err != nil {
			return nil, err
		}
		out = append(out, value)
	}
	return out, rows.Err()
}
