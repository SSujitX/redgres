package auth

import (
	"crypto/sha256"
	"crypto/subtle"
	"database/sql"
	"errors"
	"math"
	"net"
	"net/netip"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	lockoutThreshold  = 5
	sprayThreshold    = 20
	lockoutWindow     = 15 * time.Minute
	maxLockout        = 15 * time.Minute
	maxStoredAttempts = 1000
	reauthIPPrefix    = "\x00reauth:"
	codeIPPrefix      = "\x00code:"

	// ManyFailures is how many wrong passwords from new addresses make every further one
	// from there wait for its turn.
	ManyFailures = 50

	knownAddressLife = 90 * 24 * time.Hour
	maxKnown         = 50
)

var ErrRateLimited = errors.New("too many login attempts")

type RateLimitError struct {
	Remaining time.Duration
}

func (e RateLimitError) Error() string {
	return ErrRateLimited.Error()
}

func (e RateLimitError) Unwrap() error {
	return ErrRateLimited
}

func RateLimitRemaining(err error) time.Duration {
	var limited RateLimitError
	if errors.As(err, &limited) {
		return limited.Remaining
	}
	return 0
}

type AttemptStore struct {
	DB *sql.DB
}

func NormalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

func ValidateUsername(username string) error {
	normalized := NormalizeUsername(username)
	if normalized == "" {
		return ErrInvalidUsername
	}
	if utf8.RuneCountInString(normalized) > MaxUsernameRunes {
		return ErrInvalidUsername
	}
	for _, r := range normalized {
		if unicode.IsControl(r) {
			return ErrInvalidUsername
		}
	}
	return nil
}

func ClientIP(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return remoteAddr
	}
	return host
}

func IsLoopbackIP(ip string) bool {
	parsed := net.ParseIP(ip)
	return parsed != nil && parsed.IsLoopback()
}

// AddressOwner is what one customer of a provider has: an IPv4 address, or the first half
// of an IPv6 address, whose second half anyone can change at will. Attempts are counted for
// it. What is no address, such as a program on this server, stays as it is.
func AddressOwner(address string) string { return networkOf(address, 64) }

// AddressBlock is the most that one customer of a provider normally gets: of IPv6 a /48,
// which holds 65,536 of what AddressOwner tells apart.
func AddressBlock(address string) string { return networkOf(address, 48) }

func networkOf(address string, bits int) string {
	ip, err := netip.ParseAddr(address)
	if err != nil || ip.Is4() {
		return address
	}
	if ip.Is4In6() {
		return ip.Unmap().String()
	}
	network, err := ip.WithZone("").Prefix(bits)
	if err != nil || ip.IsLoopback() {
		return address
	}
	return network.String()
}

// countedFor keeps the mark of a stream of its own, such as reauthIPPrefix, in front.
func countedFor(ip string) string {
	if stream, address, marked := strings.Cut(ip, ":"); marked && strings.HasPrefix(ip, "\x00") {
		return stream + ":" + AddressOwner(address)
	}
	return AddressOwner(ip)
}

func parseSingleClientIP(value string) (string, bool) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" || strings.Contains(trimmed, ",") {
		return "", false
	}
	if _, _, err := net.SplitHostPort(trimmed); err == nil {
		return "", false
	}
	if net.ParseIP(trimmed) == nil {
		return "", false
	}
	return trimmed, true
}

// EffectiveClientIP is RemoteAddr host, except when that host is loopback and
// CF-Connecting-IP is exactly one net.ParseIP-valid address.
func EffectiveClientIP(remoteAddr, cfConnectingIP string) string {
	host := ClientIP(remoteAddr)
	if !IsLoopbackIP(host) {
		return host
	}
	if ip, ok := parseSingleClientIP(cfConnectingIP); ok {
		return ip
	}
	return host
}

type attemptQuery interface {
	Query(query string, args ...any) (*sql.Rows, error)
}

func (s AttemptStore) Record(username, ip string, succeeded bool, now time.Time) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := insertAttempt(tx, username, ip, succeeded, now); err != nil {
		return err
	}
	return tx.Commit()
}

