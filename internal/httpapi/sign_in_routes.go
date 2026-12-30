package httpapi

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/audit"
	"github.com/SSujitX/redgres/internal/auth"
)

const (
	// signInCookieName is of the browser that sent the right password and owes the code.
	signInCookieName = "redgres_sign_in"
	signInPath       = "/api/v1/auth/login"

	pendingLife       = auth.CodeTime
	pendingWrongCodes = 5
	// One password is checked at a time, so it takes minutes until so many others are open
	// that the oldest of everybody has to go.
	maxPendingHere = 5
	maxPending     = 4096

	// While many wrong passwords come from everywhere, one attempt every two seconds is
	// looked at from where the owner never signed in, and five may wait for that.
	turnEvery  = 2 * time.Second
	maxWaiting = 5
	crowdQuiet = 15 * time.Minute // of the audit log about such a crowd

	codeWrongMessage       = "This code does not fit. Each code works once, and for about a minute."
	lastCodeWrongMessage   = "This was the fifth wrong code. Enter your user name and password again."
	codeLimitedMessage     = "Too many wrong codes. Try again later."
	signInExpiredMessage   = "That took too long. Enter your user name and password again."
	signInBusyMessage      = "Somebody is trying many passwords here, so a new place has to wait. Try again later."
	twoStepKeyLostMessage  = "Redgres cannot check the codes of your app, because the file with its key is gone. Use a recovery code."
	passwordNeededMessage  = "Type your owner password again to see passwords."
	endedBySignInReason    = "signed_in_elsewhere"
	endedByPasswordReason  = "password_changed"
	secondStepApp          = "app"
	secondStepRecoveryCode = "recovery_code"
)

// signIns is what the sign-in keeps in memory only. A restart of Redgres forgets it, and
// the owner begins again with the password.
type signIns struct {
	mu       sync.Mutex
	pending  map[[sha256.Size]byte]*pendingSignIn
	starting *startingTwoStep
	waiting  map[string]bool // who waits for a turn
	front    chan struct{}   // held by the one whose turn is next
	turn     time.Time       // when that is
}

// pendingSignIn is a sign-in with the right password and without a code yet.
type pendingSignIn struct {
	username string
	password [sha256.Size]byte // of the stored hash: a new password ends it
	until    time.Time
	wrong    int
	// Who sent the password, for the audit log when no code follows.
	from, ip, requestID string
}

func (p *signIns) begin(owner auth.Owner, from, ip, requestID string, now time.Time) (string, error) {
	raw := make([]byte, 32)
	if _, err := rand.Read(raw); err != nil {
		return "", err
	}
	token := hex.EncodeToString(raw)
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.pending == nil {
		p.pending = map[[sha256.Size]byte]*pendingSignIn{}
	}
	// The oldest of the same place makes room. Whoever has the password and begins again and
	// again somewhere else can then not push out the owner, who is just typing the code.
	here := 0
	for _, one := range p.pending {
		if one.from == from {
			here++
		}
	}
	if here >= maxPendingHere || len(p.pending) >= maxPending {
		var oldest [sha256.Size]byte
		for key, one := range p.pending {
			if here >= maxPendingHere && one.from != from {
				continue
			}
			if first, ok := p.pending[oldest]; !ok || one.until.Before(first.until) {
				oldest = key
			}
		}
		delete(p.pending, oldest)
	}
	p.pending[sha256.Sum256([]byte(token))] = &pendingSignIn{
		username: owner.Username, password: sha256.Sum256([]byte(owner.PasswordHash)), until: now.Add(pendingLife),
		from: from, ip: ip, requestID: requestID}
	return token, nil
}

func (p *signIns) find(token string, now time.Time) (pendingSignIn, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	one, ok := p.pending[sha256.Sum256([]byte(token))]
	if !ok || !now.Before(one.until) {
		return pendingSignIn{}, false
	}
	return *one, true
}

// wrongCode counts one, and says whether another may follow.
func (p *signIns) wrongCode(token string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := sha256.Sum256([]byte(token))
	one, ok := p.pending[key]
	if !ok {
		return false
	}
	if one.wrong++; one.wrong >= pendingWrongCodes {
		delete(p.pending, key)
		return false
	}
	return true
}

