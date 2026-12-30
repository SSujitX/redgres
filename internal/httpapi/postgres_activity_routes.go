package httpapi

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
)

// The page Activity: what PostgreSQL does, and the two ways to stop it (ADR-035). The
// start of a query is in the answers and nowhere else: no log, no audit, no error.

const (
	postgresActivityTimeout   = 6 * time.Second
	postgresActivityStopWait  = 9 * time.Second
	postgresLargestTablesWait = 13 * time.Second
	postgresActivityNoID      = "Send the id of the query or connection, as the list has it."
	postgresActivityUnaudited = "It was asked to stop, but that could not be written to the audit log."
)

type postgresActivityBody struct {
	postgresadmin.Activity
	RequestID string `json:"request_id"`
}

type postgresSlowQueriesBody struct {
	postgresadmin.SlowQueries
	RequestID string `json:"request_id"`
}

type postgresLargestTablesBody struct {
	postgresadmin.LargestTables
	RequestID string `json:"request_id"`
}

type postgresActivityStopRequest struct {
	ID string `json:"id"`
}

type postgresActivityStopResponse struct {
	// Stopped is false when the query or the connection was still there after a few
	// seconds. PostgreSQL was asked to stop it all the same.
	Stopped   bool   `json:"stopped"`
	RequestID string `json:"request_id"`
}

func (s *Server) handlePostgresActivity(w http.ResponseWriter, r *http.Request) {
	answerActivity(s, w, r, postgresActivityTimeout, func(ctx context.Context) (any, error) {
		now, err := s.postgres.Activity(ctx)
		if _, ok := keyFrom(r); ok {
			hideForeignQueries(now)
		}
		return postgresActivityBody{Activity: now, RequestID: requestID(r)}, err
	})
}

// hideForeignQueries leaves a key the queries of the projects, whose rows it may read as
// well. In a protected database, in one that belongs to a superuser, or of an
// administrator, it may read neither.
func hideForeignQueries(now postgresadmin.Activity) {
	projects := map[string]bool{}
	for _, base := range now.Connections.Databases {
		projects[base.Database] = base.Project
	}
	for i := range now.Sessions {
		if one := &now.Sessions[i]; one.Who != postgresadmin.SessionProject || !projects[one.Database] {
			one.Query, one.Cut = "", false
		}
	}
}

func (s *Server) handlePostgresSlowQueries(w http.ResponseWriter, r *http.Request) {
	answerActivity(s, w, r, postgresActivityTimeout, func(ctx context.Context) (any, error) {
		slow, err := s.postgres.SlowQueries(ctx)
		return postgresSlowQueriesBody{SlowQueries: slow, RequestID: requestID(r)}, err
	})
}

func (s *Server) handlePostgresLargestTables(w http.ResponseWriter, r *http.Request) {
	answerActivity(s, w, r, postgresLargestTablesWait, func(ctx context.Context) (any, error) {
		largest, err := s.postgres.LargestTables(ctx)
		return postgresLargestTablesBody{LargestTables: largest, RequestID: requestID(r)}, err
	})
}

func answerActivity(s *Server, w http.ResponseWriter, r *http.Request, wait time.Duration, look func(context.Context) (any, error)) {
	if s.postgres == nil {
		s.writeActivityError(w, r, postgresadmin.ErrNotConfigured)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), wait)
	defer cancel()
	body, err := look(ctx)
	if err != nil {
		s.writeActivityError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, body)
}

func (s *Server) handlePostgresQueryCancel(w http.ResponseWriter, r *http.Request) {
	s.stopActivity(w, r, "postgres.activity.cancel", postgresadmin.Inventory.CancelQuery)
}

func (s *Server) handlePostgresConnectionEnd(w http.ResponseWriter, r *http.Request) {
	s.stopActivity(w, r, "postgres.activity.end", postgresadmin.Inventory.EndConnection)
}

func (s *Server) stopActivity(w http.ResponseWriter, r *http.Request, action string, stop func(postgresadmin.Inventory, context.Context, postgresadmin.SessionID) (postgresadmin.EndedSession, error)) {
	var body postgresActivityStopRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	id, err := postgresadmin.ParseSessionID(body.ID)
	if err != nil {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, postgresActivityNoID, map[string]string{"id": "invalid"})
		return
	}
	ended, err := postgresadmin.EndedSession{}, postgresadmin.ErrNotConfigured
	if s.postgres != nil {
		// Whoever closes the page after the click still wants it done, and the audit has to
		// say what became of it.
		ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), postgresActivityStopWait)
		defer cancel()
		ended, err = stop(s.postgres, ctx, id)
	}
	// Whose it was, and how long it took. The query itself is never written down.
	target, meta, outcome := ended.Database, map[string]any{}, "failure"
	if target == "" {
		target = "process " + strconv.Itoa(int(id.PID))
	}
	if ended.User != "" {
		meta["user"], meta["seconds"] = ended.User, ended.Seconds
	}
	if err == nil {
		outcome, meta["stopped"] = "success", ended.Stopped
	}
	recordErr := s.audit.Record(actorFrom(r), action, target, outcome, requestID(r), requestClientIP(r), meta)
	switch {
	case err != nil:
		s.writeActivityError(w, r, err)
	case recordErr != nil:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, postgresActivityUnaudited)
	default:
		s.writeJSON(w, r, http.StatusOK, postgresActivityStopResponse{Stopped: ended.Stopped, RequestID: requestID(r)})
	}
}

func (s *Server) writeActivityError(w http.ResponseWriter, r *http.Request, err error) {
	var full postgresadmin.NoConnectionLeft
	switch {
	case errors.Is(err, postgresadmin.ErrProtected):
		s.writeError(w, r, http.StatusForbidden, CodeProtectedResource, err.Error())
	case errors.Is(err, postgresadmin.ErrConflict):
		s.writeError(w, r, http.StatusConflict, CodeConflict, err.Error())
	case errors.As(err, new(postgresadmin.NoRoomForLocks)):
		s.writeErrorFields(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, err.Error(), map[string]string{"reason": postgresadmin.ReasonLocksFull})
	case errors.As(err, &full):
		s.writeErrorFields(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, full.Message, map[string]string{"reason": "too_many_connections"})
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
	}
}