func (s AttemptStore) ReserveFailure(username, ip string, now time.Time) error {
	_, err := s.Reserve(username, ip, now)
	return err
}

// Reserve is ReserveFailure for an attempt that can turn out to be none: the caller takes
// it back with Release.
func (s AttemptStore) Reserve(username, ip string, now time.Time) (id int64, err error) {
	if err := s.clockSetBack(now); err != nil {
		return 0, err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	remaining, err := lockoutRemaining(tx, username, ip, now)
	if err != nil {
		return 0, err
	}
	if remaining > 0 {
		return 0, RateLimitError{Remaining: remaining}
	}
	if err := insertAttempt(tx, username, ip, false, now); err != nil {
		return 0, err
	}
	if err := tx.QueryRow(`SELECT MAX(id) FROM login_attempts`).Scan(&id); err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

// clockSetBack makes attempts that are still to come by the clock ones of now. The clock ran
// ahead when they were made, and their pause would last until it gets there again. It is
// written down, because a pause that begins anew with every look never ends.
func (s AttemptStore) clockSetBack(now time.Time) error {
	at := now.UTC().Format(time.RFC3339Nano)
	_, err := s.DB.Exec(`UPDATE login_attempts SET attempted_at = ? WHERE attempted_at > ?`, at, at)
	return err
}

// Release takes back one reserved attempt. The other failures of the address stay: a right
// password is no reason to forget the wrong codes that came after it.
func (s AttemptStore) Release(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM login_attempts WHERE id = ?`, id)
	return err
}

// Failures counts the refused sign-ins of the last 15 minutes that came from addresses the
// owner never signed in from. Every address counts here, so one that changes with each
// attempt does not help. here means those of the programs on this server, which are counted
// apart: a crowd on the internet does not hold the owner who comes through SSH.
func (s AttemptStore) Failures(here bool, now time.Time) (int, error) {
	var count int
	err := s.DB.QueryRow(`SELECT COUNT(*) FROM login_attempts WHERE succeeded = 0 AND attempted_at >= ?
		AND hex(client_ip) NOT LIKE '00%' AND (client_ip LIKE '127.0.0.1%') = ? AND client_ip NOT IN (SELECT address FROM known_addresses WHERE last_at >= ?)`,
		now.Add(-lockoutWindow).UTC().Format(time.RFC3339Nano), here, now.Add(-knownAddressLife).UTC().Format(time.RFC3339Nano)).Scan(&count)
	return count, err
}

// Known reports whether the owner signed in from this address in the last 90 days.
func (s AttemptStore) Known(ip string, now time.Time) (known bool, err error) {
	err = s.DB.QueryRow(`SELECT EXISTS (SELECT 1 FROM known_addresses WHERE address = ? AND last_at >= ?)`,
		AddressOwner(ip), now.Add(-knownAddressLife).UTC().Format(time.RFC3339Nano)).Scan(&known)
	return known, err
}

func rememberAddress(tx *sql.Tx, address string, now time.Time) error {
	if address == "" {
		return nil
	}
	if _, err := tx.Exec(`INSERT INTO known_addresses (address, last_at) VALUES (?, ?) ON CONFLICT (address) DO UPDATE SET last_at = excluded.last_at`,
		AddressOwner(address), now.UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	_, err := tx.Exec(`DELETE FROM known_addresses WHERE last_at < ? OR address NOT IN (SELECT address FROM known_addresses ORDER BY last_at DESC LIMIT ?)`,
		now.Add(-knownAddressLife).UTC().Format(time.RFC3339Nano), maxKnown)
	return err
}

// rememberOlderSignIns fills the known addresses from the audit log with the sign-ins that a
// release without them saw. Without it the owner would come from a new place after an update.
func rememberOlderSignIns(db *sql.DB, now time.Time) error {
	rows, err := db.Query(`SELECT client_ip, MAX(created_at) FROM audit_events
		WHERE created_at >= ? AND created_at > (SELECT COALESCE(MAX(last_at), '') FROM known_addresses)
		AND action IN ('owner.login', 'owner.create') AND outcome = 'success' AND client_ip <> ''
		GROUP BY client_ip ORDER BY 2 DESC LIMIT ?`, now.Add(-knownAddressLife).UTC().Format(time.RFC3339Nano), maxKnown)
	if err != nil {
		return err
	}
	defer rows.Close()
	type signIn struct {
		address string
		at      time.Time
	}
	var seen []signIn
	for rows.Next() {
		var address, raw string
		if err := rows.Scan(&address, &raw); err != nil {
			return err
		}
		// This server itself is known by the account of the program, which the log does not have.
		if at, err := time.Parse(time.RFC3339Nano, raw); err == nil && !IsLoopbackIP(address) {
			seen = append(seen, signIn{address, at})
		}
	}
	if err := errors.Join(rows.Err(), rows.Close()); err != nil || len(seen) == 0 {
		return err
	}
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	for _, one := range slices.Backward(seen) {
		if err := rememberAddress(tx, one.address, one.at); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// forgetFailures takes away every counted attempt, the wrong codes too, for root who sets a
// new password.
func forgetFailures(tx *sql.Tx) error {
	if _, err := tx.Exec(`DELETE FROM login_attempts`); err != nil {
		return err
	}
	_, err := tx.Exec(`UPDATE two_step SET wrong = 0, wrong_at = ''`)
	return err
}

func (s AttemptStore) RecordSuccess(username, ip string, now time.Time) error {
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.Exec(
		`DELETE FROM login_attempts WHERE username = ? AND client_ip = ? AND succeeded = 0`,
		NormalizeUsername(username), countedFor(ip),
	); err != nil {
		return err
	}
	if err := insertAttempt(tx, username, ip, true, now); err != nil {
		return err
	}
	return tx.Commit()
}

func insertAttempt(tx *sql.Tx, username, ip string, succeeded bool, now time.Time) error {
	cutoff := now.Add(-lockoutWindow).UTC().Format(time.RFC3339Nano)
	if _, err := tx.Exec(`DELETE FROM login_attempts WHERE attempted_at < ?`, cutoff); err != nil {
		return err
	}
	if _, err := tx.Exec(
		`INSERT INTO login_attempts (username, client_ip, succeeded, attempted_at) VALUES (?, ?, ?, ?)`,
		NormalizeUsername(username), countedFor(ip), boolToInt(succeeded), now.UTC().Format(time.RFC3339Nano),
	); err != nil {
		return err
	}
	_, err := tx.Exec(
		`DELETE FROM login_attempts
		 WHERE id NOT IN (SELECT id FROM login_attempts ORDER BY id DESC LIMIT ?)`,
		maxStoredAttempts,
	)
	return err
}

func (s AttemptStore) ClearFailures(username, ip string) error {
	_, err := s.DB.Exec(
		`DELETE FROM login_attempts WHERE username = ? AND client_ip = ? AND succeeded = 0`,
		NormalizeUsername(username), countedFor(ip),
	)
	return err
}

func (s AttemptStore) LockoutRemaining(username, ip string, now time.Time) (time.Duration, error) {
	return lockoutRemaining(s.DB, username, ip, now)
}

func lockoutRemaining(q attemptQuery, username, ip string, now time.Time) (time.Duration, error) {
	since := now.Add(-lockoutWindow).UTC().Format(time.RFC3339Nano)
	rows, err := q.Query(
		`SELECT succeeded, attempted_at FROM login_attempts
		 WHERE username = ? AND client_ip = ? AND attempted_at >= ?
		 ORDER BY attempted_at ASC`,
		NormalizeUsername(username), countedFor(ip), since,
	)
	if err != nil {
		return 0, err
	}
	defer rows.Close()

	failures := 0
	var lastFailure time.Time
	for rows.Next() {
		var succeeded int
		var attempted string
		if err := rows.Scan(&succeeded, &attempted); err != nil {
			return 0, err
		}
		at, err := time.Parse(time.RFC3339Nano, attempted)
		if err != nil {
			return 0, err
		}
		if succeeded == 1 {
			failures = 0
			lastFailure = time.Time{}
			continue
		}
		failures++
		lastFailure = at
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	if failures < lockoutThreshold || lastFailure.IsZero() {
		return 0, nil
	}
	exp := failures - lockoutThreshold
	d := time.Duration(math.Pow(2, float64(exp))) * time.Second
	if d > maxLockout {
		d = maxLockout
	}
	until := lastFailure.Add(d)
	if now.Before(until) {
		return until.Sub(now), nil
	}
	return 0, nil
}

func (s AttemptStore) IPLockoutRemaining(ip string, now time.Time) (time.Duration, error) {
	if IsLoopbackIP(ip) {
		return 0, nil
	}
	if err := s.clockSetBack(now); err != nil {
		return 0, err
	}
	since := now.Add(-lockoutWindow).UTC().Format(time.RFC3339Nano)
	var failures int
	var last string
	err := s.DB.QueryRow(
		`SELECT COUNT(*), COALESCE(MAX(attempted_at), '')
		 FROM login_attempts
		 WHERE client_ip = ? AND succeeded = 0 AND attempted_at >= ?`,
		countedFor(ip), since,
	).Scan(&failures, &last)
	if err != nil {
		return 0, err
	}
	if failures < sprayThreshold || last == "" {
		return 0, nil
	}
	lastFailure, err := time.Parse(time.RFC3339Nano, last)
	if err != nil {
		return 0, err
	}
	until := lastFailure.Add(maxLockout)
	if now.Before(until) {
		return until.Sub(now), nil
	}
	return 0, nil
}

func (s AttemptStore) RecordReauth(username, ip string, succeeded bool, now time.Time) error {
	return s.Record(username, reauthIPPrefix+ip, succeeded, now)
}

func (s AttemptStore) ReserveReauthFailure(username, ip string, now time.Time) error {
	return s.ReserveFailure(username, reauthIPPrefix+ip, now)
}

func (s AttemptStore) RecordReauthSuccess(username, ip string, now time.Time) error {
	return s.RecordSuccess(username, reauthIPPrefix+ip, now)
}

func (s AttemptStore) ClearReauthFailures(username, ip string) error {
	return s.ClearFailures(username, reauthIPPrefix+ip)
}

func (s AttemptStore) ReauthLockoutRemaining(username, ip string, now time.Time) (time.Duration, error) {
	return s.LockoutRemaining(username, reauthIPPrefix+ip, now)
}

// ReserveCode counts an attempt with a code of the second step. These have a count of their
// own: the right password, which comes before each of them, must not clear it.
func (s AttemptStore) ReserveCode(username, ip string, now time.Time) (int64, error) {
	return s.Reserve(username, codeIPPrefix+ip, now)
}

func (s AttemptStore) RecordCodeSuccess(username, ip string, now time.Time) error {
	return s.RecordSuccess(username, codeIPPrefix+ip, now)
}

func CSRFValid(storedHash []byte, raw string) bool {
	if raw == "" || len(storedHash) == 0 {
		return false
	}
	sum := sha256.Sum256([]byte(raw))
	return subtle.ConstantTimeCompare(storedHash, sum[:]) == 1
}

func SameOrigin(origin, referer, baseURL string) bool {
	return SameOriginAny(origin, referer, baseURL)
}

func SameOriginAny(origin, referer string, baseURLs ...string) bool {
	for _, baseURL := range baseURLs {
		want := normalizeOrigin(baseURL)
		if want == "" {
			continue
		}
		if origin != "" {
			if normalizeOrigin(origin) == want {
				return true
			}
			continue
		}
		if referer != "" && normalizeOrigin(referer) == want {
			return true
		}
	}
	return false
}

func normalizeOrigin(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	if i := strings.Index(raw, "://"); i >= 0 {
		rest := raw[i+3:]
		if slash := strings.Index(rest, "/"); slash >= 0 {
			rest = rest[:slash]
		}
		scheme := strings.ToLower(raw[:i])
		return scheme + "://" + strings.ToLower(rest)
	}
	return strings.ToLower(raw)
}

func boolToInt(v bool) int {
	if v {
		return 1
	}
	return 0
}
