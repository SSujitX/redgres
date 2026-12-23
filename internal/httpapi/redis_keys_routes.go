package httpapi

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/changes"
	"github.com/SSujitX/redgres/internal/redisadmin"
)

const (
	redisKeysTimeout = 8 * time.Second

	redisKeyEditOffMessage   = "Changing Redis keys is turned off."
	redisKeyDeleteOffMessage = "Deleting Redis keys is turned off."
	redisKeyConflictMessage  = "This key changed since you loaded it. Nothing was saved. Discard your changes to see it as it is now."
	redisKeyMovedMessage     = "This key changed while it was read. Load it again."
	redisKeyGoneMessage      = "This key no longer exists."
	redisKeyDeniedMessage    = "Redis does not allow this for the administrative user of Redgres."
	redisKeyRefusedMessage   = "Redis refused the change. Nothing was saved."
	redisKeyNamesMessage     = "Some of these keys have names too long to list. Redgres takes in at most 16 MB of names at once. Search for a prefix that leaves them out."
	redisKeyTooLargeMessage  = "The next entry of this key is too large: over 16 MB, or about 200,000 fields. Redgres does not load it."
	redisKeyNoCompareMessage = "This key holds a value too large for Redgres to load: over 16 MB, or about 200,000 fields. Nothing was saved."
	redisKeyUnknownMessage   = "Redis did not answer in time. Load the key again to see whether the change was saved."
)

var redisKeyID = base64.RawURLEncoding.Strict()

type redisKeyGroup struct {
	Prefix    string `json:"prefix"`
	Printable bool   `json:"printable"`
	Count     int64  `json:"count"`
	Deeper    bool   `json:"deeper"`
}

type redisKeyGroupsBody struct {
	Prefix    string          `json:"prefix"`
	Groups    []redisKeyGroup `json:"groups"`
	Single    int64           `json:"single"`
	Scanned   int64           `json:"scanned"`
	DBSize    int64           `json:"db_size"`
	Complete  bool            `json:"complete"`
	RequestID string          `json:"request_id"`
}

type redisKeyItem struct {
	ID        string  `json:"id"`
	Name      string  `json:"name"`
	Printable bool    `json:"printable"`
	Type      string  `json:"type"`
	TTLMS     *int64  `json:"ttl_ms"`
	SizeBytes int64   `json:"size_bytes"`
	Length    int64   `json:"length"`
	Preview   *string `json:"preview"`
}

type redisKeysBody struct {
	Keys      []redisKeyItem `json:"keys"`
	Cursor    string         `json:"cursor"`
	RequestID string         `json:"request_id"`
}

type redisKeyEntry struct {
	Field     *string `json:"field"`
	Value     string  `json:"value"`
	Cut       bool    `json:"cut"`
	Printable bool    `json:"printable"`
}

type redisKeyValueBody struct {
	Key       redisKeyItem    `json:"key"`
	Text      *string         `json:"text"`
	Cut       bool            `json:"cut"`
	Printable bool            `json:"printable"`
	Entries   []redisKeyEntry `json:"entries"`
	Cursor    string          `json:"cursor"`
	RequestID string          `json:"request_id"`
}

type redisKeyChange struct {
	Op       string  `json:"op"`
	Field    *string `json:"field"`
	Value    *string `json:"value"`
	Expected *string `json:"expected"`
}

type redisKeyEditRequest struct {
	ID            *string          `json:"id"`
	Type          string           `json:"type"`
	OwnerPassword string           `json:"owner_password"`
	Changes       []redisKeyChange `json:"changes"`
}

type redisKeyExpiryRequest struct {
	ID            *string         `json:"id"`
	OwnerPassword string          `json:"owner_password"`
	TTLSeconds    json.RawMessage `json:"ttl_seconds"`
}

type redisKeysDeleteRequest struct {
	IDs           []string `json:"ids"`
	OwnerPassword string   `json:"owner_password"`
}

