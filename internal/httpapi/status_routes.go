package httpapi

import (
	"context"
	"errors"
	"net/http"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/platform"
	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/SSujitX/redgres/internal/watch"
)

type statusBody struct {
	Components []platform.Component `json:"components"`
	// Findings is what needs the owner, the most important first (ADR-031).
	Findings  []watch.Finding `json:"findings"`
	RequestID string          `json:"request_id"`
}

// handleStatus asks the services now and takes everything else from the last look of the
// watcher, so that the mark at the top of the console, Overview and the messages say the
// same.
func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	var mu sync.Mutex
	live := map[watch.ID]error{}
	seen := func(id watch.ID, ping platform.PingFunc) platform.PingFunc {
		return func(ctx context.Context) error {
			err := ping(ctx)
			if !errors.Is(err, platform.ErrNotConfigured) && !errors.Is(err, platform.ErrNotAsked) {
				mu.Lock()
				defer mu.Unlock()
				live[id] = err
			}
			return err
		}
	}
	tools := bothTools(seen(watch.PgAdminDown, s.pgAdminPing), seen(watch.RedisInsightDown, s.redisInsightPing))
	components := platform.Collect(r.Context(), seen(watch.RecordsDown, s.pingState), seen(watch.PostgresDown, s.postgresPing),
		seen(watch.PgBouncerDown, s.pgbouncerPing), seen(watch.RedisDown, s.redisPing), tools)
	findings := s.alerts.watcher.Findings(time.Now(), live)
	if key, ok := keyFrom(r); ok && !key.Can("audit.read") {
		// Every key reads the status. From where the owner signs in stands in the audit log.
		for i := range findings {
			findings[i].Params.Address = ""
		}
	}
	s.writeJSON(w, r, http.StatusOK, statusBody{Components: components, Findings: findings, RequestID: requestID(r)})
}

// bothTools makes one answer of two. A fault goes first, then that one could not be asked.
func bothTools(pings ...platform.PingFunc) platform.PingFunc {
	return func(ctx context.Context) error {
		answers := make([]error, len(pings))
		var wait sync.WaitGroup
		for i, ping := range pings {
			wait.Go(func() { answers[i] = ping(ctx) })
		}
		wait.Wait()
		result := platform.ErrNotConfigured
		for _, err := range answers {
			switch {
			case errors.Is(err, platform.ErrNotConfigured):
			case err != nil && !errors.Is(err, platform.ErrNotAsked):
				return err
			case !errors.Is(result, platform.ErrNotAsked):
				result = err
			}
		}
		return result
	}
}

// pingState reads something, because a file that cannot be read still opens.
func (s *Server) pingState(ctx context.Context) error {
	var versions int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM schema_migrations`).Scan(&versions); err != nil {
		return postgresadmin.ErrUnavailable
	}
	return nil
}

func (s *Server) postgresPing(ctx context.Context) error {
	if s.postgres == nil {
		return platform.ErrNotConfigured
	}
	err := s.postgres.Ping(ctx)
	if errors.Is(err, postgresadmin.ErrNotConfigured) {
		return platform.ErrNotConfigured
	}
	return err
}

func (s *Server) pgbouncerPing(ctx context.Context) error {
	if s.postgres == nil {
		return platform.ErrNotConfigured
	}
	err := s.postgres.PingPooled(ctx)
	if errors.Is(err, postgresadmin.ErrNotConfigured) {
		return platform.ErrNotConfigured
	}
	return err
}

func (s *Server) redisPing(ctx context.Context) error {
	if s.redis == nil {
		return platform.ErrNotConfigured
	}
	err := s.redis.Ping(ctx)
	if errors.Is(err, redisadmin.ErrNotConfigured) {
		return platform.ErrNotConfigured
	}
	return err
}
