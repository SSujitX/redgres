package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/postgresadmin"
	"github.com/SSujitX/redgres/internal/servercare"
)

const (
	careMissing   = "The job that looks after this server is not installed here"
	careBusy      = "Something is already being done on this server. Try again when it is finished."
	careChanged   = "This is not what the server needs any more. Look at the new list first."
	careUnwritten = "The request could not be given to the server. Nothing was changed."
	careNoOutput  = "What the action printed cannot be read right now"

	extensionChanged   = "This is not what the installation would bring any more. Look at the new list first."
	extensionNoProject = "There is no project database with this name"
	extensionVersion   = "PostgreSQL offers another version of this extension now. Look at the page again first."
	extensionElsewhere = "Somebody set by hand which libraries PostgreSQL loads at its start. Redgres leaves that alone."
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
var careField = map[servercare.Action]string{servercare.Update: "scope", servercare.Clean: "parts", servercare.Restart: "service", servercare.Upgrade: "version",
	servercare.ExtensionInstall: "extension", servercare.ExtensionOn: "extension", servercare.ExtensionOff: "extension", servercare.ExtensionLoad: "extension", servercare.ExtensionUpdate: "extension"}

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
			Extension     string             `json:"extension"`
			Database      string             `json:"database"`
			Targets       []string           `json:"targets"`
			OwnerPassword string             `json:"owner_password"`
		}
		if err := decodeJSON(r, &body); err != nil && !(action == servercare.Check && errors.Is(err, io.EOF)) {
			s.writeDecodeError(w, r, err)
			return
		}
		id := make([]byte, 16)
		_, _ = rand.Read(id) // never fails
		request := servercare.Request{ID: hex.EncodeToString(id), At: time.Now().UTC(), Action: action,
			Plan: body.Plan, Scope: body.Scope, Databases: body.Databases, Parts: body.Parts, Service: body.Service, Version: body.Version,
			Extension: body.Extension, Database: body.Database, Targets: body.Targets}
		if request.Validate() != nil {
			s.writeCareInvalid(w, r, request)
			return
		}
		if named := databasesOf(request); len(named) > 0 && slices.ContainsFunc(named, postgresadmin.NewPolicy(s.liveConfig()).DatabaseDenied) {
			s.writeError(w, r, http.StatusForbidden, CodeProtectedResource, "This PostgreSQL name is protected")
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
			changed := careChanged
			if request.Action == servercare.ExtensionInstall {
				changed = extensionChanged
			}
			s.writeError(w, r, http.StatusConflict, CodeConflict, changed)
			return
		}
		if s.extensionRefused(w, r, request) {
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

// databasesOf are the project databases that a request names.
func databasesOf(request servercare.Request) []string {
	if request.Database != "" {
		return []string{request.Database}
	}
	return request.Targets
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
	case servercare.ExtensionInstall:
		// An extension that is installed, or that cannot be from here, has no plan.
		if state := s.readCareState(); state != nil {
			for _, found := range state.Extensions {
				if found.Name == request.Extension {
					return found.Plan == request.Plan
				}
			}
		}
		return false
	}
	return true
}

// extensionRefused answers what the console knows itself against turning an
// extension on or off, updating it, or loading one at the start, and says whether it did. It
// does not ask whether the extension is installed: what PostgreSQL offers counts,
// and the job sees that better than the last look (ADR-028, point 12).
func (s *Server) extensionRefused(w http.ResponseWriter, r *http.Request, request servercare.Request) bool {
	switch request.Action {
	case servercare.ExtensionLoad:
		if state := s.readCareState(); state != nil && state.Preload == servercare.PreloadElsewhere {
			s.writeError(w, r, http.StatusConflict, CodeConflict, extensionElsewhere)
			return true
		}
	case servercare.ExtensionOn, servercare.ExtensionOff, servercare.ExtensionUpdate:
		var live *postgresadmin.Projects
		if catalog, ok := s.postgres.(projectCatalog); ok {
			ctx, cancel := context.WithTimeout(r.Context(), projectsWait)
			if found, err := catalog.Projects(ctx); err == nil {
				live = &found
			}
			cancel()
		}
		if live == nil {
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
			return true
		}
		if slices.ContainsFunc(databasesOf(request), func(name string) bool { return !live.Databases[name] }) {
			s.writeError(w, r, http.StatusConflict, CodeConflict, extensionNoProject)
			return true
		}
		if request.Action != servercare.ExtensionUpdate {
			return false
		}
		// What the owner saw is what PostgreSQL still offers. The job asks that again.
		offered, err := "", postgresadmin.ErrNotConfigured
		if catalog, ok := s.postgres.(extensionOffer); ok {
			offered, err = catalog.OfferedExtension(r.Context(), request.Extension)
		}
		switch {
		case err != nil:
			s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "PostgreSQL is unavailable")
			return true
		case offered != request.Version:
			s.writeError(w, r, http.StatusConflict, CodeConflict, extensionVersion)
			return true
		}
	}
	return false
}

func (s *Server) writeCareInvalid(w http.ResponseWriter, r *http.Request, request servercare.Request) {
	field := careField[request.Action]
	if request.Plan != "" || field == "scope" || field == "parts" || request.Action == servercare.ExtensionInstall {
		withPlan := request
		withPlan.Plan = strings.Repeat("0", 32)
		if withPlan.Validate() == nil {
			field = "plan"
		}
	}
	if request.Action == servercare.ExtensionOn || request.Action == servercare.ExtensionOff {
		withDatabase := request
		withDatabase.Database = "a"
		if withDatabase.Validate() == nil {
			field = "database"
		}
	}
	if request.Action == servercare.ExtensionUpdate {
		withTargets, withVersion := request, request
		withTargets.Targets, withVersion.Version = []string{"a"}, "1"
		if withTargets.Validate() == nil {
			field = "targets"
		} else if withVersion.Validate() == nil {
			field = "version"
		}
	}
	var fields map[string]string
	if field != "" {
		fields = map[string]string{field: "invalid"}
	}
	s.writeErrorFields(w, r, http.StatusBadRequest, CodeValidationError, "This action does not exist", fields)
}