func toRedisKeyItem(key redisadmin.KeyInfo) redisKeyItem {
	name, printable := redisadmin.PrintableName(key.Name)
	return redisKeyItem{
		ID:        redisKeyID.EncodeToString([]byte(key.Name)),
		Name:      name,
		Printable: printable,
		Type:      key.Type,
		TTLMS:     key.TTLMS,
		SizeBytes: key.SizeBytes,
		Length:    key.Length,
		Preview:   key.Preview,
	}
}

// decodeRedisKeyID accepts the empty text: Redis allows a key without a name.
func decodeRedisKeyID(id string) (string, bool) {
	// The decoder skips line breaks, which would give one key several IDs.
	if strings.ContainsAny(id, "\r\n") {
		return "", false
	}
	raw, err := redisKeyID.DecodeString(id)
	return string(raw), err == nil
}

func (s *Server) handleRedisKeyGroups(w http.ResponseWriter, r *http.Request) {
	query, ok := s.redisKeyQuery(w, r)
	if !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisKeysTimeout)
	defer cancel()
	prefix := query.Get("prefix")
	found, err := s.redis.KeyGroups(ctx, prefix)
	if err != nil {
		s.writeRedisKeyReadError(w, r, err)
		return
	}
	groups := make([]redisKeyGroup, 0, len(found.Groups))
	for _, group := range found.Groups {
		name, printable := redisadmin.PrintableName(group.Prefix)
		groups = append(groups, redisKeyGroup{Prefix: name, Printable: printable, Count: group.Count, Deeper: group.Deeper})
	}
	shown, _ := redisadmin.PrintableName(prefix)
	s.writeJSON(w, r, http.StatusOK, redisKeyGroupsBody{
		Prefix:    shown,
		Groups:    groups,
		Single:    found.Single,
		Scanned:   found.Scanned,
		DBSize:    found.DBSize,
		Complete:  found.Complete,
		RequestID: requestID(r),
	})
}

func (s *Server) handleRedisKeys(w http.ResponseWriter, r *http.Request) {
	query, ok := s.redisKeyQuery(w, r)
	if !ok {
		return
	}
	limit, ok := parseOptionalInt(query.Get("limit"), redisadmin.DefaultKeyPage)
	if !ok || limit < 1 || limit > redisadmin.MaxKeyPage {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid limit", map[string]string{"limit": "invalid"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisKeysTimeout)
	defer cancel()
	filter := redisadmin.KeyFilter{Prefix: query.Get("prefix"), Query: query.Get("q"), Type: query.Get("type")}
	page, err := s.redis.ListKeys(ctx, filter, query.Get("cursor"), limit)
	if err != nil {
		s.writeRedisKeyReadError(w, r, err)
		return
	}
	keys := make([]redisKeyItem, 0, len(page.Keys))
	for _, key := range page.Keys {
		keys = append(keys, toRedisKeyItem(key))
	}
	s.writeJSON(w, r, http.StatusOK, redisKeysBody{Keys: keys, Cursor: page.Cursor, RequestID: requestID(r)})
}

func (s *Server) handleRedisKeyValue(w http.ResponseWriter, r *http.Request) {
	query, ok := s.redisKeyQuery(w, r)
	if !ok {
		return
	}
	name, valid := decodeRedisKeyID(query.Get("id"))
	if !valid || !query.Has("id") {
		s.writeRedisKeyIDError(w, r, "id")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisKeysTimeout)
	defer cancel()
	value, err := s.redis.ReadKey(ctx, name, query.Get("cursor"))
	if err != nil {
		s.writeRedisKeyReadError(w, r, err)
		return
	}
	entries := make([]redisKeyEntry, 0, len(value.Entries))
	for _, entry := range value.Entries {
		entries = append(entries, redisKeyEntry(entry))
	}
	s.writeJSON(w, r, http.StatusOK, redisKeyValueBody{
		Key:       toRedisKeyItem(value.Key),
		Text:      value.Text,
		Cut:       value.Cut,
		Printable: value.Printable,
		Entries:   entries,
		Cursor:    value.Cursor,
		RequestID: requestID(r),
	})
}

// redisKeyQuery refuses a query string that does not decode, because a dropped
// filter would show other keys than asked for.
func (s *Server) redisKeyQuery(w http.ResponseWriter, r *http.Request) (url.Values, bool) {
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid query")
		return nil, false
	}
	if s.redis == nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
		return nil, false
	}
	return query, true
}

