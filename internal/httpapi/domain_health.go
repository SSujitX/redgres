package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/cloudflare"
	"github.com/SSujitX/redgres/internal/securefile"
	"github.com/SSujitX/redgres/internal/tlsops"
)

// The Domain page knew only what Redgres did once. This is what is true now: which
// certificate the databases show, whether Cloudflare still takes the token, and whether
// anybody gets past Cloudflare Access (ADR-003). It is asked when the page opens and
// once a day.

const (
	domainLookFresh = time.Minute      // how long a look is good for the next visitor of the page
	domainLookLimit = 20 * time.Second // for everything together; the parts run side by side
	domainLookFirst = 2 * time.Minute  // after the start, when the tunnel is up
	domainLookEvery = 24 * time.Hour
	domainLookAgain = time.Hour // when somebody did not answer, or something is wrong
)

// How the certificate stands that a database shows for the domain.
const (
	certificateValid    = "valid"
	certificateOther    = "other"  // made for another name
	certificateNoTLS    = "no_tls" // the service does not encrypt
	certificateEnding   = "ending"
	certificateOld      = "old" // a newer one lies on the server
	certificateExpired  = "expired"
	certificateNoAnswer = "no_answer"
)

// The worst one is shown.
var certificateRank = map[string]int{
	certificateValid: 1, certificateOther: 2, certificateNoTLS: 3, certificateEnding: 4, certificateOld: 5, certificateExpired: 6,
}

const (
	tokenWorks      = "works"
	tokenRefused    = "refused"
	tokenWrongZone  = "wrong_zone"
	tokenLacksRight = "lacks_right"
	tokenAbsent     = "none"
	tokenUnknown    = "unknown" // Cloudflare did not answer
)

type certificateLook struct {
	State    string     `json:"state"`
	Service  string     `json:"service,omitempty"` // postgres or pgbouncer
	NotAfter *time.Time `json:"not_after,omitempty"`
	// RenewedUntil is the end of the newer one, which the service does not show.
	RenewedUntil *time.Time          `json:"renewed_until,omitempty"`
	Problem      *certificateProblem `json:"problem,omitempty"`
	endsSoon     bool                // also of an old one, which has a newer one on the server
}

// certificateProblem is what the root job could not do last.
type certificateProblem struct {
	What       string     `json:"what"` // renewal, copy, or trial: a renewal that was only tried
	Code       string     `json:"code"`
	At         *time.Time `json:"at,omitempty"`
	RetryAfter *time.Time `json:"retry_after,omitempty"`
}

type tokenLook struct {
	State string `json:"state"`
	Right string `json:"right,omitempty"`
}

// endsRenewal reports whether no certificate can be renewed with this token. A right that
// is missing for something else is for the page alone.
func (t *tokenLook) endsRenewal() bool {
	return t.State == tokenRefused || t.State == tokenWrongZone || t.State == tokenLacksRight && t.Right == cloudflare.RightDNS
}

type doorLook struct {
	State string `json:"state"`
}

// domainLook holds nothing secret. A part that does not apply is absent.
type domainLook struct {
	CheckedAt   time.Time        `json:"checked_at"`
	Certificate *certificateLook `json:"certificate,omitempty"`
	Token       *tokenLook       `json:"token,omitempty"`
	Door        *doorLook        `json:"door,omitempty"`
}

// complete reports whether everybody that was asked answered.
func (l domainLook) complete() bool {
	return (l.Token == nil || l.Token.State != tokenUnknown) &&
		(l.Door == nil || l.Door.State != doorSilent) &&
		(l.Certificate == nil || l.Certificate.State != certificateNoAnswer)
}

// domainTrouble is what is wrong with the domain, for the alerts.
type domainTrouble struct {
	// OpenSince is set while everybody can reach the sign-in page of the console.
	OpenSince time.Time
	// TokenRefusedSince is set while Cloudflare does not take the token, so the next
	// renewal of the certificate fails.
	TokenRefusedSince time.Time
	// CertificateUntil is the end of the certificate that the databases show for the
	// domain. It is zero when they show none.
	CertificateUntil time.Time
	// CertificateEnding is set when a newer one should be in use long ago.
	CertificateEnding bool
	// CertificateWrong is the state of one that programs refuse now: other or no_tls.
	CertificateWrong string
	// What has got an answer since the start of the console. Without one nothing here is
	// known about it, also not that all is well.
	DoorKnown, TokenKnown, CertificateKnown bool
}

// domainWatch keeps the last look. One look at a time is enough for all who ask.
type domainWatch struct {
	mu      sync.Mutex
	busy    chan struct{} // closed when the look under way ends
	round   int           // counts what makes a look outdated
	last    domainLook
	good    bool // last is one
	trouble domainTrouble
}

