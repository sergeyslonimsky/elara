package domain_test

import (
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestSession_IsActive(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		revokedAt *time.Time
		want      bool
	}{
		{
			name:      "nil RevokedAt is active",
			revokedAt: nil,
			want:      true,
		},
		{
			name:      "non-nil RevokedAt is not active",
			revokedAt: new(time.Now()),
			want:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := domain.Session{RevokedAt: tt.revokedAt}
			assert.Equal(t, tt.want, s.IsActive())
		})
	}
}

func TestSession_IsExpired(t *testing.T) {
	t.Parallel()

	now := time.Now()

	tests := []struct {
		name      string
		expiresAt time.Time
		now       time.Time
		want      bool
	}{
		{
			name:      "ExpiresAt in the future is not expired",
			expiresAt: now.Add(time.Hour),
			now:       now,
			want:      false,
		},
		{
			name:      "ExpiresAt in the past is expired",
			expiresAt: now.Add(-time.Hour),
			now:       now,
			want:      true,
		},
		{
			name:      "ExpiresAt equal to now is expired",
			expiresAt: now,
			now:       now,
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := domain.Session{ExpiresAt: tt.expiresAt}
			assert.Equal(t, tt.want, s.IsExpired(tt.now))
		})
	}
}

func TestSession_EndedBefore(t *testing.T) {
	t.Parallel()

	cutoff := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name      string
		expiresAt time.Time
		revokedAt *time.Time
		want      bool
	}{
		{
			name:      "expired before t",
			expiresAt: cutoff.Add(-time.Hour),
			want:      true,
		},
		{
			name:      "revoked before t, expires later",
			expiresAt: cutoff.Add(24 * time.Hour),
			revokedAt: new(cutoff.Add(-time.Minute)),
			want:      true,
		},
		{
			name:      "live: neither expired nor revoked",
			expiresAt: cutoff.Add(time.Hour),
			want:      false,
		},
		{
			name:      "revoked after t, expires later",
			expiresAt: cutoff.Add(24 * time.Hour),
			revokedAt: new(cutoff.Add(time.Minute)),
			want:      false,
		},
		{
			name:      "expires exactly at t",
			expiresAt: cutoff,
			want:      false,
		},
		{
			name:      "revoked exactly at t, expires later",
			expiresAt: cutoff.Add(time.Hour),
			revokedAt: new(cutoff),
			want:      false,
		},
		{
			name:      "revoked after t but expired before it",
			expiresAt: cutoff.Add(-time.Hour),
			revokedAt: new(cutoff.Add(time.Hour)),
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := domain.Session{ExpiresAt: tt.expiresAt, RevokedAt: tt.revokedAt}
			assert.Equal(t, tt.want, s.EndedBefore(cutoff))
		})
	}
}

func TestSession_EnsureActive(t *testing.T) {
	t.Parallel()

	now := time.Now()
	revokedAt := now.Add(-time.Minute)

	tests := []struct {
		name    string
		session domain.Session
		now     time.Time
		errIs   error
	}{
		{
			name: "active and not expired returns nil",
			session: domain.Session{
				ExpiresAt: now.Add(time.Hour),
				RevokedAt: nil,
			},
			now:   now,
			errIs: nil,
		},
		{
			name: "revoked returns ErrSessionRevoked",
			session: domain.Session{
				ExpiresAt: now.Add(time.Hour),
				RevokedAt: &revokedAt,
			},
			now:   now,
			errIs: domain.ErrSessionRevoked,
		},
		{
			name: "active but expired returns ErrSessionExpired",
			session: domain.Session{
				ExpiresAt: now.Add(-time.Hour),
				RevokedAt: nil,
			},
			now:   now,
			errIs: domain.ErrSessionExpired,
		},
		{
			name: "revoked and expired returns ErrSessionRevoked (revoked wins)",
			session: domain.Session{
				ExpiresAt: now.Add(-time.Hour),
				RevokedAt: &revokedAt,
			},
			now:   now,
			errIs: domain.ErrSessionRevoked,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.session.EnsureActive(tt.now)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}
			require.NoError(t, err)
		})
	}
}

