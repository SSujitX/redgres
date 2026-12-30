package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

// Every call that is no GET leaves an audit event (PLAT-002). A handler writes its own,
// because it knows what it did. What it refuses or cannot do without a word, recordFailures
// writes down for it.

// auditNote is what the event that recordFailures writes says besides who and what.
type auditNote struct {
	target  string
	outcome string
	meta    map[string]any
}

type ctxAuditNote struct{}

// callIsAbout names what a call is about, for the event of its failure. Only names that were
// checked belong here: a password that somebody typed into the wrong field must not get into
// the log.
func callIsAbout(r *http.Request, target string, meta map[string]any) {
	if note, ok := r.Context().Value(ctxAuditNote{}).(*auditNote); ok {
		note.target, note.meta = target, meta
	}
}

// recordCall writes the event of a call. When an end cannot be written, for example because
// another process writes just then, recordFailures tries the same event once more: what was
// changed must not stand there as a failure. Without its start nothing is changed.
func (s *Server) recordCall(r *http.Request, action, target, outcome string, meta map[string]any) error {
	err := s.audit.Record(actorFrom(r), action, target, outcome, requestID(r), requestClientIP(r), meta)
	if note, ok := r.Context().Value(ctxAuditNote{}).(*auditNote); ok && err != nil && outcome != "started" {
		*note = auditNote{target: target, outcome: outcome, meta: meta}
	}
	return err
}

// howItFailed is the outcome of a change that came back with an error. When PostgreSQL or
// Redis did not say how it ended, nobody knows whether it was made.
func howItFailed(err error) string {
	if errors.As(err, new(postgresadmin.OutcomeUnknown)) || errors.Is(err, redisadmin.ErrOutcomeUnknown) {
		return audit.NoAnswer
	}
	return "failure"
}

// callFailed says for the event of this failure what came back.
func callFailed(r *http.Request, err error) {
	if note, ok := r.Context().Value(ctxAuditNote{}).(*auditNote); ok {
		note.outcome = howItFailed(err)
	}
}

func (s *Server) recordFailures(action string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			note := &auditNote{target: nameInPath(r), outcome: "failure"}
			r = r.WithContext(context.WithValue(r.Context(), ctxAuditNote{}, note))
			answer := &answerStatus{ResponseWriter: w, status: http.StatusInternalServerError} // of a handler that panics
			defer func() {
				if answer.status < http.StatusBadRequest {
					return
				}
				recorded, err := s.audit.Recorded(requestID(r))
				if err == nil && !recorded {
					err = s.recordCall(r, action, note.target, note.outcome, note.meta)
				}
				if err != nil { // then this line is all that is left of it
					s.log.Error("audit", slog.String("action", action), slog.String("target", note.target), slog.String("outcome", note.outcome),
						slog.String("actor", actorFrom(r)), slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
				}
			}()
			next.ServeHTTP(answer, r)
		})
	}
}

// nameInPath is the database or the Redis user in the path, when it is a name at all.
func nameInPath(r *http.Request) string {
	if name, err := decodePathIdentifier(chi.URLParam(r, "db")); err == nil {
		return name
	}
	if name, err := parseRedisUsernameParam(chi.URLParam(r, "username")); err == nil {
		return name
	}
	return ""
}

type answerStatus struct {
	http.ResponseWriter
	status  int
	written bool
}

func (a *answerStatus) Unwrap() http.ResponseWriter { return a.ResponseWriter }

func (a *answerStatus) WriteHeader(status int) {
	if !a.written {
		a.status, a.written = status, true
	}
	a.ResponseWriter.WriteHeader(status)
}

func (a *answerStatus) Write(p []byte) (int, error) {
	if !a.written {
		a.status, a.written = http.StatusOK, true
	}
	return a.ResponseWriter.Write(p)
}
