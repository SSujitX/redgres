package httpapi

import (
	"context"
	"errors"
	"net/http"

	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/platform"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

type healthzBody struct {
	Status    string `json:"status"`
	RequestID string `json:"request_id"`
}

// handleHealthz says whether the console runs. That does not need PostgreSQL or Redis, so a
// program on this server can also ask whether the console gets into one of them: with that
// the installer finds an update that broke it. Nobody else hears about them here.
func (s *Server) handleHealthz(w http.ResponseWriter, r *http.Request) {
	if err := s.db.PingContext(r.Context()); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "Control-plane storage is unavailable")
		return
	}
	if service := r.URL.Query().Get("service"); service != "" {
		if namesVisitor(r) || !auth.IsLoopbackIP(requestClientIP(r)) {
			s.writeError(w, r, http.StatusForbidden, CodeForbidden, "Only a program on this server can ask that")
			return
		}
		ping, known := map[string]platform.PingFunc{"postgres": s.postgresPing, "redis": s.redisPing}[service]
		if !known {
			s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Unknown service", map[string]string{"service": "invalid"})
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), serviceTime)
		defer cancel()
		// A Redis that still reads its data has let the console in and told its version. That can
		// take many minutes, and no update has to go back because of it.
		if err := ping(ctx); err != nil && !errors.Is(err, redisadmin.ErrStarting) {
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "The console does not get into this service")
			return
		}
	}
	s.writeJSON(w, r, http.StatusOK, healthzBody{Status: "ok", RequestID: requestID(r)})
}
