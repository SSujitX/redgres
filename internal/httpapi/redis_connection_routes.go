package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/go-chi/chi/v5"
)

// saveRedisPasswordTimeout bounds what a new Redis user waits for the vault. Redis has
// the password already, so a browser that goes away does not stop this.
const saveRedisPasswordTimeout = 5 * time.Second

const redisPasswordNotSaved = "Redgres has no password for this user that works. Rotate makes a new one"

const redisUserUnknown = "Redis did not answer in time. The change may have been made. Load the users again before you repeat it."

const redisPasswordUnknown = "Redis did not answer in time, so the password may have been changed. Reveal shows the old one if it still works."

type redisConnectionBody struct {
	Username        string                        `json:"username"`
	SavedCredential postgresadmin.SavedCredential `json:"saved_credential" jsonschema:"present when a password was saved, and the reveal call checks whether Redis still takes it. missing when only a new password helps"`
	MaskedURL       string                        `json:"masked_url,omitempty"`
	Reach           reach                         `json:"reach,omitempty"`
	ContainersURL   string                        `json:"masked_containers_url,omitempty" jsonschema:"The address for containers on this server that are on a Docker network with Redis, best one of their website alone. It is missing where Redis is not on the network redgres"`
	RequestID       string                        `json:"request_id"`
}

type redisRevealResponse struct {
	Resource   redisCreateResource   `json:"resource"`
	Credential redisCreateCredential `json:"credential"`
	RequestID  string                `json:"request_id"`
}

// saveRedisPassword reports whether the vault has the password now. Without a vault, as
// in an installation of the application alone, it is shown this once.
func (s *Server) saveRedisPassword(r *http.Request, username, password string) bool {
	if s.postgres == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), saveRedisPasswordTimeout)
	defer cancel()
	if err := s.postgres.SaveRedisPassword(ctx, username, password); err != nil {
		s.log.Warn("the password of a Redis user was not saved", slog.String("username", username), slog.String("error", err.Error()))
		return false
	}
	return true
}

// What stays behind when this fails is never shown: Redis does not know the user, or a
// new one of that name has another password.
func (s *Server) forgetRedisPassword(r *http.Request, username string) {
	if s.postgres == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), saveRedisPasswordTimeout)
	defer cancel()
	if err := s.postgres.ForgetRedisPassword(ctx, username); err != nil {
		s.log.Warn("the saved password of a deleted Redis user is still in the vault", slog.String("username", username), slog.String("error", err.Error()))
	}
}

// redisProjectUser is a user that Redgres manages, or it has answered already.
func (s *Server) redisProjectUser(w http.ResponseWriter, r *http.Request) (string, bool) {
	username, err := parseRedisUsernameParam(chi.URLParam(r, "username"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username")
		return "", false
	}
	if s.redis == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
		return "", false
	}
	if s.redis.Protected(username) {
		s.writeRedisEnableError(w, r, redisadmin.ErrProtectedUser)
		return "", false
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisUsersTimeout)
	defer cancel()
	if _, err := s.redis.GetUser(ctx, username); err != nil {
		s.writeRedisEnableError(w, r, err)
		return "", false
	}
	return username, true
}

func (s *Server) handleRedisUserConnection(w http.ResponseWriter, r *http.Request) {
	username, ok := s.redisProjectUser(w, r)
	if !ok {
		return
	}
	body := redisConnectionBody{Username: username, RequestID: requestID(r)}
	body.SavedCredential = postgresadmin.NoVault()
	if s.postgres != nil {
		body.SavedCredential = s.postgres.RedisPasswordSaved(r.Context(), username)
	}
	if place, from, ok := s.redisPlace(); ok {
		body.MaskedURL = redisadmin.MaskedProjectConnectionURL(place.TLS, net.JoinHostPort(place.Host, place.Port), username)
		body.Reach = from
	}
	if address := s.liveConfig().RedisContainerAddress; address != "" {
		body.ContainersURL = redisadmin.MaskedProjectConnectionURL(false, address, username)
	}
	s.writeJSON(w, r, http.StatusOK, body)
}

func (s *Server) handleRedisUserReveal(w http.ResponseWriter, r *http.Request) {
	username, ok := s.redisProjectUser(w, r)
	if !ok {
		return
	}
	s.redisPasswords.Lock()
	defer s.redisPasswords.Unlock()
	password, err := "", error(postgresadmin.ErrUnavailable)
	if s.postgres != nil {
		password, err = s.postgres.RedisPassword(r.Context(), username)
	}
	if errors.Is(err, postgresadmin.ErrNotFound) {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, redisPasswordNotSaved)
		return
	}
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "The saved passwords are unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisUsersTimeout)
	defer cancel()
	works, err := s.redis.HasPassword(ctx, username, password)
	if err != nil {
		s.writeRedisEnableError(w, r, err)
		return
	}
	if !works {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, redisPasswordNotSaved)
		return
	}
	if err := s.audit.Record(actorFrom(r), "redis.user.reveal", username, "success", requestID(r), requestClientIP(r), map[string]any{"username": username}); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, redisRevealResponse{
		Resource:   redisCreateResource{Type: "redis_user", Name: username},
		Credential: redisCreateCredential{Username: username, Password: password, URLs: s.redisURLs(username, password)},
		RequestID:  requestID(r),
	})
}
