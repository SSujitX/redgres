package httpapi

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"
)

const (
	CodeUnauthorized          = "unauthorized"
	CodeForbidden             = "forbidden"
	CodeCSRFInvalid           = "csrf_invalid"
	CodeRateLimited           = "rate_limited"
	CodeValidationError       = "validation_error"
	CodeProtectedResource     = "protected_resource"
	CodeConflict              = "conflict"
	CodeNotFound              = "not_found"
	CodeMethodNotAllowed      = "method_not_allowed"
	CodeReauthRequired        = "reauth_required"
	CodePasswordNeeded        = "password_needed"
	CodeCodeWrong             = "code_wrong"
	CodeSignInExpired         = "sign_in_expired"
	CodeDependencyUnavailable = "dependency_unavailable"
	CodeOutcomeUnknown        = "outcome_unknown"
	CodeOperationInProgress   = "operation_in_progress"
	CodeInsecureTransport     = "insecure_transport"
	CodeConsoleOnly           = "console_only"
	CodeSetupLinkInvalid      = "setup_link_invalid"
	CodeInternal              = "internal"
)

type apiError struct {
	Code    string            `json:"code"`
	Message string            `json:"message"`
	Fields  map[string]string `json:"fields,omitempty"`
}

type errorBody struct {
	Error     apiError `json:"error"`
	RequestID string   `json:"request_id"`
}

func (s *Server) writeJSON(w http.ResponseWriter, r *http.Request, status int, payload any) {
	body, err := json.Marshal(payload)
	if err != nil {
		s.log.Error("answer not written", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
		fallback, _ := json.Marshal(errorBody{
			Error:     apiError{Code: CodeInternal, Message: "Internal server error"},
			RequestID: requestID(r),
		})
		if w.Header().Get("Cache-Control") == "" {
			w.Header().Set("Cache-Control", "no-store")
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = w.Write(append(fallback, '\n'))
		return
	}
	if w.Header().Get("Cache-Control") == "" {
		w.Header().Set("Cache-Control", "no-store")
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write(append(body, '\n'))
}

func (s *Server) writeError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	s.writeErrorFields(w, r, status, code, message, nil)
}

func (s *Server) writeErrorFields(w http.ResponseWriter, r *http.Request, status int, code, message string, fields map[string]string) {
	s.writeJSON(w, r, status, errorBody{
		Error:     apiError{Code: code, Message: message, Fields: fields},
		RequestID: requestID(r),
	})
}

// writePasswordHidden answers when the audit log did not take a new password. It is not
// given out then, but the change stands, so nobody may think that nothing happened.
func (s *Server) writePasswordHidden(w http.ResponseWriter, r *http.Request, done string, saved bool) {
	state, way := "saved, but not shown", "Reveal"
	if !saved {
		state, way = "neither saved nor shown", "Rotate"
	}
	s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, done+" The new password is "+state+
		", because Redgres could not write its audit log. Most often the disk is full: make room, then use "+way+".")
}

func isAPIPath(path string) bool {
	path = strings.TrimRight(path, "/")
	return path == "/api" || strings.HasPrefix(path, "/api/")
}
