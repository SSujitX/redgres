package httpapi

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/SSujitX/redgres/internal/cloudflare"
)

func (s *Server) oauthEndpoints() cloudflare.OAuthEndpoints {
	return cloudflare.OAuthEndpoints{
		AuthURL:   s.cfg.CloudflareOAuthAuthURL,
		TokenURL:  s.cfg.CloudflareOAuthTokenURL,
		RevokeURL: s.cfg.CloudflareOAuthRevokeURL,
	}
}

// resolveCloudflareBearer renews an OAuth token that has ended. Cloudflare takes the token
// for that only once, so two at the same time must not try it.
func (s *Server) resolveCloudflareBearer(ctx context.Context) (string, error) {
	s.oauthRefresh.Lock()
	defer s.oauthRefresh.Unlock()
	if s.cfg.CloudflareOAuthTokenFile != "" && s.cfg.CloudflareOAuthClientFile != "" {
		tok, err := cloudflare.ReadOAuthToken(s.cfg.CloudflareOAuthTokenFile)
		if err == nil {
			if !cloudflare.TokenExpired(tok, time.Now().UTC()) {
				return tok.AccessToken, nil
			}
			client, err := cloudflare.ReadOAuthClient(s.cfg.CloudflareOAuthClientFile)
			if err != nil {
				return "", err
			}
			if tok.RefreshToken == "" {
				return "", fmt.Errorf("oauth token expired without refresh token: %w", cloudflare.ErrTokenRefused)
			}
			refreshed, err := cloudflare.RefreshOAuthToken(ctx, s.oauthEndpoints(), client.ClientID, client.ClientSecret, tok.RefreshToken)
			if err != nil {
				return "", err
			}
			if refreshed.RefreshToken == "" {
				refreshed.RefreshToken = tok.RefreshToken
			}
			if err := cloudflare.WriteOAuthToken(s.cfg.CloudflareOAuthTokenFile, refreshed); err != nil {
				return "", err
			}
			return refreshed.AccessToken, nil
		}
	}
	if s.cfg.CloudflareTokenFile != "" {
		tok, err := readTokenFile(s.cfg.CloudflareTokenFile)
		if err == nil && tok != "" {
			return tok, nil
		}
	}
	return "", errors.New("cloudflare credentials are not configured")
}

func hashOAuthValue(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

const oauthPendingMaxAge = 10 * time.Minute

// oauthPending is one OAuth flow in progress. The session token hash identifies
// the session that started it, because SQLite reuses session row ids.
type oauthPending struct {
	sessionID        int64
	sessionTokenHash []byte
	stateHash        string
	bindingHash      string
	codeVerifier     string
	createdAt        time.Time
}

// oauthFlows holds at most one pending flow, in memory: a restart within the ten
// minutes only means that the owner starts the connection again.
type oauthFlows struct {
	mu      sync.Mutex
	pending *oauthPending
}

// start replaces any earlier flow, so at most one can complete.
func (f *oauthFlows) start(p oauthPending) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.pending = &p
}

func (f *oauthFlows) current() (oauthPending, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending == nil {
		return oauthPending{}, false
	}
	return *f.pending, true
}

// consume succeeds for exactly one caller.
func (f *oauthFlows) consume(p oauthPending) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.pending == nil || f.pending.stateHash != p.stateHash {
		return false
	}
	f.pending = nil
	return true
}

// oauthSessionOwner returns the owner of the session that started the flow, but
// only while that same session is still valid. It does not extend the session.
func (s *Server) oauthSessionOwner(ctx context.Context, p oauthPending, now time.Time) (string, error) {
	var username, idleRaw, absoluteRaw string
	if err := s.db.QueryRowContext(ctx,
		`SELECT o.username, s.idle_expires_at, s.absolute_expires_at
		 FROM sessions s JOIN owners o ON o.id = s.owner_id
		 WHERE s.id = ? AND s.token_hash = ?`, p.sessionID, p.sessionTokenHash).
		Scan(&username, &idleRaw, &absoluteRaw); err != nil {
		return "", err
	}
	for _, raw := range []string{idleRaw, absoluteRaw} {
		expires, err := time.Parse(time.RFC3339Nano, raw)
		if err != nil {
			return "", err
		}
		if now.After(expires) {
			return "", errors.New("session expired")
		}
	}
	return username, nil
}

func (s *Server) removeCloudflareCredentialFiles() {
	if s.cfg.CloudflareTokenFile != "" {
		_ = os.Remove(s.cfg.CloudflareTokenFile)
	}
	if s.cfg.CloudflareOAuthTokenFile != "" {
		_ = os.Remove(s.cfg.CloudflareOAuthTokenFile)
	}
	if s.cfg.CloudflareOAuthClientFile != "" {
		_ = os.Remove(s.cfg.CloudflareOAuthClientFile)
	}
	if s.cfg.CertbotDNSCredentialsFile != "" {
		_ = os.Remove(s.cfg.CertbotDNSCredentialsFile)
	}
}

func (s *Server) revokeOAuthIfPresent(ctx context.Context) {
	if s.cfg.CloudflareOAuthTokenFile == "" || s.cfg.CloudflareOAuthClientFile == "" {
		return
	}
	tok, err := cloudflare.ReadOAuthToken(s.cfg.CloudflareOAuthTokenFile)
	if err != nil {
		return
	}
	client, err := cloudflare.ReadOAuthClient(s.cfg.CloudflareOAuthClientFile)
	if err != nil {
		return
	}
	token := tok.RefreshToken
	if token == "" {
		token = tok.AccessToken
	}
	_ = cloudflare.RevokeOAuthToken(ctx, s.oauthEndpoints(), client.ClientID, client.ClientSecret, token)
}

func (s *Server) cloudflareClientFromConfig(ctx context.Context) (cloudflare.Client, error) {
	token, err := s.resolveCloudflareBearer(ctx)
	if err != nil {
		return nil, err
	}
	return s.cloudflareClient(token), nil
}
