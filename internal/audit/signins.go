package audit

import (
	"context"
	"database/sql"
	"net/netip"
	"time"
)

const (
	// maxSignIns bounds one reading. The rest follows with the next.
	maxSignIns = 500
	// oneNetwork is how much of an IPv6 address stays the same: devices change the rest
	// of it by themselves, every day.
	oneNetwork = 64

	signInActions = `('owner.login', 'owner.login.code')`
)

// SignIn is one attempt to sign in to the console.
type SignIn struct {
	ID      int64
	At      time.Time
	Address string // empty when it is not known
	OK      bool
	// Code says that the password was right, and that a wrong code or none came after it.
	Code bool
	// New says that nobody signed in from this address in the time that was asked for.
	// This server itself is never new.
	New bool
}

// SignInsAfter returns the attempts after an entry, oldest first, and the entry up to
// which it has read. known is how long an address stays known. With after 0 it only says
// where the log ends.
func (s Store) SignInsAfter(ctx context.Context, after int64, known time.Duration) (list []SignIn, newest int64, err error) {
	// First, so that nothing that comes in between is passed over.
	if err := s.DB.QueryRowContext(ctx, `SELECT coalesce(max(id), 0) FROM audit_events`).Scan(&newest); err != nil {
		return nil, 0, err
	}
	if after <= 0 || newest <= after {
		return nil, newest, nil
	}
	rows, err := s.DB.QueryContext(ctx, `SELECT id, created_at, client_ip, outcome = 'success', action = 'owner.login.code' AND outcome IN ('failure', ?)
		FROM audit_events WHERE id > ? AND id <= ? AND action IN `+signInActions+` ORDER BY id LIMIT ?`, NoAnswer, after, newest, maxSignIns)
	if err != nil {
		return nil, 0, err
	}
	defer func() { _ = rows.Close() }()
	anybody := false
	for rows.Next() {
		var one SignIn
		var at string
		var address sql.NullString
		if err := rows.Scan(&one.ID, &at, &address, &one.OK, &one.Code); err != nil {
			return nil, 0, err
		}
		if one.At, err = time.Parse(time.RFC3339Nano, at); err != nil {
			continue // not written by Redgres
		}
		one.Address = address.String
		anybody = anybody || one.OK
		list = append(list, one)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if len(list) == maxSignIns {
		newest = list[len(list)-1].ID
	}
	if !anybody {
		return list, newest, nil
	}
	seen, err := s.signedInFrom(ctx, after, list[0].At.Add(-known))
	if err != nil {
		return nil, 0, err
	}
	for i := range list {
		if network, ok := networkOf(list[i].Address); ok && list[i].OK {
			list[i].New = !seen[network]
			seen[network] = true
		}
	}
	return list, newest, nil
}

// signedInFrom is where somebody signed in from up to an entry, and since a moment.
func (s Store) signedInFrom(ctx context.Context, upTo int64, since time.Time) (map[netip.Prefix]bool, error) {
	rows, err := s.DB.QueryContext(ctx, `SELECT DISTINCT client_ip FROM audit_events
		WHERE created_at >= ? AND id <= ? AND action IN ('owner.login', 'owner.create') AND outcome = 'success' AND client_ip IS NOT NULL`,
		since.UTC().Format(time.RFC3339Nano), upTo)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	seen := map[netip.Prefix]bool{}
	for rows.Next() {
		var address string
		if err := rows.Scan(&address); err != nil {
			return nil, err
		}
		if network, ok := networkOf(address); ok {
			seen[network] = true
		}
	}
	return seen, rows.Err()
}

func networkOf(address string) (netip.Prefix, bool) {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Unmap().IsLoopback() {
		return netip.Prefix{}, false
	}
	ip = ip.Unmap().WithZone("")
	bits := ip.BitLen()
	if ip.Is6() {
		bits = oneNetwork
	}
	network, err := ip.Prefix(bits)
	return network, err == nil
}
