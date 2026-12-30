package httpapi

import (
	"context"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/redisadmin"
	"github.com/go-chi/chi/v5"
)

const redisUnavailableMessage = "Redis is unavailable"

const redisUsersTimeout = 2 * time.Second

type redisUserSummary struct {
	Username     string `json:"username"`
	Enabled      bool   `json:"enabled"`
	KeyPattern   string `json:"key_pattern"`
	Preset       string `json:"preset"`
	QueueKind    string `json:"queue_kind,omitempty"`
	Protected    bool   `json:"protected"`
	RuleFidelity string `json:"rule_fidelity"`
}

type redisUserDetail struct {
	Username     string   `json:"username"`
	Enabled      bool     `json:"enabled"`
	KeyPattern   string   `json:"key_pattern"`
	Preset       string   `json:"preset"`
	QueueKind    string   `json:"queue_kind,omitempty"`
	Protected    bool     `json:"protected"`
	RuleFidelity string   `json:"rule_fidelity"`
	Commands     []string `json:"commands"`
	Categories   []string `json:"categories"`
	Channels     []string `json:"channels" jsonschema:"The channels it may send to and listen on"`
	ByHand       []string `json:"by_hand" jsonschema:"Rules that somebody added outside of Redgres. A change of the permissions takes them away"`
}

type redisUsersListBody struct {
	State     string              `json:"state"`
	Users     *[]redisUserSummary `json:"users,omitempty"`
	Total     *int                `json:"total,omitempty" jsonschema:"How many there are on all pages"`
	Truncated *bool               `json:"truncated,omitempty" jsonschema:"true when more follow. next_cursor gets them"`
	// NextCursor is there exactly when Truncated is true.
	NextCursor string `json:"next_cursor,omitempty"`
	Reason     string `json:"reason,omitempty"`
	RequestID  string `json:"request_id"`
}

type redisUserBody struct {
	State     string           `json:"state"`
	User      *redisUserDetail `json:"user,omitempty"`
	Reason    string           `json:"reason,omitempty"`
	RequestID string           `json:"request_id"`
}

type redisCreateRequest struct {
	Username   string   `json:"username" jsonschema:"Name of the new Redis ACL user"`
	KeyPattern string   `json:"key_pattern" jsonschema:"The keys it may use, such as shop:*"`
	Preset     string   `json:"preset" jsonschema:"What it may do. custom takes the list in commands"`
	QueueKind  string   `json:"queue_kind,omitempty" jsonschema:"Only with the preset queue-worker"`
	Commands   []string `json:"commands,omitempty" jsonschema:"Only with the preset custom: commands from the allowed list"`
}

type redisPatchRequest struct {
	KeyPattern string   `json:"key_pattern" jsonschema:"The keys it may use, such as shop:*"`
	Preset     string   `json:"preset" jsonschema:"What it may do. custom takes the list in commands"`
	QueueKind  string   `json:"queue_kind,omitempty" jsonschema:"Only with the preset queue-worker"`
	Commands   []string `json:"commands,omitempty" jsonschema:"Only with the preset custom: commands from the allowed list"`
	DropRules  []string `json:"drop_rules,omitempty" jsonschema:"The rules of by_hand that may go. Without them the call is refused when the user has some"`
}

// The body of a rotation is optional: it had none before 1.6.0.
type redisRotateRequest struct {
	EndConnections bool `json:"end_connections,omitempty" jsonschema:"Also end the connections that this user has open now. Without it they go on with the old password until they close"`
}

type redisDeleteRequest struct {
	UsernameConfirmation string `json:"username_confirmation" jsonschema:"The name of the user again, to confirm"`
	OwnerPassword        string `json:"owner_password"`
}

// ACLPersisted is false when the change is live but Redis will forget it on
// restart, so the UI can warn instead of implying it is durable.
type redisUserDeleteResponse struct {
	ACLPersisted bool   `json:"acl_persisted"`
	RequestID    string `json:"request_id"`
}

type redisPresetsBody struct {
	Presets   []redisadmin.NamedPreset `json:"presets"`
	RequestID string                   `json:"request_id"`
}

