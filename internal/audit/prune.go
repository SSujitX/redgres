package audit

import (
	"context"
	"time"
)

// Retention bounds the audit table (PRD NFR-006). Rejected sign-ins have their
// own smaller cap because anyone who reaches the sign-in page can create them;
// without it a password-guessing run could push real history out.
const (
	RetentionAge            = 365 * 24 * time.Hour
	RetentionRows           = 100_000
	RetentionRejectedLogins = 20_000
)

// Prune deletes events outside the retention bounds and reports how many went.
func (s Store) Prune(ctx context.Context, now time.Time) (int64, error) {
	return s.prune(ctx, now, RetentionRows, RetentionRejectedLogins)
}

func (s Store) prune(ctx context.Context, now time.Time, maxRows, maxRejected int) (int64, error) {
	var total int64
	for _, step := range []struct {
		stmt string
		args []any
	}{
		// A bare date sorts below every timestamp of that day, so the cutoff does
		// not depend on how many fractional digits created_at was stored with.
		{`DELETE FROM audit_events WHERE created_at < ?`, []any{now.UTC().Add(-RetentionAge).Format(time.DateOnly)}},
		{`DELETE FROM audit_events WHERE action = 'owner.login' AND outcome <> 'success' AND id <= (
			SELECT id FROM audit_events WHERE action = 'owner.login' AND outcome <> 'success' ORDER BY id DESC LIMIT 1 OFFSET ?)`, []any{maxRejected}},
		{`DELETE FROM audit_events WHERE id <= (SELECT id FROM audit_events ORDER BY id DESC LIMIT 1 OFFSET ?)`, []any{maxRows}},
	} {
		res, err := s.DB.ExecContext(ctx, step.stmt, step.args...)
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
