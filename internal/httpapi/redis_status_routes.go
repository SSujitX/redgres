package httpapi

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/SSujitX/redgres/internal/redisadmin"
)

const redisStatusTimeout = 2 * time.Second

type redisStatusBody struct {
	State          string              `json:"state"`
	Reason         string              `json:"reason,omitempty"`
	Metrics        *redisadmin.Metrics `json:"metrics,omitempty"`
	ACLPersistence string              `json:"acl_persistence,omitempty"`
	RequestID      string              `json:"request_id"`
}

func (s *Server) handleRedisStatus(w http.ResponseWriter, r *http.Request) {
	if s.redis == nil {
		s.writeJSON(w, r, http.StatusOK, redisStatusBody{State: "not_configured", RequestID: requestID(r)})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisStatusTimeout)
	defer cancel()
	metrics, err := s.redis.Status(ctx)
	if errors.Is(err, redisadmin.ErrNotConfigured) {
		s.writeJSON(w, r, http.StatusOK, redisStatusBody{State: "not_configured", RequestID: requestID(r)})
		return
	}
	if err != nil {
		s.writeJSON(w, r, http.StatusOK, redisStatusBody{
			State:     "unavailable",
			Reason:    redisFailureReason(err),
			RequestID: requestID(r),
		})
		return
	}
	s.writeJSON(w, r, http.StatusOK, redisStatusBody{
		State:          "ok",
		Metrics:        &metrics,
		ACLPersistence: s.redis.ACLPersistence(ctx),
		RequestID:      requestID(r),
	})
}