// forget makes the next visitor of the page wait for a new look.
func (d *domainWatch) forget() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.round++
	d.good = false
}

// gone is forget for a domain that is not connected any more: nothing is wrong with it.
func (d *domainWatch) gone() {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.round++
	d.good, d.trouble = false, domainTrouble{}
}

func (t domainTrouble) any() bool {
	return !t.OpenSince.IsZero() || !t.TokenRefusedSince.IsZero() || t.CertificateEnding || t.CertificateWrong != ""
}

// domainTrouble answers from the last look and asks nobody. looked is false when there was
// none since the start.
func (s *Server) domainTrouble() (trouble domainTrouble, looked bool) {
	s.domainWatch.mu.Lock()
	defer s.domainWatch.mu.Unlock()
	return s.domainWatch.trouble, !s.domainWatch.last.CheckedAt.IsZero()
}

// WatchDomain looks at the domain once a day until ctx ends, and again after an hour
// when somebody did not answer or something is wrong.
func (s *Server) WatchDomain(ctx context.Context) {
	wait := domainLookFirst
	for {
		timer := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
		wait = domainLookEvery
		look, err := s.lookAtDomain(ctx)
		trouble, _ := s.domainTrouble()
		if err != nil && !errors.Is(err, errNoDeployment) || err == nil && (!look.complete() || trouble.any()) {
			wait = domainLookAgain
		}
	}
}

func (s *Server) handleDomainHealth(w http.ResponseWriter, r *http.Request) {
	look, err := s.lookAtDomain(r.Context())
	switch {
	case errors.Is(err, errNoDeployment):
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, noDomainMessage)
	case err != nil:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
	default:
		s.writeJSON(w, r, http.StatusOK, struct {
			domainLook
			RequestID string `json:"request_id"`
		}{look, requestID(r)})
	}
}

// lookAtDomain returns a look that is not older than a minute. It belongs to nobody who
// waits for it: the next one gets the same, also when the first one went away.
func (s *Server) lookAtDomain(ctx context.Context) (domainLook, error) {
	d := &s.domainWatch
	for {
		d.mu.Lock()
		round := d.round
		d.mu.Unlock()
		// Read in every round: a look that was dropped belongs to the domain of before.
		dep, err := (domainStore{s.db}).Get(ctx)
		if errors.Is(err, errNoDeployment) {
			d.gone()
		}
		if err != nil {
			return domainLook{}, err
		}
		d.mu.Lock()
		if round != d.round {
			d.mu.Unlock()
			continue
		}
		if d.good && time.Since(d.last.CheckedAt) < domainLookFresh {
			defer d.mu.Unlock()
			return d.last, nil
		}
		if d.busy == nil {
			d.busy = make(chan struct{})
			go s.runDomainLook(dep, round, d.busy)
		}
		busy := d.busy
		d.mu.Unlock()
		select {
		case <-ctx.Done():
			return domainLook{}, ctx.Err()
		case <-busy:
		}
	}
}

func (s *Server) runDomainLook(dep deployment, round int, done chan struct{}) {
	ctx, cancel := context.WithTimeout(context.Background(), domainLookLimit)
	defer cancel()
	look := s.examineDomain(ctx, dep)
	d := &s.domainWatch
	d.mu.Lock()
	defer d.mu.Unlock()
	defer close(done)
	d.busy = nil
	if round != d.round {
		return // the domain or the token changed meanwhile, so whoever waits looks again
	}
	d.last, d.good = look, true
	s.noteDomainTrouble(look)
}

func (s *Server) examineDomain(ctx context.Context, dep deployment) domainLook {
	look := domainLook{CheckedAt: time.Now().UTC()}
	var wait sync.WaitGroup
	part := func(work func()) {
		wait.Add(1)
		go func() {
			defer wait.Done()
			work()
		}()
	}
	part(func() { look.Certificate = s.lookAtCertificate(ctx, dep) })
	part(func() { look.Token = s.lookAtToken(ctx, dep) })
	part(func() { look.Door = s.lookAtDoor(ctx, dep) })
	wait.Wait()
	return look
}

