package httpapi

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/SSujitX/redgres/internal/cloudflare"
)

// handleDomainOAuthClient stores what the console signs in to Cloudflare with. Once a domain
// is connected an authorization can hang on it, so it needs the owner password, as the token does.
func (s *Server) handleDomainOAuthClient(w http.ResponseWriter, r *http.Request) {
	if s.cfg.CloudflareOAuthClientFile == "" {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, missingSetting("REDGRES_CLOUDFLARE_OAUTH_CLIENT_FILE"))
		return
	}
	var body struct {
		ClientID      string `json:"client_id"`
		ClientSecret  string `json:"client_secret"`
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	clientID := strings.TrimSpace(body.ClientID)
	clientSecret := strings.TrimSpace(body.ClientSecret)
	if clientID == "" || clientSecret == "" || len(clientID) > 256 || len(clientSecret) > 512 {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Copy the client ID and the client secret again, as Cloudflare shows them")
		return
	}
	dep, err := (domainStore{s.db}).Get(r.Context())
	if err != nil && !errors.Is(err, errNoDeployment) {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	host := dep.consoleHostname()
	if err == nil && !s.reauthenticate(w, r, body.OwnerPassword, "domain.oauth.client", host, map[string]any{"configured": false}) {
		return
	}
	if err := cloudflare.WriteOAuthClient(s.cfg.CloudflareOAuthClientFile, cloudflare.OAuthClientCredentials{
		ClientID: clientID, ClientSecret: clientSecret,
	}); err != nil {
		_ = s.auditDomain(r, "domain.oauth.client", host, "failure", map[string]any{"configured": false})
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, "The OAuth client could not be saved. "+diskAdvice)
		return
	}
	if err := s.auditDomain(r, "domain.oauth.client", host, "success", map[string]any{"configured": true}); err != nil {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	s.writeJSON(w, r, http.StatusOK, map[string]any{"ok": true, "request_id": requestID(r)})
}

// handleDomainOAuthStart begins the sign-in at Cloudflare, which puts another authorization in
// place of the token. So it needs the owner password, too.
func (s *Server) handleDomainOAuthStart(w http.ResponseWriter, r *http.Request) {
	if s.cfg.CloudflareOAuthClientFile == "" || s.cfg.CloudflareOAuthTokenFile == "" {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, missingSetting("REDGRES_CLOUDFLARE_OAUTH_TOKEN_FILE"))
		return
	}
	var body struct {
		OwnerPassword string `json:"owner_password"`
	}
	if err := decodeJSON(r, &body); err != nil {
		s.writeDecodeError(w, r, err)
		return
	}
	store := domainStore{s.db}
	dep, err := store.Get(r.Context())
	if err != nil && !errors.Is(err, errNoDeployment) {
		s.writeError(w, r, http.StatusServiceUnavailable, CodeDependencyUnavailable, storageUnavailable)
		return
	}
	if err != nil {
		s.writeError(w, r, http.StatusConflict, CodeConflict, "Connect the domain with a token first, then with OAuth")
		return
	}
	if dep.DNSProvider == "manual" {
		s.writeError(w, r, http.StatusConflict, CodeConflict, manualDomainMessage+", so Redgres does not connect to Cloudflare for it")
		return
	}
	client, err := cloudflare.ReadOAuthClient(s.cfg.CloudflareOAuthClientFile)
	if err != nil {
		s.writeError(w, r, http.StatusBadRequest, CodeValidationError, "Store the client ID and the client secret first")
		return
	}
	console := dep.consoleHostname()
	if console == "" {
		s.writeError(w, r, http.StatusConflict, CodeConflict, "Console hostname is not configured")
		return
	}
	if !s.reauthenticate(w, r, body.OwnerPassword, "domain.oauth.connect", console, map[string]any{"configured": false}) {
		return
	}
	redirectURI := "https://" + console + oauthCallbackPath
	verifier, challenge, err := cloudflare.NewPKCEPair()
	if err != nil {
		s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
		return
	}
	// The state travels through Cloudflare; the binding never leaves this browser.
	random := make([]byte, 64)
	if _, err := rand.Read(random); err != nil {
		s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
		return
	}
	state, binding := hex.EncodeToString(random[:32]), hex.EncodeToString(random[32:])
	authorizeURL, err := cloudflare.BuildAuthorizeURL(s.oauthEndpoints(), client.ClientID, redirectURI, state, challenge)
	if err != nil {
		s.writeError(w, r, http.StatusInternalServerError, CodeInternal, "Internal server error")
		return
	}
	// How it ended stands in the log when the browser comes back from Cloudflare.
	if err := s.auditDomain(r, "domain.oauth.connect", console, "started", map[string]any{"configured": false}); err != nil {
		s.writeStorageError(w, r)
		return
	}
	sess := sessionFrom(r)
	s.oauth.start(oauthPending{
		sessionID: sess.ID, sessionTokenHash: sess.TokenHash,
		stateHash: hashOAuthValue(state), bindingHash: hashOAuthValue(binding), codeVerifier: verifier,
		createdAt: time.Now(),
	})
	s.setOAuthBindingCookie(w, r, binding, int(oauthPendingMaxAge.Seconds()))
	s.writeJSON(w, r, http.StatusOK, map[string]any{
		"authorize_url": authorizeURL,
		"redirect_uri":  redirectURI,
		"scopes":        cloudflare.RequiredOAuthScopes,
		"request_id":    requestID(r),
	})
}

