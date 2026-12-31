// Package lastanswer ends an HTTP server without losing the request of a new connection.
//
// http.Server.Shutdown drops a connection whose request it reads after the end has begun: the
// client sees it closed, without an answer. While root holds the ports (ADR-038), connections
// that are not taken yet wait for the next console.
//
// One case is left, as with every HTTP server: a client that keeps its connection can send the
// next request in the instant in which the server closes it. It is not carried out.
package lastanswer

import (
	"context"
	"net"
	"net/http"
	"sync"
)

// Server is an http.Server with another Shutdown. Make it with New, and serve one listener.
type Server struct {
	*http.Server

	mu       sync.Mutex
	open     map[net.Conn]struct{}
	changed  chan struct{} // holds one word when a connection ended
	listener net.Listener
	served   chan struct{}
	ending   bool
}

// New takes over server. It needs a ReadHeaderTimeout: a connection that never says anything
// holds up the end for that long.
func New(server *http.Server) *Server {
	s := &Server{Server: server, open: map[net.Conn]struct{}{}, changed: make(chan struct{}, 1), served: make(chan struct{})}
	server.ConnState = s.follow
	return s
}

func (s *Server) follow(conn net.Conn, state http.ConnState) {
	s.mu.Lock()
	defer s.mu.Unlock()
	switch state {
	case http.StateNew:
		s.open[conn] = struct{}{}
	case http.StateClosed, http.StateHijacked: // like http.Server, it does not wait for a WebSocket
		delete(s.open, conn)
		select {
		case s.changed <- struct{}{}:
		default:
		}
	}
}

// Serve answers on listener until Shutdown or Close, and then returns http.ErrServerClosed.
func (s *Server) Serve(listener net.Listener) error {
	s.mu.Lock()
	if s.ending {
		s.mu.Unlock()
		_ = listener.Close()
		return http.ErrServerClosed
	}
	s.listener = listener
	s.mu.Unlock()
	defer close(s.served)

	err := s.Server.Serve(listener)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ending {
		return http.ErrServerClosed
	}
	return err
}

// Shutdown takes no more connections, answers one request on each that it has, and closes
// them. A connection that waits for its next request is closed at once. When ctx ends first,
// it returns the error of ctx and leaves the rest open, as http.Server does. Call it once.
func (s *Server) Shutdown(ctx context.Context) error {
	s.mu.Lock()
	s.ending = true
	listener := s.listener
	s.mu.Unlock()
	if listener != nil {
		_ = listener.Close()
		<-s.served // from here on every connection that was taken is in open
	}
	// http.Server must not know yet that this is the end: it would read a request and drop it.
	s.SetKeepAlivesEnabled(false)
	for s.count() > 0 {
		select {
		case <-s.changed:
		case <-ctx.Done():
			return s.Server.Shutdown(ctx)
		}
	}
	return s.Server.Shutdown(ctx)
}

func (s *Server) count() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.open)
}