type redisCommandsBody struct {
	Commands  []string                  `json:"commands"`
	Groups    []redisadmin.CommandGroup `json:"groups" jsonschema:"The same commands in parts that belong together"`
	RequestID string                    `json:"request_id"`
}

type redisCreateResource struct {
	Type string `json:"type"`
	Name string `json:"name"`
}

type redisCreateURLs struct {
	Primary string `json:"primary"`
	Reach   reach  `json:"reach" jsonschema:"server when the address works for programs on this server only, network when other computers can use it"`
	// Containers is empty where Redis is in no network for them.
	Containers string `json:"containers,omitempty" jsonschema:"For containers on this server that are on a Docker network with Redis, best one of their website alone"`
}

type redisCreateCredential struct {
	Username string           `json:"username"`
	Password string           `json:"password"`
	URLs     *redisCreateURLs `json:"urls,omitempty"`
	OneTime  bool             `json:"one_time" jsonschema:"true when Redgres could not save the password, so it cannot show it again"`
}

type redisUserCreateResponse struct {
	Resource     redisCreateResource   `json:"resource"`
	User         redisUserSummary      `json:"user"`
	Credential   redisCreateCredential `json:"credential"`
	ACLPersisted bool                  `json:"acl_persisted"`
	RequestID    string                `json:"request_id"`
}

type redisUserEnableResponse struct {
	User         redisUserDetail `json:"user"`
	ACLPersisted bool            `json:"acl_persisted"`
	ended
	RequestID string `json:"request_id"`
}

type redisUserRotateResponse struct {
	Resource     redisCreateResource   `json:"resource"`
	User         redisUserDetail       `json:"user"`
	Credential   redisCreateCredential `json:"credential"`
	ACLPersisted bool                  `json:"acl_persisted"`
	ended
	RequestID string `json:"request_id"`
}

type ended struct {
	ConnectionsEnded *int64 `json:"connections_ended,omitempty" jsonschema:"How many open connections were ended. It is missing when none had to end, or when Redis did not do it"`
}

// userCursorPrefix is the version of a cursor in the list of Redis users. What follows is the
// last name of the page before, so a user who comes or goes meanwhile moves no page.
const (
	userCursorPrefix = "u1:"
	maxUserCursorLen = 4096
)

func encodeUserCursor(name string) string {
	if name == "" {
		return ""
	}
	return base64.RawURLEncoding.EncodeToString([]byte(userCursorPrefix + name))
}

func decodeUserCursor(raw string) (name string, ok bool) {
	if raw == "" {
		return "", true
	}
	if len(raw) > maxUserCursorLen {
		return "", false
	}
	decoded, err := base64.RawURLEncoding.DecodeString(raw)
	if err != nil {
		return "", false
	}
	name, ok = strings.CutPrefix(string(decoded), userCursorPrefix)
	return name, ok && name != ""
}

func (s *Server) handleRedisUsers(w http.ResponseWriter, r *http.Request) {
	query := redisadmin.UserQuery{Q: strings.TrimSpace(r.URL.Query().Get("q"))}
	if utf8.RuneCountInString(query.Q) > postgresadmin.MaxRowQueryRunes {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Query is too long", map[string]string{"q": "too_long"})
		return
	}
	var ok bool
	if query.After, ok = decodeUserCursor(r.URL.Query().Get("cursor")); !ok {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid cursor", map[string]string{"cursor": "invalid"})
		return
	}
	if query.Limit, ok = parseOptionalInt(r.URL.Query().Get("limit"), 0); !ok {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid limit", map[string]string{"limit": "invalid"})
		return
	}
	if s.redis == nil {
		empty := []redisUserSummary{}
		s.writeJSON(w, r, http.StatusOK, redisUsersListBody{
			State:     "not_configured",
			Users:     &empty,
			RequestID: requestID(r),
		})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisadmin.EverybodyTimeout)
	defer cancel()
	list, err := s.redis.ListUsers(ctx, query)
	if errors.Is(err, redisadmin.ErrNotConfigured) {
		empty := []redisUserSummary{}
		s.writeJSON(w, r, http.StatusOK, redisUsersListBody{
			State:     "not_configured",
			Users:     &empty,
			RequestID: requestID(r),
		})
		return
	}
	if err != nil {
		s.writeJSON(w, r, http.StatusOK, redisUsersListBody{
			State:     "unavailable",
			Reason:    redisFailureReason(err),
			RequestID: requestID(r),
		})
		return
	}
	summaries := make([]redisUserSummary, 0, len(list.Users))
	for _, u := range list.Users {
		summaries = append(summaries, toRedisUserSummary(u))
	}
	s.writeJSON(w, r, http.StatusOK, redisUsersListBody{
		State:      "ok",
		Users:      &summaries,
		Total:      &list.Total,
		Truncated:  &list.Truncated,
		NextCursor: encodeUserCursor(list.Next),
		RequestID:  requestID(r),
	})
}

