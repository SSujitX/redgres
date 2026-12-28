package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/cloudflare"
	"github.com/SSujitX/redgres/internal/tlsops"
)

// tokenCheckLimit bounds the questions about a new token, while the owner waits.
const tokenCheckLimit = 30 * time.Second

// handleDomainTokenSet stores the Cloudflare token, for the first time or in place of
// one that ended. It asks Cloudflare first, so a mistyped token never replaces one that
// works. Once a domain is connected the token keeps its certificate alive, so replacing
// it needs the owner password.
func (s *Server) handleDomainTokenSet(w http.ResponseWriter, r *http.Request) {
	if s.cfg.CloudflareTokenFile == "" {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, missingSetting("REDGRES_CLOUDFLARE_TOKEN_FILE"))
		return
	}
	var body struct {
		Token         string `json:"token"`
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	token := strings.TrimSpace(body.Token)
	if token == "" || len(token) > 512 || strings.ContainsAny(token, " \t\r\n=") {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "That is not a token. Copy the whole line that Cloudflare shows after the token is made", map[string]string{"token": "invalid"})
		return
	}
	dep, err := (domainStore{s.db}).Get(r.Context())
	connected := err == nil
	if err != nil && !errors.Is(err, errNoDeployment) {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	host, meta := "", map[string]any{"configured": false}
	if connected {
		if dep.DNSProvider == "manual" {
			s.writeError(w, r, http.StatusConflict, CodeConflict, manualDomainMessage+", so Redgres uses no Cloudflare token for it")
			return
		}
		host, meta["replaced"] = dep.consoleHostname(), true
		if !s.reauthenticate(w, r, body.OwnerPassword, "domain.token.set", host, meta) {
			return
		}
	}
	ctx, cancel := detached(r, tokenCheckLimit)
	defer cancel()
	if failure := s.checkNewToken(ctx, r, token, dep, connected); failure != nil {
		_ = s.auditDomain(r, "domain.token.set", host, "failure", meta)
		s.writeDomainFailure(w, r, failure)
		return
	}
	if err := s.storeToken(token, connected); err != nil {
		s.log.Error("domain.token.set", slog.String("request_id", requestID(r)), slog.String("error", err.Error()))
		_ = s.auditDomain(r, "domain.token.set", host, "failure", meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, tokenStorageMessage)
		return
	}
	meta["configured"] = true
	if err := s.auditDomain(r, "domain.token.set", host, "success", meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	// The stored OAuth grant would otherwise keep winning over the token the
	// owner just pasted, which is how a revoked grant is replaced.
	if s.cfg.CloudflareOAuthTokenFile != "" {
		ctx, cancel := detached(r, 10*time.Second)
		s.revokeOAuthIfPresent(ctx)
		cancel()
		_ = os.Remove(s.cfg.CloudflareOAuthTokenFile)
	}
	if connected && !dep.DisconnectPending && s.cfg.TLSIssueRequestFile != "" && s.cfg.TLSIssueResultFile != "" {
		trial := &tokenTrial{s: s, lease: domainLeaseFrom(r), requestID: requestID(r)}
		if trial.start() {
			s.writeJSON(w, r, http.StatusAccepted, map[string]any{"ok": true, "status": "in_progress", "request_id": requestID(r)})
			return
		}
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "request_id": requestID(r)})
}

// checkNewToken asks Cloudflare for everything that the token is needed for. Before a
// domain is connected that is only whether the token is one and reaches any domain.
func (s *Server) checkNewToken(ctx context.Context, r *http.Request, token string, dep deployment, connected bool) *domainFailure {
	client := s.cloudflareClient(token)
	refuse := func(message, field string) *domainFailure {
		return &domainFailure{status: http.StatusBadRequest, code: CodeValidationError, message: message, fields: map[string]string{"token": field}}
	}
	var err error
	if connected && !dep.DisconnectRemoteDone {
		err = cloudflare.CheckToken(ctx, client, dep.cloudflareReach(), true)
	} else {
		var zones []cloudflare.Zone
		zones, err = client.Zones(ctx)
		if err == nil && len(zones) == 0 {
			return refuse(tokenNoZoneMessage, tokenWrongZone)
		}
		if cloudflare.TokenRefused(err) {
			err = cloudflare.ErrTokenRefused
		}
	}
	switch look := judgeToken(err); look.State {
	case tokenWorks:
		return nil
	case tokenRefused:
		return refuse(tokenRefusedMessage, look.State)
	case tokenWrongZone:
		return refuse("This token does not reach "+dep.ZoneName+". Make one with the link on this page, and choose "+dep.ZoneName+" under Zone Resources", look.State)
	case tokenLacksRight:
		return refuse("This token lacks a right: "+look.Right+". Add it to the token at Cloudflare, or make a new one with the link on this page", look.State)
	}
	s.cfFailure(r, err) // says in the log what came back
	return &domainFailure{status: http.StatusServiceUnavailable, code: CodeDependencyUnavailable, message: tokenNoAnswerMessage}
}