const (
	oauthCallbackPath      = "/api/v1/domain/oauth/callback"
	oauthBindingCookieName = "redgres_oauth"
)

// setOAuthBindingCookie is Lax because the browser returns from another site and
// would not send a Strict cookie, such as the session cookie, on that redirect.
func (s *Server) setOAuthBindingCookie(w http.ResponseWriter, r *http.Request, value string, maxAge int) {
	http.SetCookie(w, &http.Cookie{
		Name:     oauthBindingCookieName,
		Value:    value,
		Path:     oauthCallbackPath,
		HttpOnly: true,
		Secure:   s.secureCookie(r),
		SameSite: http.SameSiteLaxMode,
		MaxAge:   maxAge,
	})
}

// handleDomainOAuthCallback is reached without a session: the binding cookie, the
// state, and the still valid session that started the flow authorize it together.
func (s *Server) handleDomainOAuthCallback(w http.ResponseWriter, r *http.Request) {
	result := "failed"
	if s.finishOAuth(r) {
		result = "connected"
	}
	s.setOAuthBindingCookie(w, r, "", -1)
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, "/?oauth="+result, http.StatusFound)
}

func (s *Server) finishOAuth(r *http.Request) bool {
	// The authorization code works once, so a closed tab must not stop the exchange.
	ctx, cancel := detached(r, 30*time.Second)
	defer cancel()
	query := r.URL.Query()
	pending, ok := s.oauth.current()
	if !ok {
		return false
	}
	binding := ""
	if c, err := r.Cookie(oauthBindingCookieName); err == nil {
		binding = c.Value
	}
	stateOK := subtle.ConstantTimeCompare([]byte(hashOAuthValue(query.Get("state"))), []byte(pending.stateHash)) == 1
	bindingOK := subtle.ConstantTimeCompare([]byte(hashOAuthValue(binding)), []byte(pending.bindingHash)) == 1
	if !stateOK && !bindingOK {
		// Unrelated to the flow. Anyone can send this, so it must not fill the audit log.
		return false
	}

	actor, target := "", ""
	audit := func(outcome string, configured bool) error {
		return s.audit.Record(actor, "domain.oauth.connect", target, outcome, requestID(r), requestClientIP(r), map[string]any{"configured": configured})
	}
	fail := func() bool {
		_ = audit("failure", false)
		return false
	}
	if !stateOK || !bindingOK {
		return fail()
	}
	lease, _ := s.acquireDomainMutation(ctx, false, false)
	if lease == nil {
		return fail()
	}
	defer lease.release(nil)
	if !s.oauth.consume(pending) {
		return fail()
	}
	now := time.Now().UTC()
	if now.Sub(pending.createdAt) > oauthPendingMaxAge {
		return fail()
	}
	var err error
	if actor, err = s.oauthSessionOwner(ctx, pending, now); err != nil || !hasCapability("platform.network") {
		return fail()
	}
	code := strings.TrimSpace(query.Get("code"))
	if query.Get("error") != "" || code == "" {
		return fail()
	}
	dep, err := (domainStore{s.db}).Get(ctx)
	if err != nil {
		return fail()
	}
	target = dep.consoleHostname()
	client, err := cloudflare.ReadOAuthClient(s.cfg.CloudflareOAuthClientFile)
	if err != nil {
		return fail()
	}
	tokens, err := cloudflare.ExchangeAuthorizationCode(ctx, s.oauthEndpoints(), client.ClientID, client.ClientSecret, "https://"+target+oauthCallbackPath, code, pending.codeVerifier)
	if err != nil {
		s.log.Warn("domain.oauth.connect", slog.String("request_id", requestID(r)), slog.String("error", "token exchange failed"))
		return fail()
	}
	// Somebody can agree with another account at Cloudflare. What works now stays then.
	if look := judgeToken(cloudflare.CheckToken(ctx, s.cloudflareClient(tokens.AccessToken), dep.cloudflareReach(), true)); look.State != tokenWorks {
		s.log.Warn("domain.oauth.connect", slog.String("request_id", requestID(r)), slog.String("error", "the new authorization does not work for this domain"),
			slog.String("state", look.State), slog.String("right", look.Right))
		return fail()
	}
	if err := cloudflare.WriteOAuthToken(s.cfg.CloudflareOAuthTokenFile, tokens); err != nil {
		return fail()
	}
	if err := audit("success", true); err != nil {
		s.revokeOAuthIfPresent(ctx)
		_ = os.Remove(s.cfg.CloudflareOAuthTokenFile)
		return false
	}
	if s.cfg.CloudflareTokenFile != "" {
		_ = os.Remove(s.cfg.CloudflareTokenFile)
	}
	return true
}
