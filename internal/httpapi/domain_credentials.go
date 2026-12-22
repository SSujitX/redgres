package httpapi

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"os"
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

func (s *Server) resolveCloudflareBearer(ctx context.Context) (string, error) {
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
				return "", errors.New("oauth token expired without refresh token")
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

// oauthPending is the one OAuth flow in progress. It holds hashes only, plus the
// PKCE verifier, which is useless without the authorization code.
type oauthPending struct {
	sessionID        int64
	sessionTokenHash []byte
	stateHash        string
	bindingHash      string
	codeVerifier     string
	createdAt        string
}

var errNoOAuthPending = errors.New("no oauth flow is pending")

// saveOAuthPending replaces any earlier flow, so at most one can complete. The
// session token hash is stored because SQLite reuses session row ids.
func (s *Server) saveOAuthPending(ctx context.Context, p oauthPending) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `DELETE FROM domain_oauth_pending`); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx,
		`INSERT INTO domain_oauth_pending (session_id, session_token_hash, state_hash, binding_hash, code_verifier, created_at)
		 VALUES (?, ?, ?, ?, ?, ?)`,
		p.sessionID, p.sessionTokenHash, p.stateHash, p.bindingHash, p.codeVerifier, time.Now().UTC().Format(time.RFC3339Nano)); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Server) loadOAuthPending(ctx context.Context) (oauthPending, error) {
	var p oauthPending
	err := s.db.QueryRowContext(ctx,
		`SELECT session_id, session_token_hash, state_hash, binding_hash, code_verifier, created_at FROM domain_oauth_pending LIMIT 1`).
		Scan(&p.sessionID, &p.sessionTokenHash, &p.stateHash, &p.bindingHash, &p.codeVerifier, &p.createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		return oauthPending{}, errNoOAuthPending
	}
	return p, err
}

// consumeOAuthPending succeeds for exactly one caller.
func (s *Server) consumeOAuthPending(ctx context.Context, p oauthPending) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM domain_oauth_pending WHERE state_hash = ? AND binding_hash = ?`, p.stateHash, p.bindingHash)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return errNoOAuthPending
	}
	return nil
}

func (p oauthPending) expired(now time.Time) bool {
	created, err := time.Parse(time.RFC3339Nano, p.createdAt)
	return err != nil || now.Sub(created) > oauthPendingMaxAge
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
	if s.cloudflare != nil {
		return s.cloudflare, nil
	}
	return &cloudflare.HTTPClient{Token: token}, nil
}
