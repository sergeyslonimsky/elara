package token_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/usecase/token"
)

func TestService_Authenticate(t *testing.T) {
	t.Parallel()

	const (
		username = "ci-abcdef"
		raw      = "elara_correct-secret"
	)

	past := time.Now().Add(-time.Hour)
	future := time.Now().Add(time.Hour)

	tests := []struct {
		name     string
		username string
		password string
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		want     *domain.Token
	}{
		{
			name:     "success",
			username: username,
			password: raw,
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByUsername(gomock.Any(), username).Return(&domain.Token{
					ID:        "t1",
					Username:  username,
					TokenHash: token.HashRawToken(raw),
					ExpiresAt: &future,
				}, nil)
			},
			want: &domain.Token{
				ID:        "t1",
				Username:  username,
				TokenHash: token.HashRawToken(raw),
				ExpiresAt: &future,
			},
		},
		{
			name:     "success without expiry",
			username: username,
			password: raw,
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByUsername(gomock.Any(), username).Return(&domain.Token{
					ID:        "t1",
					Username:  username,
					TokenHash: token.HashRawToken(raw),
				}, nil)
			},
			want: &domain.Token{
				ID:        "t1",
				Username:  username,
				TokenHash: token.HashRawToken(raw),
			},
		},
		{
			name:     "unknown username",
			username: "nobody-aaaaaa",
			password: raw,
			mockFunc: func(m mocks) {
				m.store.EXPECT().
					GetByUsername(gomock.Any(), "nobody-aaaaaa").
					Return(nil, fmt.Errorf("token username: %w", storage.ErrResourceNotFound))
			},
			errIs: domain.ErrInvalidCredential,
		},
		{
			name:     "store failure still reads as invalid credential",
			username: username,
			password: raw,
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByUsername(gomock.Any(), username).Return(nil, errors.New("db error"))
			},
			wantErr: `lookup "ci-abcdef": invalid credential (db error)`,
		},
		{
			name:     "wrong secret",
			username: username,
			password: "elara_wrong-secret",
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByUsername(gomock.Any(), username).Return(&domain.Token{
					ID:        "t1",
					Username:  username,
					TokenHash: token.HashRawToken(raw),
				}, nil)
			},
			wantErr: "token t1: secret mismatch: invalid credential",
		},
		{
			name:     "expired token",
			username: username,
			password: raw,
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByUsername(gomock.Any(), username).Return(&domain.Token{
					ID:        "t1",
					Username:  username,
					TokenHash: token.HashRawToken(raw),
					ExpiresAt: &past,
				}, nil)
			},
			wantErr: "token t1: expired: invalid credential",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m := setupService(t)
			tt.mockFunc(m)

			got, err := svc.Authenticate(t.Context(), tt.username, tt.password)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				assert.Nil(t, got)

				return
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.ErrorIs(t, err, domain.ErrInvalidCredential, "every failure must wrap ErrInvalidCredential")
				assert.Nil(t, got)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestService_AuthenticateSecret(t *testing.T) {
	t.Parallel()

	const (
		raw = "elara_correct-secret"
		ip  = "10.0.0.7"
	)

	hash := token.HashRawToken(raw)
	future := time.Now().Add(time.Hour)
	past := time.Now().Add(-time.Hour)
	recently := time.Now().Add(-10 * time.Second)
	longAgo := time.Now().Add(-2 * time.Minute)

	stored := func(expiresAt, lastUsedAt *time.Time) *domain.Token {
		return &domain.Token{ID: "t1", TokenHash: hash, ExpiresAt: expiresAt, LastUsedAt: lastUsedAt}
	}

	tests := []struct {
		name     string
		mockFunc func(m mocks)
		wantErr  string
		want     *domain.Token
	}{
		{
			name: "never used token records its use",
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByHash(gomock.Any(), hash).Return(stored(&future, nil), nil)
				m.store.EXPECT().UpdateLastUsed(gomock.Any(), hash, ip, gomock.Any()).Return(nil)
			},
			want: stored(&future, nil),
		},
		{
			name: "use recorded long ago is recorded again",
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByHash(gomock.Any(), hash).Return(stored(nil, &longAgo), nil)
				m.store.EXPECT().UpdateLastUsed(gomock.Any(), hash, ip, gomock.Any()).Return(nil)
			},
			want: stored(nil, &longAgo),
		},
		{
			name: "use recorded recently writes nothing",
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByHash(gomock.Any(), hash).Return(stored(nil, &recently), nil)
			},
			want: stored(nil, &recently),
		},
		{
			name: "failure to record the use does not fail authentication",
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByHash(gomock.Any(), hash).Return(stored(nil, nil), nil)
				m.store.EXPECT().UpdateLastUsed(gomock.Any(), hash, ip, gomock.Any()).Return(errors.New("db down"))
			},
			want: stored(nil, nil),
		},
		{
			name: "unknown secret",
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByHash(gomock.Any(), hash).Return(nil, storage.ErrResourceNotFound)
			},
			wantErr: "lookup by secret: invalid credential",
		},
		{
			name: "expired token records nothing",
			mockFunc: func(m mocks) {
				m.store.EXPECT().GetByHash(gomock.Any(), hash).Return(stored(&past, nil), nil)
			},
			wantErr: "token t1: expired: invalid credential",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m := setupService(t)
			tt.mockFunc(m)

			got, err := svc.AuthenticateSecret(t.Context(), raw, ip)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.ErrorIs(t, err, domain.ErrInvalidCredential)
				assert.Nil(t, got)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

// TestService_AuthenticateSecretInFlight holds the first request of a token
// inside UpdateLastUsed and sends a second request meanwhile.
func TestService_AuthenticateSecretInFlight(t *testing.T) {
	t.Parallel()

	const (
		first = "elara_first"
		ip    = "10.0.0.7"
	)

	tests := []struct {
		name   string
		second string
		// secondRecords says whether the second request writes its use.
		secondRecords bool
	}{
		{name: "a concurrent request of the same token skips recording", second: first},
		{name: "a concurrent request of another token records its use", second: "elara_second", secondRecords: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m := setupService(t)

			for _, raw := range []string{first, tt.second} {
				h := token.HashRawToken(raw)
				m.store.EXPECT().GetByHash(gomock.Any(), h).Return(&domain.Token{ID: raw, TokenHash: h}, nil).AnyTimes()
			}

			entered := make(chan struct{})
			release := make(chan struct{})
			firstHash := token.HashRawToken(first)

			m.store.EXPECT().UpdateLastUsed(gomock.Any(), firstHash, ip, gomock.Any()).DoAndReturn(
				func(context.Context, string, string, time.Time) error {
					close(entered)
					<-release

					return nil
				},
			)

			if tt.secondRecords {
				m.store.EXPECT().
					UpdateLastUsed(gomock.Any(), token.HashRawToken(tt.second), ip, gomock.Any()).
					Return(nil)
			}

			// Once the first record is done, the first token records again
			// (the stub store never advances LastUsedAt).
			m.store.EXPECT().UpdateLastUsed(gomock.Any(), firstHash, ip, gomock.Any()).Return(nil)

			done := make(chan error, 1)

			go func() {
				_, err := svc.AuthenticateSecret(t.Context(), first, ip)
				done <- err
			}()

			<-entered

			_, err := svc.AuthenticateSecret(t.Context(), tt.second, ip)
			require.NoError(t, err)

			close(release)
			require.NoError(t, <-done)

			_, err = svc.AuthenticateSecret(t.Context(), first, ip)
			require.NoError(t, err)
		})
	}
}
