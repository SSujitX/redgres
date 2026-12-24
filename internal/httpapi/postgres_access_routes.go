package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/pgaccess"
)

const (
	accessAction = "postgres.access"

	accessNoAnswer    = audit.NoAnswer
	accessUnavailable = "Redgres did not install this PostgreSQL, so it does not change who may connect to it."
	accessRunning     = "The last change is still being made. Try again in a moment."
	accessUnwritten   = "The change could not be given to the server. Nothing was changed."

	accessClosedItself = "closed by Redgres itself"

	askedOpen  = "open"
	askedClose = "close"

	// accessRenewal is how old the rules may get. The job renews them every hour, so two
	// runs did not.
	accessRenewal = 2*time.Hour + 15*time.Minute

	certificateSelfSigned = "self_signed"
	certificateTrusted    = "trusted"
)

// accessTimes bounds how long the root job may take before the console says that
// it did not answer.
type accessTimes struct{ answer, poll time.Duration }

var defaultAccessTimes = accessTimes{answer: pgaccess.RequestLife, poll: time.Second}

type postgresAccess struct {
	Available        bool     `json:"available"`
	Open             bool     `json:"open"`
	Applying         bool     `json:"applying"`
	Asked            string   `json:"asked"` // what the last request wanted; empty when there was none
	Failed           string   `json:"failed"`
	ClosedBecause    string   `json:"closed_because"`    // why Redgres closed it by itself; empty when it did not
	NotRenewedSince  string   `json:"not_renewed_since"` // how old the rules are, once the job has missed two runs
	Address          string   `json:"address"`
	SuggestedAddress string   `json:"suggested_address"`
	Sources          []string `json:"sources"`
	DirectPort       string   `json:"direct_port"`
	PooledPort       string   `json:"pooled_port"`
	Firewall         string   `json:"firewall"`
	Certificate      string   `json:"certificate"`
	YourAddress      string   `json:"your_address"`
}

type postgresAccessBody struct {
	Access    postgresAccess `json:"access"`
	RequestID string         `json:"request_id"`
}