// end forgets a sign-in that cannot go on. One whose time is over stays for givenUp: a code
// that comes a moment too late must not hide that somebody had the password.
func (p *signIns) end(token string, now time.Time) {
	p.mu.Lock()
	defer p.mu.Unlock()
	key := sha256.Sum256([]byte(token))
	if one, ok := p.pending[key]; ok && now.Before(one.until) {
		delete(p.pending, key)
	}
}

// passed forgets every sign-in that somebody began there: one of them is complete.
func (p *signIns) passed(from string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, one := range p.pending {
		if one.from == from {
			delete(p.pending, key)
		}
	}
}

// givenUp forgets the sign-ins whose time is over, and returns those that no code followed.
func (p *signIns) givenUp(now time.Time) (without []pendingSignIn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for key, one := range p.pending {
		if now.Before(one.until) {
			continue
		}
		delete(p.pending, key)
		if one.wrong == 0 {
			without = append(without, *one)
		}
	}
	return without
}

// takePlace lets an attempt from a new place wait for its turn. Everybody has one place, so
// that nobody alone takes them all. ok is false when none is left. leave gives it back.
func (p *signIns) takePlace(from string) (leave func(), ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.waiting[from] || len(p.waiting) >= maxWaiting {
		return nil, false
	}
	if p.waiting == nil {
		p.waiting, p.front = map[string]bool{}, make(chan struct{}, 1)
	}
	p.waiting[from] = true
	return func() {
		p.mu.Lock()
		defer p.mu.Unlock()
		delete(p.waiting, from)
	}, true
}

// waitTurn waits with a place until it is this one's turn, one every two seconds. It returns
// false when the visitor hung up before that. The turn then belongs to the next one.
func (p *signIns) waitTurn(ctx context.Context) bool {
	select {
	case p.front <- struct{}{}:
		defer func() { <-p.front }()
	case <-ctx.Done():
		return false
	}
	p.mu.Lock()
	wait := time.Until(p.turn)
	p.mu.Unlock()
	timer := time.NewTimer(wait)
	defer timer.Stop()
	select {
	case <-timer.C:
	case <-ctx.Done():
		return false
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.turn = time.Now().Add(turnEvery)
	return true
}

// refuseSignIn answers an attempt that comes too early. It audits a lockout once, not once
// per refused request. scope is empty when the whole address is locked out: a client can
// invent a new username per request, so usernames must not multiply the rows.
func (s *Server) refuseSignIn(w http.ResponseWriter, r *http.Request, remaining time.Duration, action, scope, username, message string) {
	s.noteRefused(r, action, scope+"|"+visitorFrom(r).counted(), username, remaining)
	writeRetryAfter(w, remaining)
	s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, message)
}

// noteRefused audits whom the brake holds, once for as long as it holds them.
func (s *Server) noteRefused(r *http.Request, action, whom, username string, quiet time.Duration) {
	if s.lockouts.first(action+"|"+whom, time.Now(), quiet) {
		_ = s.audit.Record(username, action, username, "rate_limited", requestID(r), requestClientIP(r), map[string]any{"username": username})
	}
}

func (s *Server) writeStorageError(w http.ResponseWriter, r *http.Request) {
	s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
}

// writeNoRecords is for a page that nobody can get past: no other one says what to do then.
func (s *Server) writeNoRecords(w http.ResponseWriter, r *http.Request) {
	s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, noRecordsMessage)
}

// knownVisitor reports whether the owner signed in from there before, or whether it is root
// on this server, who comes through SSH. The brake for everybody else never holds them.
func (s *Server) knownVisitor(r *http.Request, now time.Time) (bool, error) {
	if visitorFrom(r).root() {
		return true, nil
	}
	return auth.AttemptStore{DB: s.db}.Known(visitorFrom(r).counted(), now)
}

