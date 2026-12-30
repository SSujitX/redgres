package httpapi

import (
	"bytes"
	"errors"
	"net/http"
	"net/url"
	"time"

	"rsc.io/qr"

	"github.com/SSujitX/redgres/internal/auth"
)

const (
	startingLife = 10 * time.Minute

	twoStepOnMessage       = "The second step is on already. If you got no recovery codes, make new ones."
	twoStepOffMessage      = "The second step is off."
	twoStepExpiredMessage  = "That took too long. Start again, and scan the new code."
	twoStepInsecureMessage = "This connection is not encrypted, so somebody on the way could copy the key for your app. Open Redgres under its https address or through SSH."
)

// startingTwoStep is a key that was shown and is not in use: the app has not proved yet
// that it has it.
type startingTwoStep struct {
	session []byte
	secret  []byte
	until   time.Time
}

func (p *signIns) startTwoStep(session, secret []byte, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.starting = &startingTwoStep{session: session, secret: secret, until: now.Add(startingLife)}
}

func (p *signIns) startedTwoStep(session []byte, now time.Time) ([]byte, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.starting == nil || !now.Before(p.starting.until) || !bytes.Equal(p.starting.session, session) {
		return nil, false
	}
	return p.starting.secret, true
}

func (p *signIns) forgetStarted() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.starting = nil
}

func (s *Server) twoStep() auth.TwoStep {
	return auth.TwoStep{DB: s.db, KeyFile: auth.TwoStepKeyFile(s.cfg.SQLitePath)}
}

func (s *Server) byOwner(r *http.Request) auth.ByOwner {
	return auth.ByOwner{Actor: sessionFrom(r).Username, RequestID: requestID(r), ClientIP: requestClientIP(r), How: "console"}
}

type twoStepBody struct {
	On           bool    `json:"on"`
	Since        *string `json:"since"`
	RecoveryLeft int     `json:"recovery_codes_left"`
	RequestID    string  `json:"request_id"`
}

func (s *Server) handleTwoStep(w http.ResponseWriter, r *http.Request) {
	status, err := s.twoStep().Status()
	if err != nil {
		s.writeStorageError(w, r)
		return
	}
	body := twoStepBody{On: status.On, RecoveryLeft: status.RecoveryLeft, RequestID: requestID(r)}
	if status.On {
		since := status.Since.UTC().Format(time.RFC3339)
		body.Since = &since
	}
	s.writeJSON(w, r, http.StatusOK, body)
}

type twoStepStartBody struct {
	Key       string   `json:"key"`     // as an app takes it when it is typed
	Address   string   `json:"address"` // opens the app when the console is open on the phone itself
	QR        []string `json:"qr"`      // rows of the picture, 1 is dark
	RequestID string   `json:"request_id"`
}

// handleTwoStepStart makes the key for the app and shows it once. Nothing changes until the
// app proves with a code that it has the key.
func (s *Server) handleTwoStepStart(w http.ResponseWriter, r *http.Request) {
	var body confirmRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	// Whoever copied the key on the way has every code of the app, for ever.
	if !s.waySecure(r) {
		s.writeError(w, r, http.StatusForbidden, CodeInsecureTransport, twoStepInsecureMessage)
		return
	}
	status, err := s.twoStep().Status()
	if err != nil {
		s.writeStorageError(w, r)
		return
	}
	if status.On {
		s.writeError(w, r, http.StatusConflict, CodeConflict, twoStepOnMessage)
		return
	}
	sess := sessionFrom(r)
	if !s.reauthenticate(w, r, body.OwnerPassword, "owner.two_step.on", sess.Username, map[string]any{"how": "console"}) {
		return
	}
	secret, err := auth.NewTOTPSecret()
	if err != nil {
		s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
		return
	}
	address := auth.TOTPAddress(secret, sess.Username, s.serverName(r))
	picture, err := qrRows(address)
	if err != nil {
		s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
		return
	}
	// A code of the app turns it on. Until then the log says that it was begun.
	if err := s.recordCall(r, "owner.two_step.on", sess.Username, "started", map[string]any{"how": "console"}); err != nil {
		s.writeStorageError(w, r)
		return
	}
	s.signIns.startTwoStep(sess.TokenHash, secret, time.Now())
	s.writeJSON(w, r, http.StatusOK, twoStepStartBody{Key: auth.TOTPText(secret), Address: address, QR: picture, RequestID: requestID(r)})
}

// serverName tells two servers apart in the list of the app.
func (s *Server) serverName(r *http.Request) string {
	if host, err := url.Parse("//" + r.Host); err == nil && !loopbackHost(host.Hostname()) {
		return host.Hostname()
	}
	if dep, err := (domainStore{s.db}).Get(r.Context()); err == nil {
		return dep.consoleHostname()
	}
	return ""
}