// postgresAccessState reads what is in force from the job, and from the request
// of the console whether the job still owes an answer.
func (s *Server) postgresAccessState(r *http.Request) (postgresAccess, error) {
	result, err := pgaccess.ReadResult(s.accessResultFile)
	if err != nil {
		return postgresAccess{}, err
	}
	cfg := s.liveConfig()
	state := postgresAccess{
		// The installer lets the job write a first result.
		Available:        !result.At.IsZero() && result.Failed != pgaccess.ReasonNotManaged,
		Open:             result.Open,
		Asked:            accessAsked(!result.Closing),
		Failed:           result.Failed,
		ClosedBecause:    result.Because,
		SuggestedAddress: s.suggestedAddress(r.Context()),
		Sources:          result.Sources,
		DirectPort:       cfg.PostgresPort,
		PooledPort:       cfg.PostgresPooledPort,
		Firewall:         result.Firewall,
		Certificate:      certificateSelfSigned,
		YourAddress:      visitorAddress(r),
	}
	if result.ID == "" {
		state.Asked = ""
	}
	if state.Sources == nil {
		state.Sources = []string{}
	}
	if result.Open {
		state.Address = s.openAddress(r.Context(), result)
		if !result.Renewed.IsZero() && time.Since(result.Renewed) > accessRenewal {
			state.NotRenewedSince = result.Renewed.UTC().Format(time.RFC3339)
		}
	}
	if s.databaseHostname(r.Context()) != "" {
		state.Certificate = certificateTrusted
	}
	asked, err := pgaccess.ReadRequest(s.accessRequestFile)
	if err != nil {
		// The job ignores it too, and it must not stand in the way of closing.
		s.log.Warn("postgres access request", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
	}
	if asked.ID != "" && asked.ID != result.ID {
		state.Asked = accessAsked(asked.Open)
		state.Applying = asked.Waits(s.accessTimes.answer)
		state.Failed = ""
		if !state.Applying {
			state.Failed = accessNoAnswer
		}
	}
	return state, nil
}

func accessAsked(open bool) string {
	if open {
		return askedOpen
	}
	return askedClose
}

// suggestedAddress is what other computers most likely call this server.
func (s *Server) suggestedAddress(ctx context.Context) string {
	if name := s.databaseHostname(ctx); name != "" {
		return name
	}
	if dep, err := (domainStore{s.db}).Get(ctx); err == nil && dep.OriginIP != "" {
		return dep.OriginIP
	}
	// The setup address is the public IP of the server. Behind a domain the
	// console has another address than the database.
	if base, err := url.Parse(s.liveConfig().BaseURL); err == nil {
		if _, err := netip.ParseAddr(base.Hostname()); err == nil {
			if host, err := pgaccess.NormalizeHost(base.Hostname()); err == nil {
				return host
			}
		}
	}
	return ""
}

func visitorAddress(r *http.Request) string {
	addr, err := netip.ParseAddr(requestClientIP(r))
	if err != nil || addr.Unmap().IsLoopback() {
		return ""
	}
	return addr.Unmap().WithZone("").String()
}

func (s *Server) handlePostgresAccess(w http.ResponseWriter, r *http.Request) {
	state, err := s.postgresAccessState(r)
	if err != nil {
		s.writeAccessError(w, r, err, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, postgresAccessBody{Access: state, RequestID: requestID(r)})
}

// handlePostgresAccessSet asks for the owner password to let others in. Closing
// only makes the server safer, so it needs none.
func (s *Server) handlePostgresAccessSet(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Open          *bool    `json:"open"`
		Address       string   `json:"address"`
		Sources       []string `json:"sources"`
		OwnerPassword string   `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if body.Open == nil {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Say whether other computers may connect", map[string]string{"open": "required"})
		return
	}
	// The ID of this HTTP request goes to the job and back, so the answer names the
	// audit event it belongs to.
	asked, err := pgaccess.Request{ID: requestID(r), Open: *body.Open, Host: body.Address, Sources: body.Sources}.Normalize()
	if err != nil {
		s.writeAccessInvalid(w, r, err)
		return
	}
	// Held until the request is written: two of them must not overtake each other.
	s.accessMu.Lock()
	defer s.accessMu.Unlock()
	state, err := s.postgresAccessState(r)
	switch {
	case err != nil:
		s.writeAccessError(w, r, err, storageUnavailable)
		return
	case !state.Available:
		s.writeError(w, r, http.StatusConflict, CodeConflict, accessUnavailable)
		return
	case state.Applying:
		s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, accessRunning)
		return
	}
	target, meta := accessTarget(asked), map[string]any{}
	if asked.Open {
		meta = map[string]any{"address": asked.Host, "sources": auditSources(asked.Sources)}
		if !s.reauthenticate(w, r, body.OwnerPassword, accessAction, target, meta) {
			return
		}
	}
	// Before the files forget how the request before this one ended.
	if ends, ok := s.accessEnds(); ok {
		if err := s.auditAccessEnds(ends); err != nil {
			s.log.Error("audit", slog.String("action", accessAction), slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
		}
	}
	if err := s.audit.Record(sessionFrom(r).Username, accessAction, target, "started", asked.ID, requestClientIP(r), meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if err := pgaccess.WriteRequest(s.accessRequestFile, asked); err != nil {
		_ = s.audit.End(accessAction, asked.ID, "failure")
		s.writeAccessError(w, r, err, accessUnwritten)
		return
	}
	state.Applying, state.Asked, state.Failed = true, accessAsked(asked.Open), ""
	s.writeJSON(w, r, http.StatusAccepted, postgresAccessBody{Access: state, RequestID: requestID(r)})
}

func (s *Server) writeAccessError(w http.ResponseWriter, r *http.Request, err error, message string) {
	s.log.Error("postgres access", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
	s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, message)
}

func (s *Server) writeAccessInvalid(w http.ResponseWriter, r *http.Request, err error) {
	field, code, message := "sources", "invalid", "Enter IP addresses or networks, such as 203.0.113.7 or 10.0.0.0/8"
	switch {
	case errors.Is(err, pgaccess.ErrInvalidHost):
		field, message = "address", "Enter the public IP address or the host name of this server"
	case errors.Is(err, pgaccess.ErrNoSources):
		code, message = "required", "Say who may connect"
	case errors.Is(err, pgaccess.ErrTooManySources):
		code, message = "too_many", fmt.Sprintf("Enter at most %d addresses. A network such as 10.0.0.0/8 stands for many.", pgaccess.MaxSources)
	}
	s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, message, map[string]string{field: code})
}

// accessTarget says in the audit log what was asked for. The Audit page shows it as
// it is.
func accessTarget(asked pgaccess.Request) string {
	switch {
	case !asked.Open:
		return "closed"
	case pgaccess.EveryAddress(asked.Sources):
		return "open to every address"
	}
	target := asked.Sources[0]
	if prefix, err := netip.ParsePrefix(target); err == nil && prefix.IsSingleIP() {
		target = prefix.Addr().String()
	}
	target = "open to " + target
	if more := len(asked.Sources) - 1; more > 0 {
		target += fmt.Sprintf(" and %d more", more)
	}
	return target
}

// auditSources fits the list into one audit value.
func auditSources(sources []string) string {
	const room = 1000
	var b strings.Builder
	for i, source := range sources {
		if b.Len()+len(source) > room {
			fmt.Fprintf(&b, " and %d more", len(sources)-i)
			break
		}
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(source)
	}
	return b.String()
}

// accessEnds is what the files of the console and the job say about the requests.
type accessEnds struct {
	answered, outcome string // the request that the job answered last
	because           string // why the job closed the server by itself after that
	closedAt          time.Time
	asked             string // the last request of the console
	waits             bool   // the job may still answer it in time
}

// accessEnds needs accessMu, like auditAccessEnds: a request that is recorded and
// not written yet would count as one without an answer.
func (s *Server) accessEnds() (ends accessEnds, ok bool) {
	result, err := pgaccess.ReadResult(s.accessResultFile)
	if err != nil {
		return ends, false
	}
	ends.answered, ends.outcome = result.ID, "success"
	if result.Failed != "" {
		ends.outcome = "failure"
	}
	if result.Because != "" {
		ends.because, ends.closedAt = result.Because, result.At
	}
	if asked, err := pgaccess.ReadRequest(s.accessRequestFile); err == nil {
		ends.asked, ends.waits = asked.ID, asked.ID != result.ID && asked.Waits(s.accessTimes.answer)
	}
	return ends, true
}

func (s *Server) auditAccessEnds(ends accessEnds) error {
	waiting := ""
	if ends.waits {
		waiting = ends.asked
	}
	if ends.because == "" {
		return errors.Join(
			s.audit.End(accessAction, ends.answered, ends.outcome),
			s.audit.EndUnanswered(accessAction, waiting),
		)
	}
	// The outcome is the one of this closing. How the request before it ended was
	// recorded then, or nobody knows it any more.
	err := s.audit.EndUnanswered(accessAction, waiting)
	// The result can stay for longer than the audit log keeps the event.
	if time.Since(ends.closedAt) < 24*time.Hour {
		err = errors.Join(err, s.audit.RecordOnce("redgres", accessAction, accessClosedItself, ends.outcome, ends.answered, "", map[string]any{"reason": ends.because}))
	}
	return err
}

// KeepAccessAudited records how each request ended, until ctx ends. It goes by the
// files and the audit log alone, so an answer after the waiting time or a restart
// in between does not matter.
func (s *Server) KeepAccessAudited(ctx context.Context) {
	ticker := time.NewTicker(s.accessTimes.poll)
	defer ticker.Stop()
	var recorded accessEnds
	failing := false
	for {
		s.accessMu.Lock()
		if ends, ok := s.accessEnds(); ok && ends != recorded {
			err := s.auditAccessEnds(ends)
			if err == nil {
				recorded = ends
			} else if !failing && ctx.Err() == nil {
				s.log.Error("audit", slog.String("action", accessAction), slog.String("error", err.Error()))
			}
			failing = err != nil
		}
		s.accessMu.Unlock()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
