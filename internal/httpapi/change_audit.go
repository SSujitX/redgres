package httpapi

import (
	"context"
	"log/slog"
	"net/http"

	"github.com/go-chi/chi/v5"
)

// Every call that is no GET leaves an audit event (PLAT-002). A handler writes its own,
// because it knows what it did. What it refuses or cannot do without a word, recordFailures
// writes down for it.

// auditNote is what the event of a failure says besides who and what.
type auditNote struct {
	target string
	meta   map[string]any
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

func (s *Server) recordCall(r *http.Request, action, target, outcome string, meta map[string]any) error {
	return s.audit.Record(actorFrom(r), action, target, outcome, requestID(r), requestClientIP(r), meta)
}

func (s *Server) recordFailures(action string) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			note := &auditNote{target: nameInPath(r)}
			r = r.WithContext(context.WithValue(r.Context(), ctxAuditNote{}, note))
			answer := &answerStatus{ResponseWriter: w, status: http.StatusInternalServerError} // of a handler that panics
			defer func() {
				if answer.status < http.StatusBadRequest {
					return
				}
				recorded, err := s.audit.Recorded(requestID(r))
				if err == nil && !recorded {
					err = s.recordCall(r, action, note.target, "failure", note.meta)
				}
				if err != nil {
					s.log.Error("audit", slog.String("action", action), slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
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