// qrRows draws the picture as rows of 0 and 1. The page makes one shape of them, so that no
// picture has to be loaded and nobody else sees the address.
func qrRows(text string) ([]string, error) {
	code, err := qr.Encode(text, qr.M)
	if err != nil {
		return nil, err
	}
	rows := make([]string, code.Size)
	for y := range rows {
		row := make([]byte, code.Size)
		for x := range row {
			row[x] = '0'
			if code.Black(x, y) {
				row[x] = '1'
			}
		}
		rows[y] = string(row)
	}
	return rows, nil
}

type recoveryCodesBody struct {
	RecoveryCodes []string `json:"recovery_codes"`
	RequestID     string   `json:"request_id"`
}

func (s *Server) handleTwoStepOn(w http.ResponseWriter, r *http.Request) {
	var body codeRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	sess, now := sessionFrom(r), time.Now().UTC()
	secret, ok := s.signIns.startedTwoStep(sess.TokenHash, now)
	if !ok {
		// The answer to the try before can be lost. Then it is on, and no key waits any more.
		if status, err := s.twoStep().Status(); err == nil && status.On {
			s.writeError(w, r, http.StatusConflict, CodeConflict, twoStepOnMessage)
			return
		}
		s.writeError(w, r, http.StatusConflict, CodeSignInExpired, twoStepExpiredMessage)
		return
	}
	codes, err := s.twoStep().TurnOn(auth.Owner{ID: sess.OwnerID, Username: sess.Username}, secret, body.Code, s.byOwner(r), now)
	switch {
	case err == nil:
		s.signIns.forgetStarted()
		s.writeJSON(w, r, http.StatusOK, recoveryCodesBody{RecoveryCodes: codes, RequestID: requestID(r)})
	case errors.Is(err, auth.ErrCodeWrong):
		s.writeCodeWrong(w, r, http.StatusForbidden)
	case errors.Is(err, auth.ErrTwoStepOn):
		s.writeError(w, r, http.StatusConflict, CodeConflict, twoStepOnMessage)
	default:
		s.log.Error("owner.two_step.on", "request_id", requestID(r), "error", err.Error())
		s.writeStorageError(w, r)
	}
}

type twoStepChangeRequest struct {
	OwnerPassword string `json:"owner_password"`
	Code          string `json:"code"`
}

// changeTwoStep reads what a change of the second step takes, the password and a code, and
// checks both. Somebody at an open console has neither, and somebody with the password
// alone is who the second step is there for.
func (s *Server) changeTwoStep(w http.ResponseWriter, r *http.Request, action string) bool {
	var body twoStepChangeRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return false
	}
	sess, about := sessionFrom(r), map[string]any{"how": "console"}
	if !s.reauthenticate(w, r, body.OwnerPassword, action, sess.Username, about) {
		return false
	}
	_, err := s.useCode(r, sess.Username, body.Code, time.Now().UTC())
	switch {
	case err == nil:
		return true
	case errors.Is(err, auth.ErrCodeWrong):
		_ = s.audit.Record(sess.Username, action, sess.Username, "failure", requestID(r), requestClientIP(r), about)
		s.writeCodeWrong(w, r, http.StatusForbidden)
	case errors.Is(err, auth.ErrRateLimited):
		writeRetryAfter(w, auth.RateLimitRemaining(err))
		s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, codeLimitedMessage)
	case errors.Is(err, auth.ErrTwoStepOff):
		s.writeError(w, r, http.StatusConflict, CodeConflict, twoStepOffMessage)
	case errors.Is(err, auth.ErrTwoStepKey):
		s.writeError(w, r, http.StatusConflict, CodeConflict, twoStepKeyLostMessage)
	default:
		s.writeStorageError(w, r)
	}
	return false
}

func (s *Server) handleTwoStepOff(w http.ResponseWriter, r *http.Request) {
	if !s.changeTwoStep(w, r, "owner.two_step.off") {
		return
	}
	if _, err := s.twoStep().TurnOff(s.byOwner(r)); err != nil {
		s.writeStorageError(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (s *Server) handleRecoveryCodes(w http.ResponseWriter, r *http.Request) {
	// The new ones open the console as well as the key of the app does.
	if !s.waySecure(r) {
		s.writeError(w, r, http.StatusForbidden, CodeInsecureTransport, twoStepInsecureMessage)
		return
	}
	if !s.changeTwoStep(w, r, "owner.recovery_codes.new") {
		return
	}
	codes, err := s.twoStep().NewRecoveryCodes(s.byOwner(r))
	if errors.Is(err, auth.ErrTwoStepOff) {
		s.writeError(w, r, http.StatusConflict, CodeConflict, twoStepOffMessage)
		return
	}
	if err != nil {
		s.writeStorageError(w, r)
		return
	}
	s.writeJSON(w, r, http.StatusOK, recoveryCodesBody{RecoveryCodes: codes, RequestID: requestID(r)})
}
