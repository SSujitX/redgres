package httpapi

import (
	"errors"
	"net/http"
	"time"

	"github.com/SSujitX/redgres/internal/auth"
)

const (
	maxSetupCheckBytes = 1 << 10
	maxSetupBytes      = 8 << 10 // a password of 1024 bytes can be six times that long in JSON

	setupLinkMessage    = "This link does not work. It was used already or is too old."
	setupLimitedMessage = "Too many attempts. Try again later."
)

type setupCheckRequest struct {
	Token string `json:"token"`
}

type setupRequest struct {
	Token    string `json:"token"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// readSetup does what comes before the link itself: only the page of the console
// may ask, with a small body, and never with an API key, whatever the key is.
func (s *Server) readSetup(w http.ResponseWriter, r *http.Request, limit int64, body any) bool {
	if _, byKey := bearerToken(r); byKey {
		s.writeError(w, r, http.StatusForbidden, CodeConsoleOnly, consoleSetup)
		return false
	}
	if !s.originAllowed(r) {
		s.writeError(w, r, http.StatusForbidden, CodeCSRFInvalid, originFailedMessage)
		return false
	}
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := decodeJSON(r, body); err != nil {
		s.writeDecodeError(w, r, err)
		return false
	}
	return true
}

// checkSetupLink answers the request and returns false unless the link is good.
// An attempt counts before the link is looked at, and a good one clears them.
func (s *Server) checkSetupLink(w http.ResponseWriter, r *http.Request, token string, now time.Time) bool {
	if !s.reserveSetupAttempt(w, r, now) {
		return false
	}
	err := auth.CheckSetupLink(s.db, token, now)
	if err == nil {
		err = auth.AttemptStore{DB: s.db}.RecordSetupSuccess(visitorFrom(r).counted(), now)
	}
	if err != nil {
		s.writeSetupError(w, r, err)
	}
	return err == nil
}

// reserveSetupAttempt counts an attempt of this address, or answers the request
// and returns false when there were too many.
func (s *Server) reserveSetupAttempt(w http.ResponseWriter, r *http.Request, now time.Time) bool {
	err := auth.AttemptStore{DB: s.db}.ReserveSetupFailure(visitorFrom(r).counted(), now)
	if err == nil {
		return true
	}
	remaining := auth.RateLimitRemaining(err)
	if remaining <= 0 {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return false
	}
	if s.lockouts.first("setup|"+visitorFrom(r).counted(), now, remaining) {
		_ = s.audit.Record("", "owner.create", "", "rate_limited", requestID(r), requestClientIP(r), map[string]any{"how": "browser"})
	}
	writeRetryAfter(w, remaining)
	s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, setupLimitedMessage)
	return false
}

func (s *Server) writeSetupError(w http.ResponseWriter, r *http.Request, err error) {
	weak := func(field, reason, message string) {
		s.writeErrorFields(w, r, http.StatusUnprocessableEntity, CodeValidationError, message, map[string]string{field: reason})
	}
	switch {
	case errors.Is(err, auth.ErrSetupLink):
		s.writeError(w, r, http.StatusForbidden, CodeSetupLinkInvalid, setupLinkMessage)
	case errors.Is(err, auth.ErrInvalidUsername):
		weak("username", "invalid", "Username is not valid")
	case errors.Is(err, auth.ErrWeakPassword):
		weak("password", "too_weak", "Password does not meet the strength policy")
	case errors.Is(err, auth.ErrPasswordTooLong):
		weak("password", "too_long", "Password is too long")
	default:
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
	}
}

// handleSetupCheck says whether a setup link still works. It changes nothing.
func (s *Server) handleSetupCheck(w http.ResponseWriter, r *http.Request) {
	var body setupCheckRequest
	if !s.readSetup(w, r, maxSetupCheckBytes, &body) || !s.checkSetupLink(w, r, body.Token, time.Now().UTC()) || !s.setupIsFree(w, r) {
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// handleSetup makes the owner of a server that has none (ADR-022). The password
// is hashed only for somebody who has a good link.
func (s *Server) handleSetup(w http.ResponseWriter, r *http.Request) {
	var body setupRequest
	if !s.readSetup(w, r, maxSetupBytes, &body) || !s.checkSetupLink(w, r, body.Token, time.Now().UTC()) || !s.setupIsFree(w, r) {
		return
	}
	hash, err := auth.HashOwnerPassword(body.Username, body.Password)
	if err != nil {
		s.writeSetupError(w, r, err)
		return
	}
	owner := auth.SetupOwner{Username: body.Username, PasswordHash: hash, ClientIP: requestClientIP(r), RequestID: requestID(r)}
	issued, err := auth.CreateOwnerWithLink(s.db, body.Token, owner, s.cfg.SessionTTL, s.cfg.AbsoluteSessionTTL, time.Now().UTC())
	if err != nil {
		s.writeSetupError(w, r, err)
		return
	}
	s.writeSignedIn(w, r, issued)
}
