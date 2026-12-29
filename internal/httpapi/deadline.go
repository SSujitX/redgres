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

// The limits for a file of the page. A browser loads several at once, so on a line of
// 7 KB/s each gets one or two of them. A write waits until the system has sent a third
// of what it holds for the connection, which can be far more than the piece itself.
const (
	filePiece = 16 << 10
	filePause = 2 * time.Minute  // for each piece
	fileLimit = 10 * time.Minute // for the whole file
)

// fileWriter sends a file of the page in pieces, each with its own deadline.
// http.Server.WriteTimeout would break the script off in the middle on a slow line, and
// the browser shows an empty page then, after each reload again. Everybody can ask for
// these files, so a visitor who takes nothing, or only a few bytes at a time, still ends.
type fileWriter struct {
	http.ResponseWriter
	control *http.ResponseController
	end     time.Time
}

func newFileWriter(w http.ResponseWriter) *fileWriter {
	return &fileWriter{ResponseWriter: w, control: http.NewResponseController(w), end: time.Now().Add(fileLimit)}
}

func (f *fileWriter) Write(p []byte) (done int, err error) {
	for len(p) > 0 {
		next := time.Now().Add(filePause)
		if next.After(f.end) {
			next = f.end
		}
		// Recorders in tests have no deadline.
		_ = f.control.SetWriteDeadline(next)
		n, err := f.ResponseWriter.Write(p[:min(len(p), filePiece)])
		if done += n; err != nil {
			return done, err
		}
		p = p[n:]
	}
	return done, nil
}