// noteDomainTrouble keeps since when something is wrong, and says it in the log once.
// The caller holds the lock.
func (s *Server) noteDomainTrouble(look domainLook) {
	d := &s.domainWatch
	before := d.trouble
	now := domainTrouble{
		OpenSince: before.OpenSince, TokenRefusedSince: before.TokenRefusedSince,
		DoorKnown:        before.DoorKnown || look.Door != nil && look.Door.State != doorSilent,
		TokenKnown:       before.TokenKnown || look.Token == nil || look.Token.State != tokenUnknown,
		CertificateKnown: before.CertificateKnown || look.Certificate == nil || look.Certificate.State != certificateNoAnswer,
	}
	// Somebody who did not answer changes nothing about what was found before, and neither
	// does a door that nobody looks at, while a disconnect waits.
	if look.Door != nil && (look.Door.State == doorClosed || look.Door.State == doorUnknown) {
		now.OpenSince = time.Time{}
	} else if look.Door != nil && look.Door.State == doorOpen && now.OpenSince.IsZero() {
		now.OpenSince = look.CheckedAt
		s.log.Error("domain.door", slog.String("reason", "the console answers over its domain without the sign-in of Cloudflare"),
			slog.String("action", "see Domain & Network in the console"))
	}
	if look.Token == nil || look.Token.State != tokenUnknown && !look.Token.endsRenewal() {
		now.TokenRefusedSince = time.Time{}
	} else if look.Token.endsRenewal() && now.TokenRefusedSince.IsZero() {
		now.TokenRefusedSince = look.CheckedAt
		s.log.Warn("domain.token", slog.String("reason", "Cloudflare does not take the token any more"), slog.String("state", look.Token.State),
			slog.String("action", "replace it on Domain & Network, or the certificate is not renewed"))
	}
	if c := look.Certificate; c != nil {
		switch c.State {
		case certificateNoAnswer:
			now.CertificateUntil, now.CertificateEnding, now.CertificateWrong = before.CertificateUntil, before.CertificateEnding, before.CertificateWrong
		case certificateOther, certificateNoTLS:
			now.CertificateWrong = c.State
		case certificateValid, certificateOld, certificateEnding, certificateExpired:
			now.CertificateUntil = *c.NotAfter
			now.CertificateEnding = c.State == certificateExpired || c.endsSoon
		}
		if now.CertificateEnding && !before.CertificateEnding {
			s.log.Warn("domain.certificate", slog.String("reason", "the certificate of the databases ends soon, and no newer one is in use"),
				slog.Time("valid_until", now.CertificateUntil), slog.String("action", "see Domain & Network in the console"))
		}
		if now.CertificateWrong != "" && before.CertificateWrong == "" {
			s.log.Error("domain.certificate", slog.String("reason", "the databases show no certificate for the domain"), slog.String("state", c.State),
				slog.String("action", "see Domain & Network in the console"))
		}
	}
	d.trouble = now
}

// databasePort is one place where a program meets the certificate.
type databasePort struct {
	service string
	served  tlsops.Served
	err     error
}

func (s *Server) lookAtCertificate(ctx context.Context, dep deployment) *certificateLook {
	state := s.domainTLSMap(dep)["db"]
	if dep.DisconnectPending || state != "issued" && state != "certificate_prepared" {
		return nil
	}
	cfg := s.liveConfig()
	host := cfg.PostgresHost
	if host == "" || strings.HasPrefix(host, "/") { // a socket directory
		host = "127.0.0.1"
	}
	var ports []databasePort
	if cfg.PostgresPort != "" {
		ports = append(ports, databasePort{service: "postgres"})
		ports[0].served, ports[0].err = tlsops.ReadServed(ctx, net.JoinHostPort(host, cfg.PostgresPort), "postgres")
	}
	if cfg.PostgresPooledPort != "" {
		pooled := databasePort{service: "pgbouncer"}
		pooled.served, pooled.err = tlsops.ReadServed(ctx, net.JoinHostPort(host, cfg.PostgresPooledPort), "postgres")
		ports = append(ports, pooled)
	}
	result, _ := tlsops.RenewalFiles(s.cfg.TLSIssueResultFile)
	renewal, looked := tlsops.ReadRenewal(result)
	if !looked {
		renewal = tlsops.Renewal{}
	}
	look := judgeCertificate(time.Now().UTC(), dep.DBHostname, ports, renewal)
	if state == "certificate_prepared" && look.NotAfter == nil {
		return nil // no service of Redgres is meant to show it
	}
	if state == "certificate_prepared" && look.State == certificateOther {
		return nil
	}
	return look
}

