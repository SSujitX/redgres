package httpapi

import (
	"errors"
	"net"
	"net/http"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/apikeys"
	"github.com/SSujitX/redgres/internal/audit"
	"github.com/go-chi/chi/v5"
)

const (
	keyMakeInsecureMessage = "Open the console over HTTPS or an SSH port forward to make a key. It would travel unprotected here."
	keyNameMessage         = "Use 1 to 60 letters, digits, spaces, dots, dashes or underscores. Begin and end with a letter or digit."
	keyCapabilitiesMessage = "Choose from the capabilities a key can have."
	keyDaysMessage         = "Choose between 1 and 365 days."
	keyNameUsedMessage     = "Another key has this name."
	keyLimitMessage        = "There are 50 keys. Delete one that is no longer used."
)

type apiKeyJSON struct {
	ID           string     `json:"id"`
	Name         string     `json:"name"`
	Prefix       string     `json:"prefix"`
	Capabilities []string   `json:"capabilities"`
	CreatedAt    time.Time  `json:"created_at"`
	ExpiresAt    time.Time  `json:"expires_at"`
	LastUsedAt   *time.Time `json:"last_used_at"`
	LastUsedFrom *string    `json:"last_used_from"`
	Expired      bool       `json:"expired"`
}

func toAPIKeyJSON(key apikeys.Key, now time.Time) apiKeyJSON {
	out := apiKeyJSON{
		ID: key.ID, Name: key.Name, Prefix: key.Prefix, Capabilities: key.Capabilities,
		CreatedAt: key.CreatedAt, ExpiresAt: key.ExpiresAt, Expired: key.Expired(now),
	}
	if !key.LastUsedAt.IsZero() {
		out.LastUsedAt, out.LastUsedFrom = &key.LastUsedAt, &key.LastUsedFrom
	}
	return out
}

// apiAddress says where a client reaches this API.
type apiAddress struct {
	HTTPS    *string `json:"https"`
	Loopback string  `json:"loopback"`
}

func (s *Server) apiAddress(r *http.Request) apiAddress {
	address := s.cfg.Address
	// A listener on every interface is reached at the server itself too, but 0.0.0.0 is no address to open.
	if host, port, err := net.SplitHostPort(address); err == nil && (host == "" || net.ParseIP(host).IsUnspecified()) {
		address = net.JoinHostPort("127.0.0.1", port)
	}
	out := apiAddress{Loopback: "http://" + address}
	for _, base := range []string{s.configuredConsoleOrigin(r.Context()), s.liveConfig().BaseURL} {
		if strings.HasPrefix(base, "https://") {
			base = strings.TrimSuffix(base, "/")
			out.HTTPS = &base
			break
		}
	}
	return out
}

type apiKeysBody struct {
	Keys      []apiKeyJSON `json:"keys"`
	Limit     int          `json:"limit"`
	Endpoint  apiAddress   `json:"endpoint"`
	Secure    bool         `json:"secure"`
	RequestID string       `json:"request_id"`
}

func (s *Server) handleAPIKeys(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	stored, err := apikeys.Store{DB: s.db}.List(now)
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	keys := make([]apiKeyJSON, 0, len(stored))
	for _, key := range stored {
		keys = append(keys, toAPIKeyJSON(key, now))
	}
	s.writeJSON(w, r, http.StatusOK, apiKeysBody{Keys: keys, Limit: apikeys.MaxKeys, Endpoint: s.apiAddress(r), Secure: s.waySecure(r), RequestID: requestID(r)})
}

type apiKeyCreateRequest struct {
	Name          string   `json:"name"`
	Capabilities  []string `json:"capabilities"`
	ExpiresInDays int      `json:"expires_in_days"`
	OwnerPassword string   `json:"owner_password"`
}

type apiKeyCreatedBody struct {
	Key       apiKeyJSON `json:"key"`
	Secret    string     `json:"secret"`
	RequestID string     `json:"request_id"`
}

func (s *Server) handleAPIKeyCreate(w http.ResponseWriter, r *http.Request) {
	if !s.waySecure(r) {
		s.writeError(w, r, http.StatusForbidden, CodeInsecureTransport, keyMakeInsecureMessage)
		return
	}
	var body apiKeyCreateRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	capabilities, capabilitiesOK := apikeys.Normalize(body.Capabilities)
	fields, message := map[string]string{}, ""
	for _, check := range []struct {
		ok            bool
		field, detail string
	}{
		{apikeys.NameOK(body.Name), "name", keyNameMessage},
		{capabilitiesOK, "capabilities", keyCapabilitiesMessage},
		{apikeys.DaysOK(body.ExpiresInDays), "expires_in_days", keyDaysMessage},
	} {
		if !check.ok {
			fields[check.field] = "invalid"
			if message == "" {
				message = check.detail
			}
		}
	}
	if len(fields) > 0 {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, message, fields)
		return
	}
	now := time.Now()
	meta := map[string]any{"name": body.Name, "capabilities": strings.Join(capabilities, " "), "expires_at": now.UTC().AddDate(0, 0, body.ExpiresInDays).Format(time.DateOnly)}
	if !s.reauthenticate(w, r, body.OwnerPassword, "apikey.create", body.Name, meta) {
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	defer func() { _ = tx.Rollback() }()
	key, secret, err := apikeys.CreateTx(tx, body.Name, capabilities, body.ExpiresInDays, now)
	switch {
	case errors.Is(err, apikeys.ErrNameUsed):
		s.writeErrorFields(w, r, http.StatusConflict, CodeConflict, keyNameUsedMessage, map[string]string{"name": "taken"})
		return
	case errors.Is(err, apikeys.ErrTooMany):
		s.writeError(w, r, http.StatusConflict, CodeConflict, keyLimitMessage)
		return
	}
	if err == nil {
		err = audit.RecordTx(tx, actorFrom(r), "apikey.create", key.Name, "success", requestID(r), requestClientIP(r), meta)
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusCreated, apiKeyCreatedBody{Key: toAPIKeyJSON(key, now), Secret: secret, RequestID: requestID(r)})
}

// handleAPIKeyDelete asks for no password: it only takes rights away.
func (s *Server) handleAPIKeyDelete(w http.ResponseWriter, r *http.Request) {
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	defer func() { _ = tx.Rollback() }()
	name, err := apikeys.DeleteTx(tx, chi.URLParam(r, "id"))
	if errors.Is(err, apikeys.ErrUnknown) {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
		return
	}
	if err == nil {
		err = audit.RecordTx(tx, actorFrom(r), "apikey.delete", name, "success", requestID(r), requestClientIP(r), map[string]any{"name": name})
	}
	if err == nil {
		err = tx.Commit()
	}
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"deleted": true, "request_id": requestID(r)})
}
