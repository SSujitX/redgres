package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/SSujitX/redgres/internal/cloudflare"
	"github.com/SSujitX/redgres/internal/config"
)

// domainTimeouts bounds server-owned Domain work. Work and cleanup of one
// request together stay below 90 seconds so longRequest can still deliver the
// outcome.
type domainTimeouts struct {
	work       time.Duration // Cloudflare changes of apply and access-policy
	cleanup    time.Duration // compensation after a failure
	disconnect time.Duration
	tlsIssue   time.Duration
	tlsClaim   time.Duration // the root helper takes a queued cleanup request
	ufwWait    time.Duration
}

var defaultDomainTimeouts = domainTimeouts{
	work:       55 * time.Second,
	cleanup:    30 * time.Second,
	disconnect: 80 * time.Second,
	tlsIssue:   5 * time.Minute,
	tlsClaim:   10 * time.Second,
	ufwWait:    8 * time.Second,
}

// detached returns a context that keeps running when the browser goes away.
// Half-applied Cloudflare or bootstrap changes are worse than finishing them.
func detached(r *http.Request, timeout time.Duration) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(r.Context()), timeout)
}

// liveConfig is a consistent copy of the configuration. Domain apply and
// confirm-reachable change a few fields while other requests are served.
func (s *Server) liveConfig() config.Config {
	s.cfgMu.RLock()
	defer s.cfgMu.RUnlock()
	return s.cfg
}

func (s *Server) updateConfig(change func(*config.Config)) {
	s.cfgMu.Lock()
	defer s.cfgMu.Unlock()
	change(&s.cfg)
}

func (s *Server) auditDomain(r *http.Request, action, target, outcome string, metadata map[string]any) error {
	return s.audit.Record(sessionFrom(r).Username, action, target, outcome, requestID(r), requestClientIP(r), metadata)
}

type domainFailure struct {
	status  int
	code    string
	message string
	fields  map[string]string
}

func (s *Server) writeDomainFailure(w http.ResponseWriter, r *http.Request, f *domainFailure) {
	s.writeErrorFields(w, r, f.status, f.code, f.message, f.fields)
}

// leftover is a Cloudflare resource that could not be cleaned up. IDs are not
// secrets, but they stay in the server log.
type leftover struct {
	kind     string
	id       string
	hostname string
}

func (s *Server) logLeftovers(r *http.Request, action string, left []leftover) {
	for _, item := range left {
		s.log.Error("domain.leftovers",
			slog.String("request_id", requestID(r)),
			slog.String("action", action),
			slog.String("kind", item.kind),
			slog.String("id", item.id),
			slog.String("hostname", item.hostname),
		)
	}
}

const (
	cfDeleteAttempts       = 3
	cfDeleteAttemptTimeout = 10 * time.Second
	cfDeleteBackoff        = 250 * time.Millisecond
)

// deleteCF runs an idempotent delete. A missing resource counts as deleted and a
// transient failure is retried a little.
func deleteCF(ctx context.Context, op func(context.Context) error) error {
	var err error
	for attempt := 1; ; attempt++ {
		attemptCtx, cancel := context.WithTimeout(ctx, cfDeleteAttemptTimeout)
		err = op(attemptCtx)
		cancel()
		if err == nil || errors.Is(err, cloudflare.ErrNotFound) {
			return nil
		}
		if attempt == cfDeleteAttempts || !transientCF(err) {
			return err
		}
		select {
		case <-ctx.Done():
			return err
		case <-time.After(time.Duration(attempt) * cfDeleteBackoff):
		}
	}
}

func deleteCFTunnel(ctx context.Context, client cloudflare.Client, accountID, tunnelID string) error {
	err := deleteCF(ctx, func(ctx context.Context) error { return client.DeleteTunnel(ctx, accountID, tunnelID) })
	if err != nil && errors.Is(client.VerifyTunnel(ctx, accountID, tunnelID), cloudflare.ErrNotFound) {
		return nil
	}
	return err
}

func transientCF(err error) bool {
	var apiErr *cloudflare.APIError
	if errors.As(err, &apiErr) {
		return apiErr.StatusCode >= 500 || apiErr.StatusCode == http.StatusTooManyRequests || apiErr.StatusCode == http.StatusRequestTimeout
	}
	return !errors.Is(err, cloudflare.ErrResourceExists) && !errors.Is(err, cloudflare.ErrTunnelNameInUse)
}

// createOutcomeUnknown reports a create that may have taken effect although the
// caller never learned the new id.
func createOutcomeUnknown(err error) bool {
	return !errors.Is(err, cloudflare.ErrNotFound) && transientCF(err)
}

func unauthorizedCF(err error) bool {
	var apiErr *cloudflare.APIError
	return errors.As(err, &apiErr) && (apiErr.StatusCode == http.StatusUnauthorized || apiErr.StatusCode == http.StatusForbidden)
}
