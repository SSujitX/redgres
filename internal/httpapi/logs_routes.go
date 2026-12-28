package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/hostlogs"
	"github.com/go-chi/chi/v5"
)

const (
	logsUnavailable = "The logs of this server are unavailable"

	// maxLogsReads bounds how many helpers one console starts at a time. The
	// socket unit allows more, so that it never has to turn one away.
	maxLogsReads  = 8
	logsSlotWait  = 5 * time.Second
	logsRepeatLog = time.Minute
)

type logsReader interface {
	Sources(ctx context.Context) ([]hostlogs.Source, error)
	Read(ctx context.Context, q hostlogs.Query) (hostlogs.Page, error)
	Usage(ctx context.Context) (hostlogs.Usage, error)
}

type logSourcesBody struct {
	Sources   []hostlogs.Source `json:"sources"`
	RequestID string            `json:"request_id"`
}

type logPageBody struct {
	hostlogs.Page
	RequestID string `json:"request_id"`
}

func (s *Server) handleLogSources(w http.ResponseWriter, r *http.Request) {
	release, ok := s.logsSlot(w, r)
	if !ok {
		return
	}
	defer release()
	list, err := s.logs.Sources(r.Context())
	if err != nil {
		s.writeLogsError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, logSourcesBody{Sources: list, RequestID: requestID(r)})
}

func (s *Server) handleLogRead(w http.ResponseWriter, r *http.Request) {
	q := hostlogs.Query{Source: chi.URLParam(r, "source"), Limit: hostlogs.DefaultLimit}
	if !hostlogs.Known(q.Source) {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
		return
	}
	values, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid query")
		return
	}
	if raw := values.Get("limit"); raw != "" {
		if q.Limit, err = strconv.Atoi(raw); err != nil {
			q.Limit = 0
		}
	}
	q.Level, q.Search, q.Since = values.Get("level"), values.Get("q"), values.Get("since")
	q.Before, q.After = values.Get("before"), values.Get("after")
	if bad := q.Check(); bad != "" {
		s.writeLogsInvalid(w, r, bad)
		return
	}
	release, ok := s.logsSlot(w, r)
	if !ok {
		return
	}
	defer release()
	page, err := s.logs.Read(r.Context(), q)
	switch {
	case err == nil:
		s.writeJSON(w, r, http.StatusOK, logPageBody{Page: page, RequestID: requestID(r)})
	case errors.Is(err, hostlogs.ErrUnknownSource): // a helper of another release
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
	case errors.Is(err, hostlogs.ErrBadPosition) && q.After != "":
		s.writeLogsInvalid(w, r, "after")
	case errors.Is(err, hostlogs.ErrBadPosition):
		s.writeLogsInvalid(w, r, "before")
	default:
		s.writeLogsError(w, r, err)
	}
}

// writeLogsInvalid names the parameter. Its value is never echoed.
func (s *Server) writeLogsInvalid(w http.ResponseWriter, r *http.Request, name string) {
	s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid "+name, map[string]string{name: "invalid"})
}

func (s *Server) logsSlot(w http.ResponseWriter, r *http.Request) (release func(), ok bool) {
	ctx, cancel := context.WithTimeout(r.Context(), logsSlotWait)
	defer cancel()
	if release, ok = s.takeLogsSlot(ctx); !ok {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, logsUnavailable)
	}
	return release, ok
}

func (s *Server) takeLogsSlot(ctx context.Context) (release func(), ok bool) {
	select {
	case s.logsSlots <- struct{}{}:
		return func() { <-s.logsSlots }, true
	case <-ctx.Done():
		return nil, false
	}
}

func (s *Server) writeLogsError(w http.ResponseWriter, r *http.Request, err error) {
	s.noteLogsFailure(r, err)
	s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, logsUnavailable)
}

func (s *Server) noteLogsFailure(r *http.Request, err error) {
	if r.Context().Err() == nil && s.logsFailure.isNew(err.Error(), time.Now()) {
		s.log.Error("logs helper", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
	}
}

// logsFailure keeps a page that asks every two seconds from filling the very
// log it shows with the same error.
type logsFailure struct {
	mu   sync.Mutex
	text string
	at   time.Time
}

func (f *logsFailure) isNew(text string, now time.Time) bool {
	return f.isNewAfter(text, now, logsRepeatLog)
}

// isNewAfter lets the same text through once in this time.
func (f *logsFailure) isNewAfter(text string, now time.Time, pause time.Duration) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if text == f.text && now.Sub(f.at) < pause {
		return false
	}
	f.text, f.at = text, now
	return true
}
