package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

const domainBusyMessage = "Another change of the domain is still under way. Wait until it is done, then try again"

type ctxDomainLeaseKey struct{}

// domainLease is the held domain mutation lock. A handler whose work outlives
// the request detaches it and calls release itself.
type domainLease struct {
	s        *Server
	detached bool
}

// release runs finish and frees the lock in one step, so a client that sees the
// finished activity can immediately start the next mutation. What was found before
// about the domain may not be true any more.
func (l *domainLease) release(finish func()) {
	l.s.domainMutationMu.Lock()
	defer l.s.domainMutationMu.Unlock()
	defer func() { l.s.domainMutationActive = false }()
	l.s.domainWatch.forget()
	if finish != nil {
		finish()
	}
}

func domainLeaseFrom(r *http.Request) *domainLease {
	lease, _ := r.Context().Value(ctxDomainLeaseKey{}).(*domainLease)
	return lease
}

// acquireDomainMutation takes the lock or returns why it is not available.
func (s *Server) acquireDomainMutation(ctx context.Context, disconnecting, allowPendingDisconnect bool) (*domainLease, string) {
	if !disconnecting {
		if !allowPendingDisconnect && s.db != nil {
			if dep, err := (domainStore{s.db}).Get(ctx); err == nil && dep.DisconnectPending {
				return nil, "The disconnect is not finished yet. Finish it first"
			}
		}
		for _, path := range s.hostTLSRequestFiles() {
			info, err := os.Lstat(path)
			if err != nil || !info.Mode().IsRegular() {
				continue
			}
			if time.Since(info.ModTime()) <= hostTLSMaxAge {
				return nil, domainBusyMessage
			}
			// Nobody answers it any more. Only the queued request is the app's own
			// file; the helper cleans up its claim itself.
			if path == s.cfg.TLSIssueRequestFile && os.Remove(path) == nil {
				s.log.Warn("domain.tls.request_abandoned", slog.String("path", path))
			}
		}
	}
	s.domainMutationMu.Lock()
	defer s.domainMutationMu.Unlock()
	if s.domainMutationActive {
		return nil, domainBusyMessage
	}
	s.domainMutationActive = true
	return &domainLease{s: s}, ""
}

func (s *Server) serializeDomainMutation(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		disconnecting := r.Method == http.MethodDelete && r.URL.Path == "/api/v1/domain"
		// A pending disconnect may be waiting for exactly this: a working token.
		storingToken := r.Method == http.MethodPost && r.URL.Path == "/api/v1/domain/token"
		lease, busy := s.acquireDomainMutation(r.Context(), disconnecting, storingToken)
		if lease == nil {
			s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, busy)
			return
		}
		defer func() {
			if !lease.detached {
				lease.release(nil)
			}
		}()
		next.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), ctxDomainLeaseKey{}, lease)))
	})
}

// hostTLSRequestFiles are the queued request and the root helper's claim on it.
func (s *Server) hostTLSRequestFiles() []string {
	var out []string
	if s.cfg.TLSIssueRequestFile != "" {
		out = append(out, s.cfg.TLSIssueRequestFile)
	}
	if s.cfg.TLSIssueResultFile != "" {
		out = append(out, filepath.Join(filepath.Dir(s.cfg.TLSIssueResultFile), "active.request"))
	}
	return out
}

type hostTLSState int

const (
	hostTLSIdle hostTLSState = iota
	hostTLSRunning
	hostTLSAbandoned
)

// hostTLSMaxAge is well above a helper run (DNS propagation plus ACME). An older
// request means the helper is not there to answer it.
const hostTLSMaxAge = 15 * time.Minute

// hostTLS derives the helper state from its files only, so it is also correct
// after the application restarted during an issue.
func (s *Server) hostTLS() hostTLSState {
	var resultAt time.Time
	if info, err := os.Stat(s.cfg.TLSIssueResultFile); err == nil {
		resultAt = info.ModTime()
	}
	state := hostTLSIdle
	for _, path := range s.hostTLSRequestFiles() {
		info, err := os.Lstat(path)
		if err != nil || !info.Mode().IsRegular() || !resultAt.Before(info.ModTime()) {
			continue
		}
		if time.Since(info.ModTime()) <= hostTLSMaxAge {
			return hostTLSRunning
		}
		state = hostTLSAbandoned
	}
	return state
}
