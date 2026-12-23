package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/pgaccess"
)

const (
	accessAction = "postgres.access"

	accessNoAnswer    = "no_answer"
	accessUnavailable = "Redgres did not install this PostgreSQL, so it does not change who may connect to it."
	accessRunning     = "The last change is still being made. Try again in a moment."
	accessUnwritten   = "The change could not be given to the server. Nothing was changed."

	certificateSelfSigned = "self_signed"
	certificateTrusted    = "trusted"
)

// accessTimes bounds how long the root job may take before the console says that
// it did not answer.
type accessTimes struct{ answer, poll time.Duration }

var defaultAccessTimes = accessTimes{answer: 2 * time.Minute, poll: time.Second}

type postgresAccess struct {
	Available        bool     `json:"available"`
	Open             bool     `json:"open"`
	Applying         bool     `json:"applying"`
	Failed           string   `json:"failed"`
	Address          string   `json:"address"`
	SuggestedAddress string   `json:"suggested_address"`
	Sources          []string `json:"sources"`
	DirectPort       string   `json:"direct_port"`
	PooledPort       string   `json:"pooled_port"`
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
		Failed:           result.Failed,
		SuggestedAddress: s.suggestedAddress(r.Context()),
		Sources:          result.Sources,
		DirectPort:       cfg.PostgresPort,
		PooledPort:       cfg.PostgresPooledPort,
		Certificate:      certificateSelfSigned,
		YourAddress:      visitorAddress(r),
	}
	if state.Sources == nil {
		state.Sources = []string{}
	}
	if result.Open {
		state.Address = s.openAddress(r.Context(), result)
	}
	if s.databaseHostname(r.Context()) != "" {
		state.Certificate = certificateTrusted
	}
	asked, at, err := pgaccess.ReadRequest(s.accessRequestFile)
	if err != nil {
		return postgresAccess{}, err
	}
	if asked.ID != "" && asked.ID != result.ID {
		state.Applying = time.Since(at) < s.accessTimes.answer
		state.Failed = ""
		if !state.Applying {
			state.Failed = accessNoAnswer
		}
	}
	return state, nil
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
	id := make([]byte, 16)
	_, _ = rand.Read(id) // never fails
	asked, err := pgaccess.Request{ID: hex.EncodeToString(id), Open: *body.Open, Host: body.Address, Sources: body.Sources}.Normalize()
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
	entry := accessAudit{s: s, actor: sessionFrom(r).Username, requestID: requestID(r), clientIP: requestClientIP(r), target: "closed", meta: map[string]any{}}
	if asked.Open {
		entry.target = "open"
		entry.meta = map[string]any{"address": asked.Host, "sources": auditSources(asked.Sources)}
		if !s.reauthenticate(w, r, body.OwnerPassword, accessAction, entry.target, entry.meta) {
			return
		}
	}
	if err := entry.record("started"); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if err := pgaccess.WriteRequest(s.accessRequestFile, asked); err != nil {
		_ = entry.record("failure")
		s.writeAccessError(w, r, err, accessUnwritten)
		return
	}
	go entry.finish(asked.ID)
	state.Applying, state.Failed = true, ""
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

// auditSources fits the list into one audit value.
func auditSources(sources []string) string {
	const room = 200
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

type accessAudit struct {
	s                                  *Server
	actor, target, requestID, clientIP string
	meta                               map[string]any
}

func (a accessAudit) record(outcome string) error {
	return a.s.audit.Record(a.actor, accessAction, a.target, outcome, a.requestID, a.clientIP, a.meta)
}

// finish waits for the job and records how it ended.
func (a accessAudit) finish(id string) {
	outcome := "failure"
	for deadline := time.Now().Add(a.s.accessTimes.answer); time.Now().Before(deadline); time.Sleep(a.s.accessTimes.poll) {
		if result, err := pgaccess.ReadResult(a.s.accessResultFile); err == nil && result.ID == id {
			if result.Failed == "" {
				outcome = "success"
			}
			break
		}
	}
	if err := a.record(outcome); err != nil && !errors.Is(err, os.ErrClosed) {
		a.s.log.Error("audit", slog.String("action", accessAction), slog.String("error", err.Error()), slog.String("request_id", a.requestID))
	}
}
