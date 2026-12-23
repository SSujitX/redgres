package httpapi

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	careMissing   = "The job that looks after this server is not installed here"
	careBusy      = "Something is already being done on this server. Try again when it is finished."
	careChanged   = "This is not what the server needs any more. Look at the new list first."
	careUnwritten = "The request could not be given to the server. Nothing was changed."
	careNoOutput  = "What the action printed cannot be read right now"
)

type serverCareBody struct {
	Available bool              `json:"available"`
	State     *servercare.State `json:"state"`
	Run       *careRun          `json:"run"`
	RequestID string            `json:"request_id"`
}

func (s *Server) handleServerCare(w http.ResponseWriter, r *http.Request) {
	body := serverCareBody{Available: s.care.available(), RequestID: requestID(r)}
	if body.Available {
		ask, err := loadCareAsked(s.db)
		if err != nil {
			s.noteCareFailure("request", err)
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
			return
		}
		body.State = s.readCareState()
		_, body.Run = s.careNow(ask, time.Now())
	}
	s.writeJSON(w, r, http.StatusOK, body)
}

func (s *Server) handleServerCareOutput(w http.ResponseWriter, r *http.Request) {
	ask, err := loadCareAsked(s.db)
	if err != nil {
		s.noteCareFailure("request", err)
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	text, cut := "", false
	// An action that did not begin printed nothing; the file is from the one before.
	if _, run := s.careNow(ask, time.Now()); run != nil && !run.Waiting && run.Failed != careNotStarted {
		if text, cut, err = s.careOutput(); err != nil {
			s.noteCareFailure("output", err)
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, careNoOutput)
			return
		}
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"text": text, "cut": cut, "request_id": requestID(r)})
}

// careField is the field that makes the request of an action, for the errors.
var careField = map[servercare.Action]string{servercare.Update: "scope", servercare.Clean: "parts", servercare.Restart: "service", servercare.Upgrade: "version"}

// handleServerCareAction asks the root job for one action. The job checks all of
// it again; the console only keeps mistakes and old plans away from it.
func (s *Server) handleServerCareAction(action servercare.Action) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Plan          string             `json:"plan"`
			Scope         servercare.Scope   `json:"scope"`
			Databases     bool               `json:"databases"`
			Parts         []servercare.Part  `json:"parts"`
			Service       servercare.Service `json:"service"`
			Version       string             `json:"version"`
			OwnerPassword string             `json:"owner_password"`
		}
		if err := decodeJSON(r, &body); err != nil && !(action == servercare.Check && errors.Is(err, io.EOF)) {
			s.writeDecodeError(w, r, err)
			return
		}
		id := make([]byte, 16)
		_, _ = rand.Read(id) // never fails
		request := servercare.Request{ID: hex.EncodeToString(id), At: time.Now().UTC(), Action: action,
			Plan: body.Plan, Scope: body.Scope, Databases: body.Databases, Parts: body.Parts, Service: body.Service, Version: body.Version}
		if request.Validate() != nil {
			s.writeCareInvalid(w, r, request)
			return
		}
		if !s.care.available() {
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, careMissing)
			return
		}
		// Held until the request is written: two of them must not overtake each other.
		s.careMu.Lock()
		defer s.careMu.Unlock()
		before, _, err := s.settleCare(time.Now())
		if err != nil {
			s.noteCareFailure("request", err)
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
			return
		}
		if asked, last := s.careNow(before, time.Now()); asked.busy() || last.busy() {
			s.writeError(w, r, http.StatusConflict, CodeOperationInProgress, careBusy)
			return
		}
		if !s.careUpToDate(request) {
			s.writeError(w, r, http.StatusConflict, CodeConflict, careChanged)
			return
		}
		if action != servercare.Check && !s.reauthenticate(w, r, body.OwnerPassword, careAction(request), careTarget(request), careMeta(request)) {
			return
		}
		request.At = time.Now().UTC() // the password took a moment
		ask := &careAsked{request: request, actor: sessionFrom(r).Username, requestID: requestID(r), clientIP: requestClientIP(r)}
		if err := ask.begin(s.db); err != nil {
			s.noteCareFailure("request", err)
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
			return
		}
		if err := writeCareRequest(s.care.request, request); err != nil {
			s.log.Error("server care request not written", slog.String("error", err.Error()), slog.String("request_id", requestID(r)))
			run := careRunOf(request)
			run.EndedAt, run.Failed = &request.At, careNotStarted
			if err := ask.end(s.db, run); err != nil {
				s.noteCareFailure("request", err)
			}
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, careUnwritten)
			return
		}
		select {
		case s.careWake <- struct{}{}:
		default: // it has not looked since the last one
		}
		s.writeJSON(w, r, http.StatusAccepted, map[string]string{"id": request.ID, "request_id": requestID(r)})
	}
}

// careUpToDate compares what the owner saw with what the last look found.
func (s *Server) careUpToDate(request servercare.Request) bool {
	switch request.Action {
	case servercare.Update, servercare.Clean:
		state := s.readCareState()
		return state != nil && state.Plan == request.Plan
	case servercare.Upgrade:
		state := s.readCareState()
		return state != nil && state.Release.Newer && state.Release.Latest == request.Version
	}
	return true
}

func (s *Server) writeCareInvalid(w http.ResponseWriter, r *http.Request, request servercare.Request) {
	field := careField[request.Action]
	if request.Plan != "" || field == "scope" || field == "parts" {
		withPlan := request
		withPlan.Plan = strings.Repeat("0", 32)
		if withPlan.Validate() == nil {
			field = "plan"
		}
	}
	var fields map[string]string
	if field != "" {
		fields = map[string]string{field: "invalid"}
	}
	s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "This action does not exist", fields)
}