func (s *Server) handleRedisPresets(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, r, http.StatusOK, redisPresetsBody{
		Presets:   redisadmin.NamedPresets(),
		RequestID: requestID(r),
	})
}

func (s *Server) handleRedisCommands(w http.ResponseWriter, r *http.Request) {
	s.writeJSON(w, r, http.StatusOK, redisCommandsBody{
		Commands:  redisadmin.AllowedCommands(),
		Groups:    redisadmin.CommandGroups(),
		RequestID: requestID(r),
	})
}

func (s *Server) handleRedisUsersCreate(w http.ResponseWriter, r *http.Request) {
	var body redisCreateRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	s.redisPasswords.Lock()
	defer s.redisPasswords.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), redisUsersTimeout)
	defer cancel()
	actor := actorFrom(r)
	meta := redisCreateAuditMeta(body.Username, body.KeyPattern, body.Preset, body.QueueKind)
	if s.redis == nil {
		_ = s.audit.Record(actor, "redis.user.create", body.Username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
		return
	}
	created, err := s.redis.CreateUser(ctx, body.Username, body.KeyPattern, body.Preset, body.QueueKind, body.Commands)
	if err != nil {
		_ = s.audit.Record(actor, "redis.user.create", body.Username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeRedisCreateError(w, r, err)
		return
	}
	meta["username"] = created.User.Username
	meta["preset"] = created.User.Preset
	meta["key_pattern"] = created.User.KeyPattern
	delete(meta, "queue_kind")
	if created.User.Preset == redisadmin.PresetQueueWorker {
		meta["queue_kind"] = created.User.QueueKind
	}
	meta["persisted"] = created.Persisted
	cred := redisCreateCredential{
		Username: created.User.Username,
		Password: created.Password,
		URLs:     s.redisURLs(created.User.Username, created.Password),
		OneTime:  !s.saveRedisPassword(r, created.User.Username, created.Password),
	}
	if err := s.audit.Record(actor, "redis.user.create", created.User.Username, "success", requestID(r), requestClientIP(r), meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusCreated, redisUserCreateResponse{
		Resource:     redisCreateResource{Type: "redis_user", Name: created.User.Username},
		User:         toRedisUserSummary(created.User),
		Credential:   cred,
		ACLPersisted: created.Persisted,
		RequestID:    requestID(r),
	})
}

func (s *Server) handleRedisUserPatch(w http.ResponseWriter, r *http.Request) {
	username, err := parseRedisUsernameParam(chi.URLParam(r, "username"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username")
		return
	}
	var body redisPatchRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisUsersTimeout)
	defer cancel()
	actor := actorFrom(r)
	meta := redisUpdateAuditMeta(username, body.KeyPattern, body.Preset, body.QueueKind)
	if s.redis == nil {
		_ = s.audit.Record(actor, "redis.user.update", username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
		return
	}
	user, err := s.redis.UpdatePermissions(ctx, username, body.KeyPattern, body.Preset, body.QueueKind, body.Commands, body.DropRules)
	if err != nil {
		_ = s.audit.Record(actor, "redis.user.update", username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeRedisUpdateError(w, r, err)
		return
	}
	meta["username"] = user.Username
	meta["preset"] = user.Preset
	meta["key_pattern"] = user.KeyPattern
	delete(meta, "queue_kind")
	if user.Preset == redisadmin.PresetQueueWorker {
		meta["queue_kind"] = user.QueueKind
	}
	meta["persisted"] = user.Persisted
	if err := s.audit.Record(actor, "redis.user.update", user.Username, "success", requestID(r), requestClientIP(r), meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, redisUserEnableResponse{
		User:         toRedisUserDetail(user.User),
		ACLPersisted: user.Persisted,
		RequestID:    requestID(r),
	})
}

func (s *Server) handleRedisUserRotate(w http.ResponseWriter, r *http.Request) {
	username, err := parseRedisUsernameParam(chi.URLParam(r, "username"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username")
		return
	}
	var body redisRotateRequest
	if err := decodeJSON(r, &body); err != nil && !errors.Is(err, io.EOF) {
		s.writeDecodeError(w, r, err)
		return
	}
	s.redisPasswords.Lock()
	defer s.redisPasswords.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), redisUsersTimeout)
	defer cancel()
	actor := actorFrom(r)
	meta := map[string]any{"username": username}
	if s.redis == nil {
		_ = s.audit.Record(actor, "redis.user.rotate", username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
		return
	}
	rotated, err := s.redis.RotateUser(ctx, username, body.EndConnections)
	if err != nil {
		_ = s.audit.Record(actor, "redis.user.rotate", username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeRedisEnableError(w, r, err)
		return
	}
	cred := redisCreateCredential{
		Username: rotated.User.Username,
		Password: rotated.Password,
		URLs:     s.redisURLs(rotated.User.Username, rotated.Password),
		OneTime:  !s.saveRedisPassword(r, rotated.User.Username, rotated.Password),
	}
	meta["persisted"] = rotated.Persisted
	if rotated.Ended != nil {
		meta["connections_ended"] = *rotated.Ended
	}
	if err := s.audit.Record(actor, "redis.user.rotate", rotated.User.Username, "success", requestID(r), requestClientIP(r), meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, redisUserRotateResponse{
		Resource:     redisCreateResource{Type: "redis_user", Name: rotated.User.Username},
		User:         toRedisUserDetail(rotated.User),
		Credential:   cred,
		ACLPersisted: rotated.Persisted,
		ended:        ended{rotated.Ended},
		RequestID:    requestID(r),
	})
}

func (s *Server) handleRedisUserDelete(w http.ResponseWriter, r *http.Request) {
	username, err := parseRedisUsernameParam(chi.URLParam(r, "username"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username")
		return
	}
	var body redisDeleteRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if body.UsernameConfirmation != username {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Type the exact Redis username to confirm deletion", map[string]string{"username_confirmation": "invalid"})
		return
	}
	actor := actorFrom(r)
	if !s.reauthenticate(w, r, body.OwnerPassword, "redis.user.delete", username, map[string]any{"username": username}) {
		return
	}
	s.redisPasswords.Lock()
	defer s.redisPasswords.Unlock()
	ctx, cancel := context.WithTimeout(r.Context(), redisUsersTimeout)
	defer cancel()
	meta := map[string]any{"username": username}
	if s.redis == nil {
		_ = s.audit.Record(actor, "redis.user.delete", username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
		return
	}
	persisted, err := s.redis.DeleteUser(ctx, username)
	if err != nil {
		_ = s.audit.Record(actor, "redis.user.delete", username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeRedisEnableError(w, r, err)
		return
	}
	s.forgetRedisPassword(r, username)
	meta["persisted"] = persisted
	if err := s.audit.Record(actor, "redis.user.delete", username, "success", requestID(r), requestClientIP(r), meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, redisUserDeleteResponse{ACLPersisted: persisted, RequestID: requestID(r)})
}

func (s *Server) handleRedisUserEnable(w http.ResponseWriter, r *http.Request) {
	s.setRedisUserEnabled(w, r, true)
}

func (s *Server) handleRedisUserDisable(w http.ResponseWriter, r *http.Request) {
	s.setRedisUserEnabled(w, r, false)
}

func (s *Server) setRedisUserEnabled(w http.ResponseWriter, r *http.Request, enabled bool) {
	username, err := parseRedisUsernameParam(chi.URLParam(r, "username"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username")
		return
	}
	action := "redis.user.disable"
	if enabled {
		action = "redis.user.enable"
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisUsersTimeout)
	defer cancel()
	actor := actorFrom(r)
	meta := map[string]any{"username": username}
	if s.redis == nil {
		_ = s.audit.Record(actor, action, username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
		return
	}
	user, err := s.redis.SetEnabled(ctx, username, enabled)
	if err != nil {
		_ = s.audit.Record(actor, action, username, "failure", requestID(r), requestClientIP(r), meta)
		s.writeRedisEnableError(w, r, err)
		return
	}
	meta["persisted"] = user.Persisted
	if user.Ended != nil {
		meta["connections_ended"] = *user.Ended
	}
	if err := s.audit.Record(actor, action, username, "success", requestID(r), requestClientIP(r), meta); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, redisUserEnableResponse{
		User:         toRedisUserDetail(user.User),
		ACLPersisted: user.Persisted,
		ended:        ended{user.Ended},
		RequestID:    requestID(r),
	})
}

func (s *Server) writeRedisEnableError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, redisadmin.ErrProtectedUser):
		s.writeError(w, r, http.StatusForbidden, CodeProtectedResource, "This Redis user is protected")
	case errors.Is(err, redisadmin.ErrNotFound):
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
	case errors.Is(err, redisadmin.ErrInvalidUsername):
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username")
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisProblem(err))
	}
}

func (s *Server) writeRedisUpdateError(w http.ResponseWriter, r *http.Request, err error) {
	var byHand *redisadmin.ByHandError
	switch {
	case errors.As(err, &byHand):
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, "Somebody gave this user rules by hand, and saving takes them away: "+
			strings.Join(byHand.Rules, " ")+". Nothing was changed. Load the user again to see them", map[string]string{"drop_rules": "required"})
	case errors.Is(err, redisadmin.ErrInvalidPrefix):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid key pattern", map[string]string{"key_pattern": "invalid"})
	case errors.Is(err, redisadmin.ErrInvalidPreset):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid preset", map[string]string{"preset": "invalid"})
	case errors.Is(err, redisadmin.ErrInvalidQueueKind):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid queue kind", map[string]string{"queue_kind": "invalid"})
	case errors.Is(err, redisadmin.ErrInvalidCommands):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid commands", map[string]string{"commands": "invalid"})
	case errors.Is(err, redisadmin.ErrProtectedUser):
		s.writeError(w, r, http.StatusForbidden, CodeProtectedResource, "This Redis user is protected")
	case errors.Is(err, redisadmin.ErrNotFound):
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
	case errors.Is(err, redisadmin.ErrInvalidUsername):
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username")
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisProblem(err))
	}
}

func redisUpdateAuditMeta(username, keyPattern, preset, queueKind string) map[string]any {
	meta := map[string]any{"username": username}
	if keyPattern != "" {
		meta["key_pattern"] = keyPattern
	}
	switch preset {
	case redisadmin.PresetApp, redisadmin.PresetCacheReadWrite, redisadmin.PresetReadOnly, redisadmin.PresetCustom:
		if queueKind == "" {
			meta["preset"] = preset
		}
	case redisadmin.PresetQueueWorker:
		meta["preset"] = preset
		switch queueKind {
		case redisadmin.QueueLists, redisadmin.QueueStreams, redisadmin.QueueSortedSets:
			meta["queue_kind"] = queueKind
		}
	}
	return meta
}

func (s *Server) writeRedisCreateError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, redisadmin.ErrInvalidUsername):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username", map[string]string{"username": "invalid"})
	case errors.Is(err, redisadmin.ErrInvalidPrefix):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid key pattern", map[string]string{"key_pattern": "invalid"})
	case errors.Is(err, redisadmin.ErrInvalidPreset):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid preset", map[string]string{"preset": "invalid"})
	case errors.Is(err, redisadmin.ErrInvalidQueueKind):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid queue kind", map[string]string{"queue_kind": "invalid"})
	case errors.Is(err, redisadmin.ErrInvalidCommands):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid commands", map[string]string{"commands": "invalid"})
	case errors.Is(err, redisadmin.ErrProtectedUser):
		s.writeError(w, r, http.StatusForbidden, CodeProtectedResource, "This Redis user is protected")
	case errors.Is(err, redisadmin.ErrConflict):
		s.writeError(w, r, http.StatusConflict, CodeConflict, "Redis user already exists")
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisProblem(err))
	}
}