// judgeCertificate says how the worst of the ports stands.
func judgeCertificate(now time.Time, name string, ports []databasePort, renewal tlsops.Renewal) *certificateLook {
	look := &certificateLook{State: certificateNoAnswer, Problem: renewalProblem(ports, renewal)}
	for _, port := range ports {
		state := certificateValid
		served := port.served
		switch {
		case errors.Is(port.err, tlsops.ErrNoTLS):
			state = certificateNoTLS
		case port.err != nil:
			continue
		case !served.Covers(name):
			state = certificateOther
		case now.After(served.NotAfter):
			state = certificateExpired
		case renewal.Until.After(served.NotAfter):
			state = certificateOld
		case served.EndsSoon(now):
			state = certificateEnding
		}
		if certificateRank[state] <= certificateRank[look.State] {
			continue
		}
		look.State, look.Service, look.NotAfter, look.RenewedUntil, look.endsSoon = state, port.service, nil, nil, false
		if port.err == nil {
			look.NotAfter, look.endsSoon = &served.NotAfter, served.EndsSoon(now)
			if state != certificateOther && renewal.Until.After(served.NotAfter) {
				look.RenewedUntil = &renewal.Until
			}
		}
	}
	return look
}

func renewalProblem(ports []databasePort, renewal tlsops.Renewal) *certificateProblem {
	try := func(what string, t tlsops.Try) *certificateProblem {
		problem := &certificateProblem{What: what, Code: string(t.Failed)}
		if !t.At.IsZero() {
			problem.At = &t.At
		}
		if !t.RetryAfter.IsZero() {
			problem.RetryAfter = &t.RetryAfter
		}
		return problem
	}
	switch {
	case renewal.Renewed.Failed != "":
		return try("renewal", renewal.Renewed)
	case renewal.CopyFailed != "":
		return &certificateProblem{What: "copy", Code: renewal.CopyFailed, At: &renewal.LookedAt}
	case renewal.Trial.Failed != "" && !renewedAfter(ports, renewal.Trial.At):
		return try("trial", renewal.Trial)
	}
	return nil
}

// renewedAfter reports whether a service shows a certificate that is younger than that. A
// renewal that worked says more than a trial that did not.
func renewedAfter(ports []databasePort, at time.Time) bool {
	for _, port := range ports {
		if port.err == nil && port.served.NotBefore.After(at) {
			return true
		}
	}
	return false
}

func (s *Server) lookAtToken(ctx context.Context, dep deployment) *tokenLook {
	if dep.DNSProvider == "manual" || dep.DisconnectRemoteDone {
		return nil
	}
	token, err := s.resolveCloudflareBearer(ctx)
	if err != nil {
		if s.domainCredentialKind() == "oauth" {
			return judgeToken(err)
		}
		return &tokenLook{State: tokenAbsent}
	}
	reach := dep.cloudflareReach()
	look := judgeToken(cloudflare.CheckToken(ctx, s.cloudflareClient(token), reach, false))
	if look.State != tokenWorks {
		return look
	}
	// After a sign-in with OAuth the certificate still depends on the token of before.
	if dns := s.certbotToken(); dns != "" && dns != token {
		reach.TunnelID, reach.AppID = "", ""
		return judgeToken(cloudflare.CheckToken(ctx, s.cloudflareClient(dns), reach, false))
	}
	return look
}

func judgeToken(err error) *tokenLook {
	var lacks *cloudflare.MissingRightError
	switch {
	case err == nil:
		return &tokenLook{State: tokenWorks}
	case errors.Is(err, cloudflare.ErrTokenRefused):
		return &tokenLook{State: tokenRefused}
	case errors.Is(err, cloudflare.ErrTokenZone):
		return &tokenLook{State: tokenWrongZone}
	case errors.As(err, &lacks):
		return &tokenLook{State: tokenLacksRight, Right: lacks.Right}
	}
	return &tokenLook{State: tokenUnknown}
}

// certbotToken is the token that renews the certificate, or "" when there is none.
func (s *Server) certbotToken() string {
	if s.cfg.CertbotDNSCredentialsFile == "" {
		return ""
	}
	raw, err := securefile.ReadRegular(s.cfg.CertbotDNSCredentialsFile, nil)
	if err != nil {
		return ""
	}
	_, token, _ := strings.Cut(string(raw), "=")
	return strings.TrimSpace(token)
}

// cloudflareReach is what a token must be able to work with to keep this domain going.
func (d deployment) cloudflareReach() cloudflare.Reach {
	reach := cloudflare.Reach{ZoneID: d.ZoneID, ZoneName: d.ZoneName, AccountID: d.AccountID, TunnelID: d.TunnelID, AppID: d.AccessAppID}
	for _, rec := range d.Records {
		reach.RecordIDs = append(reach.RecordIDs, rec.ID)
	}
	return reach
}

func (s *Server) lookAtDoor(ctx context.Context, dep deployment) *doorLook {
	host := strings.ToLower(strings.TrimSpace(dep.consoleHostname()))
	if dep.DisconnectPending || !validHostname(host) {
		return nil
	}
	return &doorLook{State: askDoor(ctx, s.door, host)}
}