// hasToWait is the brake over all addresses. Whoever changes the address with every attempt
// is not held by the count for one address.
func (s *Server) hasToWait(r *http.Request, now time.Time) (bool, error) {
	failures, err := auth.AttemptStore{DB: s.db}.Failures(auth.IsLoopbackIP(requestClientIP(r)), now)
	if err != nil || failures < auth.ManyFailures {
		return false, err
	}
	known, err := s.knownVisitor(r, now)
	return !known, err
}

func (s *Server) handleLogin(w http.ResponseWriter, r *http.Request) {
	if !s.originAllowed(r) {
		s.writeError(w, r, http.StatusForbidden, CodeCSRFInvalid, originFailedMessage)
		return
	}
	var body struct {
		Username string `json:"username"`
		Password string `json:"password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	username := auth.NormalizeUsername(body.Username)
	if auth.ValidateUsername(username) != nil {
		username = "invalid_username" // nobody has it, and it is what the counts and the audit log say
	}
	ip := requestClientIP(r)
	store := auth.AttemptStore{DB: s.db}
	ipRemaining, err := store.IPLockoutRemaining(ip, time.Now().UTC())
	if err != nil {
		s.writeNoRecords(w, r)
		return
	}
	if ipRemaining > 0 {
		s.refuseSignIn(w, r, ipRemaining, auth.SignInRefused, "", username, rateLimitedMessage)
		return
	}
	now := time.Now().UTC()
	waits, err := s.hasToWait(r, now)
	if err != nil {
		s.writeNoRecords(w, r)
		return
	}
	if waits {
		place := visitorFrom(r).counted()
		if !auth.IsLoopbackIP(ip) {
			place = auth.AddressBlock(ip) // with a /64 each, one customer would take them all
		}
		leave, ok := s.signIns.takePlace(place)
		if !ok {
			// A crowd has as many addresses as it likes, so it is one row in the audit log.
			s.noteRefused(r, auth.SignInRefused, "crowd", username, crowdQuiet)
			writeRetryAfter(w, maxWaiting*turnEvery) // by then all who wait now had their turn
			s.writeError(w, r, http.StatusTooManyRequests, CodeRateLimited, signInBusyMessage)
			return
		}
		defer leave()
	}
	attempt, err := store.Reserve(username, visitorFrom(r).counted(), now)
	if errors.Is(err, auth.ErrRateLimited) {
		s.refuseSignIn(w, r, auth.RateLimitRemaining(err), auth.SignInRefused, username, username, rateLimitedMessage)
		return
	}
	if err != nil {
		s.writeNoRecords(w, r)
		return
	}
	if waits && !s.signIns.waitTurn(r.Context()) {
		return // It stays counted: after five of them the address has to stay away.
	}
	now = time.Now().UTC()
	owner, lookupErr := auth.LookupOwnerByUsername(s.db, username)
	if lookupErr != nil && !errors.Is(lookupErr, sql.ErrNoRows) {
		_ = store.Release(attempt) // nobody looked at the password
		s.writeNoRecords(w, r)
		return
	}
	wrong := lookupErr
	if wrong != nil {
		auth.VerifyUnknown(body.Password)
	} else {
		wrong = auth.Verify(owner.PasswordHash, body.Password)
	}
	if wrong != nil {
		_ = s.audit.Record(username, auth.SignInRefused, username, "failure", requestID(r), ip, map[string]any{"username": username})
		s.writeError(w, r, http.StatusUnauthorized, CodeUnauthorized, loginGenericMessage)
		return
	}

	status, err := s.twoStep().Status()
	if err != nil {
		s.writeNoRecords(w, r)
		return
	}
	if !status.On {
		s.finishSignIn(w, r, owner, "")
		return
	}
	// The right password alone is no sign-in, so what was counted before stays.
	if err := store.Release(attempt); err != nil {
		s.writeNoRecords(w, r)
		return
	}
	token, err := s.signIns.begin(owner, visitorFrom(r).counted(), ip, requestID(r), now)
	if err != nil {
		s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
		return
	}
	time.AfterFunc(pendingLife+time.Second, func() { s.notePasswordOnly(time.Now().UTC()) })
	s.setSignInCookie(w, r, token, int(pendingLife.Seconds()))
	s.writeJSON(w, r, http.StatusOK, map[string]any{"step": "code", "request_id": requestID(r)})
}

// notePasswordOnly writes down who had the right password and never sent a code. Somebody who
// has the password and stops at the code would otherwise leave no trace.
func (s *Server) notePasswordOnly(now time.Time) {
	for _, one := range s.signIns.givenUp(now) {
		if err := s.audit.Record(one.username, auth.CodeRefused, one.username, audit.NoAnswer, one.requestID, one.ip, map[string]any{"username": one.username}); err != nil {
			s.log.Error("sign-in without a code not recorded", slog.String("error", err.Error()))
		}
	}
}

type codeRequest struct {
	Code string `json:"code"`
}

// handleLoginCode is the second step: a code of the app, or a recovery code. Only the
// browser that sent the right password can ask, for five minutes and with five tries.
func (s *Server) handleLoginCode(w http.ResponseWriter, r *http.Request) {
	if !s.originAllowed(r) {
		s.writeError(w, r, http.StatusForbidden, CodeCSRFInvalid, originFailedMessage)
		return
	}
	var body codeRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	now := time.Now().UTC()
	token := ""
	if cookie, err := r.Cookie(signInCookieName); err == nil {
		token = cookie.Value
	}
	pending, ok := s.signIns.find(token, now)
	var owner auth.Owner
	if ok {
		var err error
		owner, err = auth.LookupOwnerByUsername(s.db, pending.username)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			s.writeNoRecords(w, r)
			return
		}
		sum := sha256.Sum256([]byte(owner.PasswordHash))
		ok = err == nil && bytes.Equal(sum[:], pending.password[:])
	}
	if !ok {
		s.signInExpired(w, r, token)
		return
	}
	recovery, err := s.useCode(r, owner.Username, body.Code, now)
	switch {
	case err == nil:
		with := secondStepApp
		if recovery {
			with = secondStepRecoveryCode
		}
		s.signIns.passed(pending.from)
		s.setSignInCookie(w, r, "", -1)
		s.finishSignIn(w, r, owner, with)
	case errors.Is(err, auth.ErrTwoStepOff):
		// Root turned it off since the password was right.
		s.signIns.passed(pending.from)
		s.setSignInCookie(w, r, "", -1)
		s.finishSignIn(w, r, owner, "")
	case errors.Is(err, auth.ErrCodeWrong):
		_ = s.audit.Record(owner.Username, auth.CodeRefused, owner.Username, "failure", requestID(r), requestClientIP(r), map[string]any{"username": owner.Username})
		if !s.signIns.wrongCode(token) {
			s.setSignInCookie(w, r, "", -1)
			s.writeErrorFields(w, r, http.StatusUnauthorized, CodeSignInExpired, lastCodeWrongMessage, serverTime())
			return
		}
		s.writeCodeWrong(w, r, http.StatusUnauthorized)
	case errors.Is(err, auth.ErrRateLimited):
		s.refuseSignIn(w, r, auth.RateLimitRemaining(err), auth.CodeRefused, "", owner.Username, codeLimitedMessage)
	case errors.Is(err, auth.ErrTwoStepKey):
		s.writeError(w, r, http.StatusConflict, CodeConflict, twoStepKeyLostMessage)
	default:
		s.writeNoRecords(w, r)
	}
}

// useCode uses a code up, and counts the wrong ones: for the visitor, and over everybody.
func (s *Server) useCode(r *http.Request, username, code string, now time.Time) (recovery bool, err error) {
	known, err := s.knownVisitor(r, now)
	if err != nil {
		return false, err
	}
	store, counted := auth.AttemptStore{DB: s.db}, visitorFrom(r).counted()
	attempt, err := store.ReserveCode(username, counted, now)
	if err != nil {
		return false, err
	}
	recovery, err = s.twoStep().Use(code, known, now)
	if err == nil {
		return recovery, store.RecordCodeSuccess(username, counted, now)
	}
	if !errors.Is(err, auth.ErrCodeWrong) {
		err = errors.Join(err, store.Release(attempt)) // nobody looked at the code
	}
	return false, err
}

// serverTime goes with every wrong code: a code fits only while the clocks of the phone and
// the server agree, and that is the usual reason when it never does.
func serverTime() map[string]string {
	return map[string]string{"server_time": time.Now().UTC().Format(time.RFC3339)}
}

func (s *Server) writeCodeWrong(w http.ResponseWriter, r *http.Request, status int) {
	s.writeErrorFields(w, r, status, CodeCodeWrong, codeWrongMessage, serverTime())
}

func (s *Server) signInExpired(w http.ResponseWriter, r *http.Request, token string) {
	s.signIns.end(token, time.Now().UTC())
	s.setSignInCookie(w, r, "", -1)
	s.writeError(w, r, http.StatusUnauthorized, CodeSignInExpired, signInExpiredMessage)
}

// finishSignIn makes the session of an owner who passed every step.
func (s *Server) finishSignIn(w http.ResponseWriter, r *http.Request, owner auth.Owner, secondStep string) {
	from, now := visitorFrom(r), time.Now().UTC()
	if err := (auth.AttemptStore{DB: s.db}).RecordSuccess(owner.Username, from.counted(), now); err != nil {
		s.writeNoRecords(w, r)
		return
	}
	issued, err := auth.SignIn(s.db, auth.SignedIn{Owner: owner, ClientIP: from.ip(), Counted: from.counted(), SecondStep: secondStep, RequestID: requestID(r)},
		s.cfg.SessionTTL, s.cfg.AbsoluteSessionTTL, now)
	if err != nil {
		s.writeNoRecords(w, r)
		return
	}
	// Before the cookie is set, so that it is Secure already.
	if s.closeSetupAddressAfterSignIn(r, owner.Username) {
		defer s.stopSetupListener()
	}
	s.writeSignedIn(w, r, issued)
}

func (s *Server) setSignInCookie(w http.ResponseWriter, r *http.Request, token string, seconds int) {
	http.SetCookie(w, &http.Cookie{
		Name:     signInCookieName,
		Value:    token,
		Path:     signInPath,
		HttpOnly: true,
		Secure:   s.secureCookie(r),
		SameSite: http.SameSiteStrictMode,
		MaxAge:   seconds,
	})
}

// writeSessionGone answers a browser whose session is over. When another sign-in or root
// ended it, the answer says so. Only the browser that had the session has this token.
func (s *Server) writeSessionGone(w http.ResponseWriter, r *http.Request, token string) {
	ended, ok, err := auth.EndedSession(s.db, token, time.Now())
	if err != nil || !ok {
		s.writeError(w, r, http.StatusUnauthorized, CodeUnauthorized, authRequiredMessage)
		return
	}
	fields := map[string]string{"reason": endedBySignInReason, "at": ended.At, "address": ended.ClientIP}
	if ended.By == auth.EndedByPassword {
		fields = map[string]string{"reason": endedByPasswordReason, "at": ended.At}
	}
	s.writeErrorFields(w, r, http.StatusUnauthorized, CodeUnauthorized, authRequiredMessage, fields)
}

type confirmRequest struct {
	OwnerPassword string `json:"owner_password"`
}

// handleConfirm takes the owner password for what requireProof asks for.
func (s *Server) handleConfirm(w http.ResponseWriter, r *http.Request) {
	var body confirmRequest
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	owner := sessionFrom(r).Username
	if !s.reauthenticate(w, r, body.OwnerPassword, "owner.confirm", owner, nil) {
		return
	}
	if err := s.recordCall(r, "owner.confirm", owner, "success", nil); err != nil {
		s.writeStorageError(w, r)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// requireProof stops a request for a saved password when the owner password was typed too
// long ago in this session. A console that somebody left open does not give them away. An
// API key passes: its owner chose what it may see.
func (s *Server) requireProof(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, byKey := keyFrom(r); !byKey {
			proved, err := auth.Proved(s.db, sessionFrom(r), time.Now())
			if err != nil {
				s.writeStorageError(w, r)
				return
			}
			if !proved {
				s.writeError(w, r, http.StatusForbidden, CodePasswordNeeded, passwordNeededMessage)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}