func redisCreateAuditMeta(username, keyPattern, preset, queueKind string) map[string]any {
	meta := map[string]any{
		"username":    username,
		"key_pattern": keyPattern,
	}
	if preset == "" {
		preset = redisadmin.PresetCacheReadWrite
	}
	switch preset {
	case redisadmin.PresetApp, redisadmin.PresetCacheReadWrite, redisadmin.PresetReadOnly, redisadmin.PresetCustom:
		if queueKind == "" {
			meta["preset"] = preset
		}
	case redisadmin.PresetQueueWorker:
		switch queueKind {
		case redisadmin.QueueLists, redisadmin.QueueStreams, redisadmin.QueueSortedSets:
			meta["preset"] = preset
			meta["queue_kind"] = queueKind
		}
	}
	return meta
}

func (s *Server) handleRedisUser(w http.ResponseWriter, r *http.Request) {
	username, err := parseRedisUsernameParam(chi.URLParam(r, "username"))
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid username")
		return
	}
	if s.redis == nil {
		s.writeJSON(w, r, http.StatusOK, redisUserBody{State: "not_configured", RequestID: requestID(r)})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisUsersTimeout)
	defer cancel()
	user, err := s.redis.GetUser(ctx, username)
	if errors.Is(err, redisadmin.ErrNotConfigured) {
		s.writeJSON(w, r, http.StatusOK, redisUserBody{State: "not_configured", RequestID: requestID(r)})
		return
	}
	if errors.Is(err, redisadmin.ErrNotFound) {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
		return
	}
	if err != nil {
		s.writeJSON(w, r, http.StatusOK, redisUserBody{
			State:     "unavailable",
			Reason:    redisFailureReason(err),
			RequestID: requestID(r),
		})
		return
	}
	detail := toRedisUserDetail(user)
	s.writeJSON(w, r, http.StatusOK, redisUserBody{
		State:     "ok",
		User:      &detail,
		RequestID: requestID(r),
	})
}

