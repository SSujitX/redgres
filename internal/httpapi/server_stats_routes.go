package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/SSujitX/redgres/internal/hoststats"
)

const (
	statsUnavailable = "This server cannot be measured right now"
	// statsWait is shorter than the distance between two requests of an open page
	// and one more, so they cannot pile up behind a kernel that does not answer.
	statsWait = 3 * time.Second
)

type statsSource interface {
	Now(ctx context.Context) (hoststats.Stats, error)
	History() []hoststats.Point
	Keep(ctx context.Context, failed func(error))
}

type serverStatsBody struct {
	hoststats.Stats
	RequestID string `json:"request_id"`
}

type serverHistoryBody struct {
	EverySeconds int               `json:"every_seconds"`
	Points       []hoststats.Point `json:"points"`
	RequestID    string            `json:"request_id"`
}

// notLive tells a person or a program from an open page that asks again by
// itself. Such a page is signed out like an idle one.
func notLive(r *http.Request) bool { return r.URL.Query().Get("live") != "1" }

func (s *Server) handleServerStats(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), statsWait)
	defer cancel()
	stats, err := s.stats.Now(ctx)
	if err != nil {
		if r.Context().Err() == nil {
			s.noteStatsFailure(err)
		}
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, statsUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, serverStatsBody{Stats: stats, RequestID: requestID(r)})
}

func (s *Server) handleServerHistory(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, r, http.StatusOK, serverHistoryBody{EverySeconds: int(hoststats.Every.Seconds()), Points: s.stats.History(), RequestID: requestID(r)})
}

// KeepServerHistory measures the server every ten seconds until ctx ends.
func (s *Server) KeepServerHistory(ctx context.Context) { s.stats.Keep(ctx, s.noteStatsFailure) }

func (s *Server) noteStatsFailure(err error) {
	if s.statsFailure.isNew(err.Error(), time.Now()) {
		s.log.Error("server stats", slog.String("error", err.Error()))
	}
}