func (s *Server) writeRedisKeyIDError(w http.ResponseWriter, r *http.Request, field string) {
	s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid key", map[string]string{field: "invalid"})
}

func (s *Server) writeRedisKeyReadError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, redisadmin.ErrInvalidCursor):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid cursor", map[string]string{"cursor": "invalid"})
	case errors.Is(err, redisadmin.ErrInvalidKeyFilter):
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Invalid filter")
	case errors.Is(err, redisadmin.ErrNotFound):
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, redisKeyGoneMessage)
	case errors.Is(err, redisadmin.ErrConflict):
		s.writeError(w, r, http.StatusConflict, CodeConflict, redisKeyMovedMessage)
	case errors.Is(err, redisadmin.ErrNamesTooLarge):
		s.writeError(w, r, http.StatusConflict, CodeConflict, redisKeyNamesMessage)
	case errors.Is(err, redisadmin.ErrTooLarge):
		s.writeError(w, r, http.StatusConflict, CodeConflict, redisKeyTooLargeMessage)
	case errors.Is(err, redisadmin.ErrPermissionDenied):
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, redisKeyDeniedMessage)
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
	}
}

func (s *Server) writeRedisKeyChangeError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, redisadmin.ErrInvalidKeyChange):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid change", map[string]string{"changes": "invalid"})
	case errors.Is(err, redisadmin.ErrUnsupportedType):
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "A key of this type cannot be changed this way", map[string]string{"changes": "invalid"})
	case errors.Is(err, redisadmin.ErrConflict):
		s.writeError(w, r, http.StatusConflict, CodeConflict, redisKeyConflictMessage)
	case errors.Is(err, redisadmin.ErrTooLarge):
		s.writeError(w, r, http.StatusConflict, CodeConflict, redisKeyNoCompareMessage)
	case errors.Is(err, redisadmin.ErrPermissionDenied):
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, redisKeyDeniedMessage)
	case errors.Is(err, redisadmin.ErrRefused):
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisKeyRefusedMessage)
	case errors.Is(err, redisadmin.ErrOutcomeUnknown):
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisKeyUnknownMessage)
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, redisUnavailableMessage)
	}
}

// changeRedisKeys runs one confirmed change: password, Redis, audit. It returns
// true when the caller may answer with success. change fills in meta, which
// holds only the type and counts.
func (s *Server) changeRedisKeys(w http.ResponseWriter, r *http.Request, password, action, target string, meta map[string]any, change func(context.Context) error) bool {
	if !s.reauthenticate(w, r, password, action, target, meta) {
		return false
	}
	ctx, cancel := context.WithTimeout(r.Context(), redisKeysTimeout)
	defer cancel()
	err := redisadmin.ErrNotConfigured
	if s.redis != nil {
		err = change(ctx)
	}
	outcome := "success"
	if err != nil {
		outcome = "failure"
	}
	recorded := s.audit.Record(sessionFrom(r).Username, action, target, outcome, requestID(r), requestClientIP(r), meta)
	if err != nil {
		s.writeRedisKeyChangeError(w, r, err)
		return false
	}
	if recorded != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return false
	}
	return true
}

