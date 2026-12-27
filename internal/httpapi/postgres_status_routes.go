package httpapi

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
)

const postgresStatusTimeout = 2 * time.Second

type postgresStatusBody struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	// Limit is there when all connections are in use and nothing else can be asked.
	Limit   int                         `json:"limit,omitempty"`
	Metrics *postgresadmin.ServerStatus `json:"metrics,omitempty"`
	// Pooled is PgBouncer. One can answer without the other.
	Pooled    pooledStatus `json:"pooled"`
	RequestID string       `json:"request_id"`
}

type pooledStatus struct {
	State   string                      `json:"state"`
	Reason  string                      `json:"reason,omitempty"`
	Limit   int                         `json:"limit,omitempty"`
	Metrics *postgresadmin.PoolerStatus `json:"metrics,omitempty"`
}

func (s *Server) handlePostgresStatus(w http.ResponseWriter, r *http.Request) {
	body := postgresStatusBody{State: "not_configured", Pooled: pooledStatus{State: "not_configured"}, RequestID: requestID(r)}
	if s.postgres != nil {
		ctx, cancel := context.WithTimeout(r.Context(), postgresStatusTimeout)
		defer cancel()
		// Side by side, so that one that hangs does not take the time of the other.
		var both sync.WaitGroup
		both.Go(func() {
			metrics, err := s.postgres.Status(ctx)
			body.State, body.Reason, body.Metrics = statusOf(metrics, err)
			body.Limit = limitOf(err)
		})
		both.Go(func() {
			metrics, err := s.postgres.PoolerStatus(ctx)
			body.Pooled.State, body.Pooled.Reason, body.Pooled.Metrics = statusOf(metrics, err)
			body.Pooled.Limit = limitOf(err)
		})
		both.Wait()
	}
	s.writeJSON(w, r, http.StatusOK, body)
}

func limitOf(err error) int {
	var refused postgresadmin.Unavailable
	if errors.As(err, &refused) {
		return refused.Limit
	}
	return 0
}

func statusOf[T any](metrics T, err error) (state, reason string, _ *T) {
	switch {
	case err == nil:
		return "ok", "", &metrics
	case errors.Is(err, postgresadmin.ErrNotConfigured):
		return "not_configured", "", nil
	default:
		var refused postgresadmin.Unavailable
		if errors.As(err, &refused) {
			return "unavailable", refused.Reason, nil
		}
		return "unavailable", "unreachable", nil
	}
}