func redisFailureReason(err error) string {
	var refused redisadmin.Unavailable
	if errors.As(err, &refused) {
		return refused.Reason
	}
	return "unreachable"
}

// redisProblem is what Redis answered instead of doing it, or that it did not answer.
func redisProblem(err error) string {
	var refused redisadmin.Unavailable
	if errors.As(err, &refused) {
		return refused.Message
	}
	return redisUnavailableMessage
}

func toRedisUserSummary(u redisadmin.User) redisUserSummary {
	out := redisUserSummary{
		Username:     u.Username,
		Enabled:      u.Enabled,
		KeyPattern:   u.KeyPattern,
		Preset:       u.Preset,
		Protected:    u.Protected,
		RuleFidelity: u.RuleFidelity,
	}
	if u.Preset == redisadmin.PresetQueueWorker {
		out.QueueKind = u.QueueKind
	}
	return out
}

func toRedisUserDetail(u redisadmin.User) redisUserDetail {
	out := redisUserDetail{
		Username:     u.Username,
		Enabled:      u.Enabled,
		KeyPattern:   u.KeyPattern,
		Preset:       u.Preset,
		Protected:    u.Protected,
		RuleFidelity: u.RuleFidelity,
		Commands:     orEmpty(u.Commands),
		Categories:   orEmpty(u.Categories),
		Channels:     orEmpty(u.Channels),
		ByHand:       orEmpty(u.ByHand),
	}
	if u.Preset == redisadmin.PresetQueueWorker {
		out.QueueKind = u.QueueKind
	}
	return out
}

func parseRedisUsernameParam(raw string) (string, error) {
	name, err := url.PathUnescape(raw)
	if err != nil {
		return "", err
	}
	if name == "" || name == "/" || name == ".." || strings.Contains(name, "/") {
		return "", errors.New("invalid username")
	}
	n := utf8.RuneCountInString(name)
	if n < 1 || n > 64 {
		return "", errors.New("invalid username")
	}
	for _, r := range name {
		if unicode.IsControl(r) {
			return "", errors.New("invalid username")
		}
		if !isRedisUsernameRune(r) {
			return "", errors.New("invalid username")
		}
	}
	return name, nil
}

func isRedisUsernameRune(r rune) bool {
	return (r >= 'A' && r <= 'Z') || (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-'
}
