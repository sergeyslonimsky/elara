package token

import (
	"context"
	"crypto/subtle"
	"fmt"
	"log/slog"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

// useRecordInterval is how often a token's last use is written: at most once
// per interval, so a busy token does not cost a write transaction per request.
const useRecordInterval = time.Minute

// Authenticate resolves an etcd-style (user name, password) pair to a token:
// username is the token's Username, password is the raw token itself.
//
// Every failure — unknown username, wrong secret, expired token — wraps
// domain.ErrInvalidCredential so the transport can answer all of them with one
// indistinguishable error. The wrapped text says which one it was, for logs.
func (s *Service) Authenticate(ctx context.Context, username, password string) (*domain.Token, error) {
	token, err := s.store.GetByUsername(ctx, username)
	if err != nil {
		return nil, fmt.Errorf("lookup %q: %w (%w)", username, domain.ErrInvalidCredential, err)
	}

	if subtle.ConstantTimeCompare([]byte(HashRawToken(password)), []byte(token.TokenHash)) != 1 {
		return nil, fmt.Errorf("token %s: secret mismatch: %w", token.ID, domain.ErrInvalidCredential)
	}

	if token.IsExpired() {
		return nil, fmt.Errorf("token %s: expired: %w", token.ID, domain.ErrInvalidCredential)
	}

	return token, nil
}

// AuthenticateSecret admits the raw token secret sent on every etcd request:
// it must name an existing, unexpired token. Every failure wraps
// domain.ErrInvalidCredential.
//
// It records the use from ip (a host, no port) at most once per
// useRecordInterval. A failure to record is logged and does not fail the
// request: the audit trail lags, the credential was valid.
func (s *Service) AuthenticateSecret(ctx context.Context, secret, ip string) (*domain.Token, error) {
	token, err := s.store.GetByHash(ctx, HashRawToken(secret))
	if err != nil {
		return nil, fmt.Errorf("lookup by secret: %w (%w)", domain.ErrInvalidCredential, err)
	}

	if token.IsExpired() {
		return nil, fmt.Errorf("token %s: expired: %w", token.ID, domain.ErrInvalidCredential)
	}

	s.markUsed(ctx, token, ip)

	return token, nil
}

// markUsed writes the token's last use when it is due. While one request of
// a token writes it, concurrent requests of the same token skip writing
// instead of queueing a write transaction each.
func (s *Service) markUsed(ctx context.Context, token *domain.Token, ip string) {
	now := time.Now()

	if token.LastUsedAt != nil && now.Sub(*token.LastUsedAt) < useRecordInterval {
		return
	}

	if _, busy := s.recording.LoadOrStore(token.TokenHash, struct{}{}); busy {
		return
	}
	defer s.recording.Delete(token.TokenHash)

	err := s.txm.WithTx(ctx, func(ctx context.Context) error {
		return s.store.UpdateLastUsed(ctx, token.TokenHash, ip, now)
	})
	if err != nil {
		slog.WarnContext(ctx, "token: record use failed", "token_id", token.ID, "err", err)
	}
}
