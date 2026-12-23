package audit

import (
	"context"
	"time"
)

// Retention bounds the audit table (PRD NFR-006), beside the days that the owner
// chose. Rejected sign-ins have their own smaller cap because anyone who reaches
// the sign-in page can create them; without it a password-guessing run could push
// real history out.
const (
	RetentionRows           = 100_000
	RetentionRejectedLogins = 20_000

	// pruneBatch is how many events one statement deletes. There is one
	// connection to the state database, and requests take turns with the batches.
	pruneBatch = 2_000
)

// Prune deletes events that are older than days or over the row caps, and reports
// how many went.
func (s Store) Prune(ctx context.Context, now time.Time, days int) (int64, error) {
	return s.prune(ctx, now, days, RetentionRows, RetentionRejectedLogins)
}

func (s Store) prune(ctx context.Context, now time.Time, days, maxRows, maxRejected int) (int64, error) {
	var total int64
	for _, step := range []struct {
		where string
		arg   any
	}{
		// A bare date sorts below every timestamp of that day, so the cutoff does
		// not depend on how many fractional digits created_at was stored with.
		{`created_at < ?`, now.UTC().AddDate(0, 0, -days).Format(time.DateOnly)},
		{`action = 'owner.login' AND outcome <> 'success' AND id <= (
			SELECT id FROM audit_events WHERE action = 'owner.login' AND outcome <> 'success' ORDER BY id DESC LIMIT 1 OFFSET ?)`, maxRejected},
		{`id <= (SELECT id FROM audit_events ORDER BY id DESC LIMIT 1 OFFSET ?)`, maxRows},
	} {
		for more := true; more; {
			res, err := s.DB.ExecContext(ctx, `DELETE FROM audit_events WHERE id IN (SELECT id FROM audit_events WHERE `+step.where+` LIMIT ?)`, step.arg, pruneBatch)
			if err != nil {
				return total, err
			}
			n, err := res.RowsAffected()
			if err != nil {
				return total, err
			}
			total += n
			more = n == pruneBatch
		}
	}
	return total, nil
}
