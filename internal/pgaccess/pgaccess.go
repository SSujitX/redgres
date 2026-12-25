// Package pgaccess lets the owner open PostgreSQL and PgBouncer to other
// computers and close them again. The console only writes what the owner wants;
// a root job checks it once more, applies it and writes what is in force
// (docs/decisions/ADR-019-database-access-from-other-computers.md).
package pgaccess

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

const (
	// RequestFile belongs to the console, ResultFile to root.
	RequestFile = "/var/lib/redgres/postgres-access.request"
	ResultFile  = "/var/lib/redgres-access/postgres.result"

	// MaxSources is how many addresses and networks may be let in.
	MaxSources = 32

	// RequestLife is how long an opening request may wait for the root job, and how
	// long the console waits for its answer. The job takes up to a minute for logins
	// that began before the change, beside the restarts.
	RequestLife = 4 * time.Minute

	// ClockStep is how far the clock of the server may go back when it is corrected,
	// without a request that was just written counting as one from the future.
	ClockStep = 5 * time.Second

	maxFileBytes = 16 << 10
)

// Reasons a job gives when it did not do what was asked, or closed the server by
// itself. After an opening that failed the server is back in the state it had before.
// After a closing it is as far closed as it could be.
const (
	ReasonNotManaged = "not_managed" // the settings of PostgreSQL are not the ones Redgres wrote
	ReasonInvalid    = "invalid_request"
	ReasonTooLate    = "too_late"         // the job saw an opening request only after its time
	ReasonPostgres   = "postgres_failed"  // PostgreSQL did not start with the new settings
	ReasonPgBouncer  = "pgbouncer_failed" // the same for PgBouncer
	ReasonFirewall   = "firewall_failed"
	// More roles must stay out, or be let in by name, than the rules can hold.
	ReasonTooManyRoles = "too_many_roles"
	ReasonInternal     = "internal"
)

// States of the firewall. Off and none leave the list of addresses to PostgreSQL
// and PgBouncer alone.
const (
	FirewallOn   = "on"
	FirewallOff  = "off"
	FirewallNone = "none"
)

var (
	ErrInvalidID      = errors.New("the request has no valid number")
	ErrInvalidHost    = errors.New("the address of the server is not a host name or an IP address")
	ErrNoSources      = errors.New("no address is let in")
	ErrInvalidSource  = errors.New("an address is not an IP address or a network")
	ErrTooManySources = errors.New("too many addresses")
	ErrUnreadable     = errors.New("the file does not hold what it should")
)

var requestID = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Request is what the owner asked for. A closing request has no Host and no
// Sources.
type Request struct {
	ID      string    `json:"id"`
	Open    bool      `json:"open"`
	Host    string    `json:"host,omitempty"`    // what other computers call this server
	Sources []string  `json:"sources,omitempty"` // networks that may connect, such as 203.0.113.7/32
	At      time.Time `json:"at"`                // set by WriteRequest
}

// Waits says whether a request may still wait for its answer. A time in the future
// comes from a clock that was put back and counts as over, unless it was only corrected.
func (r Request) Waits(life time.Duration) bool {
	age := time.Since(r.At)
	return age > -ClockStep && age < life
}

// Result is what is in force after the job with this ID.
type Result struct {
	ID      string   `json:"id"`
	Open    bool     `json:"open"`
	Host    string   `json:"host,omitempty"`
	Sources []string `json:"sources,omitempty"`
	Failed  string   `json:"failed,omitempty"`  // a Reason constant; empty when the job did what was asked
	Closing bool     `json:"closing,omitempty"` // the job was asked to close, or did it by itself
	// Because is why the job closed the server by itself: a Reason constant. It could
	// not renew the rules, and the next run would have failed as well.
	Because string `json:"because,omitempty"`
	// Renewed is when the rules of an open server last had all roles and addresses. A job
	// that fails, or is killed, leaves it as it was.
	Renewed time.Time `json:"renewed,omitzero"`
	// Firewall is empty when it did not answer.
	Firewall string    `json:"firewall,omitempty"`
	At       time.Time `json:"at"`
}

// Normalize checks a request and brings its addresses to one form. Console and
// root job both call it: the job trusts nothing it reads.
func (r Request) Normalize() (Request, error) {
	if !requestID.MatchString(r.ID) {
		return Request{}, ErrInvalidID
	}
	if !r.Open {
		return Request{ID: r.ID, At: r.At}, nil
	}
	host, err := NormalizeHost(r.Host)
	if err != nil {
		return Request{}, err
	}
	sources, err := NormalizeSources(r.Sources)
	if err != nil {
		return Request{}, err
	}
	return Request{ID: r.ID, Open: true, Host: host, Sources: sources, At: r.At}, nil
}

