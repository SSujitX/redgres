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
	State   string                      `json:"state"`
	Reason  string                      `json:"reason,omitempty"`
	Metrics *postgresadmin.ServerStatus `json:"metrics,omitempty"`
	// Pooled is PgBouncer. One can answer without the other.
	Pooled    pooledStatus `json:"pooled"`
	RequestID string       `json:"request_id"`
}

type pooledStatus struct {
	State   string                      `json:"state"`
	Reason  string                      `json:"reason,omitempty"`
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
			body.State, body.Reason, body.Metrics = statusOf(s.postgres.Status(ctx))
		})
		both.Go(func() {
			body.Pooled.State, body.Pooled.Reason, body.Pooled.Metrics = statusOf(s.postgres.PoolerStatus(ctx))
		})
		both.Wait()
	}
	s.writeJSON(w, r, http.StatusOK, body)
}

func statusOf[T any](metrics T, err error) (state, reason string, _ *T) {
	switch {
	case err == nil:
		return "ok", "", &metrics
	case errors.Is(err, postgresadmin.ErrNotConfigured):
		return "not_configured", "", nil
	default:
		return "unavailable", "unreachable", nil
	}
}