func (s *Server) handleRedisKeyEdit(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.RedisEdit) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, redisKeyEditOffMessage)
		return
	}
	var body redisKeyEditRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	name, ok := requiredRedisKeyID(body.ID)
	if !ok {
		s.writeRedisKeyIDError(w, r, "id")
		return
	}
	if body.Type == "" {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Send the type of the key as you loaded it", map[string]string{"type": "required"})
		return
	}
	wanted := make([]redisadmin.KeyChange, 0, len(body.Changes))
	for _, change := range body.Changes {
		wanted = append(wanted, redisadmin.KeyChange(change))
	}
	if err := redisadmin.CheckKeyChanges(wanted); err != nil {
		s.writeRedisKeyChangeError(w, r, err)
		return
	}
	var edit redisadmin.KeyEdit
	meta := map[string]any{}
	if !s.changeRedisKeys(w, r, body.OwnerPassword, "redis.keys.update", redisadmin.KeyGroupName(name), meta, func(ctx context.Context) error {
		var err error
		edit, err = s.redis.EditKey(ctx, name, body.Type, wanted)
		if edit.Type != "" {
			meta["type"] = edit.Type
		}
		if err == nil {
			meta["set"], meta["removed"] = edit.Set, edit.Removed
		}
		return err
	}) {
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"changed":    edit.Set + edit.Removed,
		"exists":     edit.Exists,
		"request_id": requestID(r),
	})
}

func (s *Server) handleRedisKeyExpiry(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.RedisEdit) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, redisKeyEditOffMessage)
		return
	}
	var body redisKeyExpiryRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	name, ok := requiredRedisKeyID(body.ID)
	if !ok {
		s.writeRedisKeyIDError(w, r, "id")
		return
	}
	var seconds, ttl *int64
	if text := string(body.TTLSeconds); text != "null" {
		n, err := strconv.ParseInt(text, 10, 64)
		if err != nil || n < 1 || n > redisadmin.MaxKeyTTL {
			s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Invalid expiry", map[string]string{"ttl_seconds": "invalid"})
			return
		}
		ms := n * 1000
		seconds, ttl = &n, &ms
	}
	meta := map[string]any{}
	if !s.changeRedisKeys(w, r, body.OwnerPassword, "redis.keys.expire", redisadmin.KeyGroupName(name), meta, func(ctx context.Context) error {
		keyType, err := s.redis.SetKeyExpiry(ctx, name, seconds)
		if keyType != "" {
			meta["type"] = keyType
		}
		return err
	}) {
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"ttl_ms": ttl, "request_id": requestID(r)})
}

func (s *Server) handleRedisKeysDelete(w http.ResponseWriter, r *http.Request) {
	if !s.changeAllowed(changes.RedisDelete) {
		s.writeError(w, r, http.StatusForbidden, CodeForbidden, redisKeyDeleteOffMessage)
		return
	}
	var body redisKeysDeleteRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if len(body.IDs) < 1 || len(body.IDs) > redisadmin.MaxKeyDeletes {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Select between 1 and 500 keys", map[string]string{"ids": "invalid"})
		return
	}
	names := make([]string, 0, len(body.IDs))
	target := ""
	for i, id := range body.IDs {
		name, ok := decodeRedisKeyID(id)
		if !ok {
			s.writeRedisKeyIDError(w, r, "ids")
			return
		}
		names = append(names, name)
		if group := redisadmin.KeyGroupName(name); i == 0 {
			target = group
		} else if group != target {
			target = "*"
		}
	}
	var deleted int64
	meta := map[string]any{"requested": len(names)}
	if !s.changeRedisKeys(w, r, body.OwnerPassword, "redis.keys.delete", target, meta, func(ctx context.Context) error {
		var err error
		deleted, err = s.redis.DeleteKeys(ctx, names)
		if err == nil {
			meta["deleted"] = deleted
		}
		return err
	}) {
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"deleted": deleted, "request_id": requestID(r)})
}

func requiredRedisKeyID(id *string) (string, bool) {
	if id == nil {
		return "", false
	}
	return decodeRedisKeyID(*id)
}