func TestNewSessionID(t *testing.T) {
	t.Parallel()

	t.Run("produces non-empty base64 URL output", func(t *testing.T) {
		t.Parallel()

		id, err := domain.NewSessionID()
		require.NoError(t, err)
		assert.NotEmpty(t, id)
	})

	t.Run("length is deterministic 44 chars", func(t *testing.T) {
		t.Parallel()

		id, err := domain.NewSessionID()
		require.NoError(t, err)
		// 32 random bytes → base64 URLEncoding with padding = ceil(32/3)*4 = 44 chars
		assert.Len(t, id, 44)
	})

	t.Run("uniqueness across 1000 calls", func(t *testing.T) {
		t.Parallel()

		seen := make(map[string]struct{}, 1000)
		for range 1000 {
			id, err := domain.NewSessionID()
			require.NoError(t, err)
			seen[id] = struct{}{}
		}
		assert.Len(t, seen, 1000)
	})
}

func TestSessionHandle(t *testing.T) {
	t.Parallel()

	base64URL := regexp.MustCompile(`^[A-Za-z0-9_-]{16}$`)

	tests := []struct {
		name string
		id   string
		want string
	}{
		{
			name: "pinned digest of a plain id",
			id:   "sess-1",
			want: "q-Yz86R6J1gXTqvp",
		},
		{
			name: "empty id still yields a full handle",
			id:   "",
			want: "47DEQpj8HBSa-_TI",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got := domain.SessionHandle(tt.id)

			assert.Equal(t, tt.want, got)
			assert.Equal(t, got, domain.SessionHandle(tt.id), "deterministic")
			assert.Regexp(t, base64URL, got)
			assert.NotEqual(t, tt.id, got)
		})
	}

	t.Run("generated ids map to distinct handles that are not the id", func(t *testing.T) {
		t.Parallel()

		seen := make(map[string]struct{}, 100)

		for range 100 {
			id, err := domain.NewSessionID()
			require.NoError(t, err)

			h := domain.SessionHandle(id)
			assert.Regexp(t, base64URL, h)
			assert.NotEqual(t, id, h)
			assert.NotContains(t, id, h)

			seen[h] = struct{}{}
		}

		assert.Len(t, seen, 100)
	})
}

func TestSession_Handle(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		id   string
	}{
		{name: "matches SessionHandle of the id", id: "sess-1"},
		{name: "empty id", id: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			s := &domain.Session{ID: tt.id}

			assert.Equal(t, domain.SessionHandle(tt.id), s.Handle())
		})
	}
}

func TestSession_Status(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 15, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		session domain.Session
		want    domain.SessionStatus
	}{
		{
			name:    "active before expiry",
			session: domain.Session{ExpiresAt: now.Add(time.Second)},
			want:    domain.SessionStatusActive,
		},
		{
			name:    "expired exactly at ExpiresAt",
			session: domain.Session{ExpiresAt: now},
			want:    domain.SessionStatusExpired,
		},
		{
			name:    "expired after ExpiresAt",
			session: domain.Session{ExpiresAt: now.Add(-time.Hour)},
			want:    domain.SessionStatusExpired,
		},
		{
			name:    "revoked while still within lifetime",
			session: domain.Session{ExpiresAt: now.Add(time.Hour), RevokedAt: new(now.Add(-time.Minute))},
			want:    domain.SessionStatusRevoked,
		},
		{
			name:    "revoked wins over expired",
			session: domain.Session{ExpiresAt: now.Add(-time.Hour), RevokedAt: new(now.Add(-2 * time.Hour))},
			want:    domain.SessionStatusRevoked,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.session.Status(now))
		})
	}
}
