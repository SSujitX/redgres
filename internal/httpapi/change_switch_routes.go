package httpapi

import (
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
	"github.com/SSujitX/redgres/internal/changes"
)

const (
	changeSwitchFixedMessage = "This is set on the server and cannot be changed here."

	changeSetByServer  = "server"
	changeSetByConsole = "console"
)

type changeSwitch struct {
	Name    changes.Name `json:"name"`
	Allowed bool         `json:"allowed"`
	SetBy   string       `json:"set_by"`
}

type changeSwitchesBody struct {
	Switches  []changeSwitch `json:"switches"`
	RequestID string         `json:"request_id"`
}

func (s *Server) changeFixed(name changes.Name) bool {
	return s.cfg.FeaturesFixed[name] || s.cfg.FeatureOn(name)
}

// changeAllowed fails closed: a switch that cannot be read is off.
func (s *Server) changeAllowed(name changes.Name) bool {
	if s.changeFixed(name) {
		return s.cfg.FeatureOn(name)
	}
	stored, err := changes.Store{DB: s.db}.Load()
	if err != nil {
		s.log.Error("changes.load", "error", err)
		return false
	}
	return stored[name]
}

func (s *Server) handleChangeSwitches(w http.ResponseWriter, r *http.Request) {
	stored, err := changes.Store{DB: s.db}.Load()
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	switches := make([]changeSwitch, 0, len(changes.Names))
	for _, name := range changes.Names {
		item := changeSwitch{Name: name, Allowed: stored[name], SetBy: changeSetByConsole}
		if s.changeFixed(name) {
			item.Allowed, item.SetBy = s.cfg.FeatureOn(name), changeSetByServer
		}
		switches = append(switches, item)
	}
	s.writeJSON(w, r, http.StatusOK, changeSwitchesBody{Switches: switches, RequestID: requestID(r)})
}

// handleChangeSwitchSet asks for the owner password to allow a kind of change.
// Turning one off only makes the console safer, so it needs none.
func (s *Server) handleChangeSwitchSet(w http.ResponseWriter, r *http.Request) {
	name := changes.Name(chi.URLParam(r, "name"))
	if !changes.Known(name) {
		s.writeError(w, r, http.StatusNotFound, CodeNotFound, "Not found")
		return
	}
	var body struct {
		Allowed       *bool  `json:"allowed"`
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	if body.Allowed == nil {
		s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "Say whether the change is allowed", map[string]string{"allowed": "required"})
		return
	}
	if s.changeFixed(name) {
		s.writeError(w, r, http.StatusConflict, CodeConflict, changeSwitchFixedMessage)
		return
	}
	sess := sessionFrom(r)
	clientIP := requestClientIP(r)
	meta := map[string]any{"allowed": *body.Allowed}
	if *body.Allowed && !s.reauthenticate(w, r, body.OwnerPassword, "settings.change", string(name), meta) {
		return
	}
	tx, err := s.db.BeginTx(r.Context(), nil)
	if err == nil {
		defer func() { _ = tx.Rollback() }()
		err = errors.Join(
			changes.SetTx(tx, name, *body.Allowed, time.Now()),
			audit.RecordTx(tx, sess.Username, "settings.change", string(name), "success", requestID(r), clientIP, meta),
		)
		if err == nil {
			err = tx.Commit()
		}
	}
	if err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"switch":     changeSwitch{Name: name, Allowed: *body.Allowed, SetBy: changeSetByConsole},
		"request_id": requestID(r),
	})
}

// reauthenticate checks the owner password for one action. On a refusal it
// records the failure, answers the request and returns false. An API key passes
// without a password.
func (s *Server) reauthenticate(w http.ResponseWriter, r *http.Request, password, action, target string, meta map[string]any) bool {
	if _, byKey := keyFrom(r); byKey {
		// The owner entered it when they made the key.
		if password != "" {
			s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, keyPasswordMessage, map[string]string{"owner_password": "not_with_key"})
			return false
		}
		return true
	}
	sess := sessionFrom(r)
	clientIP := requestClientIP(r)
	err := auth.Reauthenticate(s.db, sess.Username, password, visitorFrom(r).counted(), time.Now().UTC())
	if err == nil {
		err = auth.Prove(s.db, sess, time.Now().UTC())
	}
	switch {
	case err == nil:
		return true
	case errors.Is(err, auth.ErrRateLimited):
		w.Header().Set("Retry-After", strconv.Itoa(int(auth.RateLimitRemaining(err).Seconds())+1))
		_ = s.audit.Record(sess.Username, action, target, "failure", requestID(r), clientIP, meta)
		s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, reauthLimitedMessage)
	case errors.Is(err, auth.ErrReauthRequired):
		_ = s.audit.Record(sess.Username, action, target, "failure", requestID(r), clientIP, meta)
		s.writeError(w, r, http.StatusForbidden, CodeReauthRequired, "Owner password is incorrect")
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
	}
	return false
}