// storeToken puts the token where the console reads it and, once a domain is connected,
// where the root job takes it for certbot.
func (s *Server) storeToken(token string, connected bool) error {
	if err := writeTokenFile(s.cfg.CloudflareTokenFile, token); err != nil {
		return err
	}
	if !connected || s.cfg.CertbotDNSCredentialsFile == "" {
		return nil
	}
	return tlsops.WriteCloudflareDNSCredentials(s.cfg.CertbotDNSCredentialsFile, token)
}

// tokenTrial hands a new token to the root job, which tries a renewal with it at the test
// server of Let's Encrypt. That has its own limits, and no certificate changes. It
// outlives the request and holds the domain lock meanwhile.
type tokenTrial struct {
	s         *Server
	lease     *domainLease
	requestID string
}

func (t *tokenTrial) start() bool {
	id, err := newRequestID()
	if err == nil {
		err = tlsops.WriteNewTokenRequest(t.s.cfg.TLSIssueRequestFile, id)
	}
	if err != nil {
		// The token is checked and stored. The hourly look of the root job finds it, takes
		// it over and tries it.
		t.s.log.Error("domain.token.trial", slog.String("request_id", t.requestID), slog.String("error", err.Error()))
		return false
	}
	t.s.beginDomainActivity("token", "try_renewal")
	t.lease.detached = true
	go t.run(id)
	return true
}

func (t *tokenTrial) run(id string) {
	ctx, cancel := context.WithTimeout(context.Background(), t.s.domainTimeouts.tlsIssue)
	defer cancel()
	ok := false
	defer t.lease.release(func() {
		if ok {
			t.s.domainActivity.Succeed()
		} else {
			t.s.domainActivity.FailCurrent()
		}
	})
	renewal, err := t.s.waitRenewal(ctx, id)
	failed := renewal.Trial.Failed
	if err != nil {
		failed = tlsops.IssueFailureDependency
	}
	if ok = failed == ""; !ok {
		t.s.domainActivity.SetFailure("try_renewal", string(failed), resultTimeText(renewal.Trial.RetryAfter))
		t.s.log.Warn("domain.token.trial", slog.String("request_id", t.requestID), slog.String("failure_code", string(failed)))
	}
}

// waitRenewal waits until the root job answered the request with this id, or until ctx ends.
// While that job works, with a renewal of its own or already with this request, it waits on.
// After that work the job gets one more round: it takes the queued request next, or it is
// just writing its answer.
func (s *Server) waitRenewal(ctx context.Context, id string) (tlsops.Renewal, error) {
	path, _ := tlsops.RenewalFiles(s.cfg.TLSIssueResultFile)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	limit := ctx.Done()
	var again <-chan time.Time
	worked := false
	last := time.Now().Add(s.domainTimeouts.tlsIssue + 2*hostTLSMaxAge)
	for {
		if renewal, ok := tlsops.ReadRenewal(path); ok && renewal.Answer == id {
			return renewal, nil
		}
		select {
		case <-ticker.C:
			continue
		case <-limit:
			limit = nil
		case <-again:
		}
		if works := s.hostTLSBusy(); (works || worked) && time.Now().Before(last) {
			worked = works
			again = time.After(s.domainTimeouts.tlsClaim)
			continue
		}
		if renewal, ok := tlsops.ReadRenewal(path); ok && renewal.Answer == id {
			return renewal, nil
		}
		// Nobody claimed the request. Left in place it would block every later domain
		// change. A claimed request is gone already.
		_ = os.Remove(s.cfg.TLSIssueRequestFile)
		return tlsops.Renewal{}, ctx.Err()
	}
}

func resultTimeText(at time.Time) string {
	if at.IsZero() {
		return ""
	}
	return at.Format(time.RFC3339)
}
