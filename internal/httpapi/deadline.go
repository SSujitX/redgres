package httpapi

import (
	"net/http"
	"time"
)

// longRequestWriteLimit is the response budget for routes that call Cloudflare,
// hash backup artifacts, or run bounded SQL. It stays below the 100 second
// Cloudflare proxy read timeout, so the owner always receives the real outcome.
const longRequestWriteLimit = 95 * time.Second

// longRequest lets one route outlive http.Server.WriteTimeout. Without it, a
// handler whose own bound is at or above WriteTimeout can finish the mutation
// and then lose the response. Handlers must still bound their own work.
func (s *Server) longRequest(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// Recorders and other non-connection writers do not support deadlines;
		// they also have no WriteTimeout to extend.
		_ = http.NewResponseController(w).SetWriteDeadline(time.Now().Add(longRequestWriteLimit))
		next.ServeHTTP(w, r)
	})
}