// NormalizeSources turns addresses and networks into networks without doubles.
// 203.0.113.7 becomes 203.0.113.7/32 and 10.0.0.9/8 becomes 10.0.0.0/8. The ones
// that let in the most come first, so that a list cut short still names them.
func NormalizeSources(in []string) ([]string, error) {
	out := make([]netip.Prefix, 0, len(in))
	for _, raw := range in {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		prefix, err := parseSource(raw)
		if err != nil {
			return nil, err
		}
		out = append(out, prefix)
	}
	slices.SortFunc(out, func(a, b netip.Prefix) int {
		return cmp.Or(cmp.Compare(rank(a), rank(b)), a.Addr().Compare(b.Addr()))
	})
	out = slices.Compact(out)
	switch {
	case len(out) == 0:
		return nil, ErrNoSources
	case len(out) > MaxSources:
		return nil, ErrTooManySources
	}
	sources := make([]string, len(out))
	for i, prefix := range out {
		sources[i] = prefix.String()
	}
	return sources, nil
}

// rank puts short prefixes before long ones and single addresses last.
func rank(prefix netip.Prefix) int {
	if prefix.IsSingleIP() {
		return 128
	}
	return prefix.Bits()
}

// EveryAddress says whether the list lets in everybody, or so much that it comes
// to the same: 0.0.0.0/1 with 128.0.0.0/1 is every address without saying so. The
// console has the same limits (web/src/features/postgres/addresses.ts).
func EveryAddress(sources []string) bool {
	return slices.ContainsFunc(sources, func(source string) bool {
		prefix, err := netip.ParsePrefix(source)
		if err != nil {
			return false
		}
		if prefix.Addr().Is4() {
			return prefix.Bits() < 8
		}
		return prefix.Bits() < 16
	})
}

func parseSource(raw string) (netip.Prefix, error) {
	if !strings.Contains(raw, "/") {
		addr, err := netip.ParseAddr(raw)
		if err != nil || addr.Zone() != "" {
			return netip.Prefix{}, ErrInvalidSource
		}
		addr = addr.Unmap()
		return netip.PrefixFrom(addr, addr.BitLen()), nil
	}
	prefix, err := netip.ParsePrefix(raw)
	if err != nil || prefix.Addr().Is4In6() {
		return netip.Prefix{}, ErrInvalidSource
	}
	return prefix.Masked(), nil
}

var (
	hostLabel = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
	broadcast = netip.AddrFrom4([4]byte{255, 255, 255, 255})
)

// NormalizeHost accepts a host name or an IP address that other computers can
// use. Names and addresses that mean this server or its own cable are none.
func NormalizeHost(host string) (string, error) {
	host = strings.ToLower(strings.TrimSuffix(strings.TrimSpace(host), "."))
	bare := host
	if inner, ok := strings.CutPrefix(host, "["); ok {
		if inner, ok = strings.CutSuffix(inner, "]"); ok {
			bare = inner
		}
	}
	if addr, err := netip.ParseAddr(bare); err == nil {
		addr = addr.Unmap()
		if addr.Zone() != "" || addr.IsLoopback() || addr.IsUnspecified() || addr.IsMulticast() || addr.IsLinkLocalUnicast() || addr == broadcast {
			return "", ErrInvalidHost
		}
		return addr.String(), nil
	}
	if host == "localhost.localdomain" || strings.HasSuffix(host, ".localhost") {
		return "", ErrInvalidHost
	}
	labels := strings.Split(host, ".")
	if len(host) > 253 || len(labels) < 2 || net.ParseIP(host) != nil {
		return "", ErrInvalidHost
	}
	for _, label := range labels {
		if !hostLabel.MatchString(label) {
			return "", ErrInvalidHost
		}
	}
	// The last label of a name is never a number; 1.2.3 and 300.1.1.1 are typing errors.
	if last := labels[len(labels)-1]; strings.Trim(last, "0123456789") == "" {
		return "", ErrInvalidHost
	}
	return host, nil
}

// WriteRequest replaces the request of the console in one step. The path unit
// starts the job.
func WriteRequest(path string, req Request) error {
	req, err := req.Normalize()
	if err != nil {
		return err
	}
	req.At = time.Now().UTC()
	return writeJSON(path, req, 0o600)
}

// WriteResult is for the root job. Everybody on the server may read the result;
// it holds no secret.
func WriteResult(path string, res Result) error {
	return writeJSON(path, res, 0o644)
}

// ReadRequest returns the last request of the console. The zero Request says that
// there was none.
func ReadRequest(path string) (Request, error) {
	var req Request
	if err := readJSON(path, &req); err != nil {
		return Request{}, err
	}
	return req, nil
}

// ReadResult returns the zero Result, which says closed, when no job ran yet.
func ReadResult(path string) (Result, error) {
	var res Result
	if err := readJSON(path, &res); err != nil {
		return Result{}, err
	}
	return res, nil
}

// readJSON is safe for root although the console owns the directory of the
// request: it follows no link, does not wait on a pipe, and no error repeats what
// the file holds.
func readJSON(path string, value any) error {
	f, err := os.OpenFile(path, os.O_RDONLY|openSafely, 0)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%s: %w", path, ErrUnreadable)
	}
	body, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return err
	}
	if len(body) > maxFileBytes || json.Unmarshal(body, value) != nil {
		return fmt.Errorf("%s: %w", path, ErrUnreadable)
	}
	return nil
}

func writeJSON(path string, value any, mode os.FileMode) error {
	body, err := json.Marshal(value)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if err := errors.Join(tmp.Chmod(mode), write(tmp, append(body, '\n')), tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), path)
}

func write(f *os.File, body []byte) error {
	_, err := f.Write(body)
	return err
}
