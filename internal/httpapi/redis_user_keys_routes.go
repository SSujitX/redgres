package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/go-chi/chi/v5"
)

const (
	// The clearing itself ends before that and says what is left.
	redisClearTimeout = 80 * time.Second

	redisNoPrefixMessage      = "This user may use keys that are not below one prefix, so Redgres cannot say which are its own."
	redisPrefixChangedMessage = "Type the prefix of this user as it is now. Nothing was deleted."
	redisLogTooLargeMessage   = "A program used the name of a key or a channel that is many megabytes long, so Redgres cannot read what Redis refused. ACL LOG RESET on the server empties that list. The documentation has the whole command under Redis ACL users."
	redisLogDeniedMessage     = "Redis does not let Redgres read what it refused. The administrative user of Redgres needs +acl|log for that."
)

type redisRefusal struct {
	Reason    string    `json:"reason" jsonschema:"command, key or channel for what is not allowed, auth for a sign-in with a wrong password"`
	Command   string    `json:"command,omitempty"`
	NameStart string    `json:"name_start,omitempty" jsonschema:"The start of the name of the key or the channel"`
	Printable bool      `json:"printable"`
	Below     bool      `json:"below_prefix,omitempty" jsonschema:"true when the name begins with the prefix of the user. For psubscribe it is a pattern that is not in the rules of the user, which Redis compares letter by letter"`
	InScript  bool      `json:"in_script"`
	Count     int64     `json:"count"`
	FirstAt   time.Time `json:"first_at"`
	LastAt    time.Time `json:"last_at"`
	CanAllow  bool      `json:"can_allow" jsonschema:"true for a command that this user can be given"`
}

type redisRefusedBody struct {
	Refused   []redisRefusal `json:"refused"`
	RequestID string         `json:"request_id"`
}

type redisUserKeysBody struct {
	Prefix    string   `json:"prefix"`
	Keys      int64    `json:"keys"`
	Bytes     int64    `json:"bytes" jsonschema:"An estimate from some of the keys"`
	Complete  bool     `json:"complete" jsonschema:"false when there was no time to see every key, so there can be more"`
	Databases []int    `json:"databases" jsonschema:"The numbers of the databases that hold these keys"`
	Others    []string `json:"others" jsonschema:"Other users whose prefix covers some of the same keys"`
	RequestID string   `json:"request_id"`
}

type redisClearRequest struct {
	PrefixConfirmation string `json:"prefix_confirmation" jsonschema:"The prefix of the user again, to confirm"`
	OwnerPassword      string `json:"owner_password"`
}

type redisClearResponse struct {
	Deleted   int64  `json:"deleted"`
	Complete  bool   `json:"complete" jsonschema:"false when the time ended before every key was gone: send the call again"`
	RequestID string `json:"request_id"`
}

// redisUserFromPath has answered already when it returns false.
func (s *Server) redisUserFromPath(w http.ResponseWriter, r *http.Request) (string, bool) {
	username, err := parseRedisUsernameParam(chi.URLParam(r, "username"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username")
		return "", false
	}
	if s.redis == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
		return "", false
	}
	return username, true
}

func (s *Server) handleRedisUserRefused(w http.ResponseWriter, r *http.Request) {
	username, ok := s.redisUserFromPath(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisUsersTimeout)
	defer cancel()
	found, err := s.redis.Refused(ctx, username)
	if errors.Is(err, redisadmin.ErrPermissionDenied) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, redisLogDeniedMessage)
		return
	}
	if errors.Is(err, redisadmin.ErrTooLarge) {
		s.writeError(w, r, http.StatusConflict, CodeConflict, redisLogTooLargeMessage)
		return
	}
	if err != nil {
		s.writeRedisEnableError(w, r, err)
		return
	}
	body := redisRefusedBody{Refused: make([]redisRefusal, 0, len(found)), RequestID: requestID(r)}
	for _, one := range found {
		body.Refused = append(body.Refused, redisRefusal{Reason: one.Reason, Command: one.Command, NameStart: one.NameStart, Printable: one.Printable, Below: one.BelowPrefix,
			InScript: one.InScript, Count: one.Count, FirstAt: one.First, LastAt: one.Last, CanAllow: one.CanAllow})
	}
	s.writeJSON(w, r, http.StatusOK, body)
}

func (s *Server) handleRedisUserKeys(w http.ResponseWriter, r *http.Request) {
	username, ok := s.redisUserFromPath(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisKeysTimeout)
	defer cancel()
	found, err := s.redis.UserKeys(ctx, username)
	if err != nil {
		s.writeRedisUserKeysError(w, r, err)
		return
	}
	s.writeJSON(w, r, http.StatusOK, redisUserKeysBody{Prefix: found.Prefix, Keys: found.Keys, Bytes: found.Bytes, Complete: found.Complete,
		Databases: orEmpty(found.Databases), Others: orEmpty(found.Others), RequestID: requestID(r)})
}

func (s *Server) handleRedisUserKeysClear(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.RedisDelete) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, redisKeyDeleteOffMessage)
		return
	}
	username, ok := s.redisUserFromPath(w, r)
	if !ok {
		return
	}
	var body redisClearRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	const action = "redis.keys.clear"
	meta := map[string]any{"username": username}
	if !s.reauthenticate(w, r, body.OwnerPassword, action, username, meta) {
		return
	}
	// It takes up to a minute, and the console can be stopped meanwhile. Keys that are gone
	// then have at least this entry.
	if s.audit.Record(actorFrom(r), action, username, "started", requestID(r), requestClientIP(r), meta) != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	// A browser that goes away does not stop it half way.
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), redisClearTimeout)
	defer cancel()
	cleared, err := s.redis.ClearUserKeys(ctx, username, body.PrefixConfirmation)
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	if cleared.Prefix != "" {
		meta["key_pattern"] = cleared.Prefix + "*"
		meta["deleted"], meta["complete"] = cleared.Deleted, cleared.Complete
	}
	recorded := s.audit.Record(actorFrom(r), action, username, outcome, requestID(r), requestClientIP(r), meta)
	switch {
	case err != nil && cleared.Deleted > 0:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, fmt.Sprintf("Redis stopped answering after %d keys were deleted. The others are still there.", cleared.Deleted))
	case errors.Is(err, redisadmin.ErrConflict):
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, redisPrefixChangedMessage, map[string]string{"prefix_confirmation": "invalid"})
	case err != nil:
		s.writeRedisUserKeysError(w, r, err)
	case recorded != nil:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
	default:
		s.writeJSON(w, r, http.StatusOK, redisClearResponse{Deleted: cleared.Deleted, Complete: cleared.Complete, RequestID: requestID(r)})
	}
}

func (s *Server) writeRedisUserKeysError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, redisadmin.ErrNoPrefix):
		s.writeError(w, r, http.StatusConflict, CodeConflict, redisNoPrefixMessage)
	case errors.Is(err, redisadmin.ErrNamesTooLarge):
		s.writeError(w, r, http.StatusConflict, CodeConflict, redisKeyNamesMessage)
	case errors.Is(err, redisadmin.ErrProtectedUser), errors.Is(err, redisadmin.ErrNotFound):
		s.writeRedisEnableError(w, r, err)
	default:
		s.writeRedisKeyChangeError(w, r, err)
	}
}
