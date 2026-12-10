package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func validPAT(now time.Time) domain.PAT {
	return domain.PAT{
		ID:         "pat-1",
		UserID:     "user-1",
		Name:       "laptop",
		SecretHash: domain.HashPATSecret("elp_secret"),
		CreatedAt:  now,
		ExpiresAt:  now.Add(time.Hour),
	}
}

func TestPATScope_Normalize(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		scope   domain.PATScope
		want    domain.PATScope
		wantErr string
	}{
		{
			name:  "zero scope stays zero",
			scope: domain.PATScope{},
			want:  domain.PATScope{},
		},
		{
			name:  "read only is kept",
			scope: domain.PATScope{ReadOnly: true},
			want:  domain.PATScope{ReadOnly: true},
		},
		{
			name:  "namespaces are de-duplicated and sorted",
			scope: domain.PATScope{Namespaces: []string{"prod", "dev", "prod", "dev"}},
			want:  domain.PATScope{Namespaces: []string{"dev", "prod"}},
		},
		{
			name:  "namespaces are kept byte for byte, whitespace included",
			scope: domain.PATScope{Namespaces: []string{" ns ", "ns", " ns", "ns"}},
			want:  domain.PATScope{Namespaces: []string{" ns", " ns ", "ns"}},
		},
		{
			name:  "whitespace-only namespace is a valid name",
			scope: domain.PATScope{Namespaces: []string{"dev", "  "}},
			want:  domain.PATScope{Namespaces: []string{"  ", "dev"}},
		},
		{
			name:  "non-canonical namespaces are accepted",
			scope: domain.PATScope{Namespaces: []string{"Prod_1", "my.service", string([]rune{0x65e5, 0x672c})}},
			want:  domain.PATScope{Namespaces: []string{"Prod_1", "my.service", string([]rune{0x65e5, 0x672c})}},
		},
		{
			name:    "empty namespace is rejected",
			scope:   domain.PATScope{Namespaces: []string{"dev", ""}},
			wantErr: "validation: scope.namespaces: scope.namespaces is required",
		},
		{
			name:    "wildcard namespace is rejected",
			scope:   domain.PATScope{Namespaces: []string{"dev", "*"}},
			wantErr: `validation: scope.namespaces: scope.namespaces must not be "*"`,
		},
		{
			name:    "namespace with slash is rejected",
			scope:   domain.PATScope{Namespaces: []string{"a/b"}},
			wantErr: `validation: scope.namespaces: scope.namespaces must not contain "/"`,
		},
		{
			name:    "dot-dot namespace is rejected",
			scope:   domain.PATScope{Namespaces: []string{".."}},
			wantErr: `validation: scope.namespaces: scope.namespaces must not be "." or ".."`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := tt.scope.Normalize()

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				assert.True(t, domain.IsValidationError(err))

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestPATScope_AllowsNamespace(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		scope         domain.PATScope
		ns            string
		want          bool
		wantNarrowing bool
	}{
		{name: "unscoped allows any namespace", scope: domain.PATScope{}, ns: "prod", want: true},
		{
			name:          "listed namespace is allowed",
			scope:         domain.PATScope{Namespaces: []string{"dev", "prod"}},
			ns:            "prod",
			want:          true,
			wantNarrowing: true,
		},
		{
			name:          "unlisted namespace is refused",
			scope:         domain.PATScope{Namespaces: []string{"dev"}},
			ns:            "prod",
			want:          false,
			wantNarrowing: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.scope.AllowsNamespace(tt.ns))
			assert.Equal(t, tt.wantNarrowing, tt.scope.NarrowsNamespaces())
		})
	}
}

func TestPATScope_AllowsAction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		scope  domain.PATScope
		action domain.Action
		want   bool
	}{
		{name: "read allowed", scope: domain.PATScope{}, action: domain.ActionRead, want: true},
		{name: "write allowed", scope: domain.PATScope{}, action: domain.ActionWrite, want: true},
		{
			name:   "read allowed when read only",
			scope:  domain.PATScope{ReadOnly: true},
			action: domain.ActionRead,
			want:   true,
		},
		{name: "write refused when read only", scope: domain.PATScope{ReadOnly: true}, action: domain.ActionWrite},
		{name: "wildcard action refused", scope: domain.PATScope{}, action: domain.ActionAll},
		{name: "unknown action refused", scope: domain.PATScope{}, action: domain.Action("delete")},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, tt.scope.AllowsAction(tt.action))
		})
	}
}

func TestPAT_EnsureUsable(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	revokedAt := now.Add(-time.Minute)

	tests := []struct {
		name  string
		pat   domain.PAT
		errIs error
	}{
		{
			name: "active",
			pat:  domain.PAT{ExpiresAt: now.Add(time.Second)},
		},
		{
			name:  "expires exactly now",
			pat:   domain.PAT{ExpiresAt: now},
			errIs: domain.ErrPATExpired,
		},
		{
			name:  "expired",
			pat:   domain.PAT{ExpiresAt: now.Add(-time.Second)},
			errIs: domain.ErrPATExpired,
		},
		{
			name:  "revoked wins over expiry",
			pat:   domain.PAT{ExpiresAt: now.Add(-time.Second), RevokedAt: &revokedAt},
			errIs: domain.ErrPATRevoked,
		},
		{
			name:  "revoked and not expired",
			pat:   domain.PAT{ExpiresAt: now.Add(time.Hour), RevokedAt: &revokedAt},
			errIs: domain.ErrPATRevoked,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.pat.EnsureUsable(now)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				// Every PAT authentication failure is an invalid credential on the wire.
				require.ErrorIs(t, err, domain.ErrInvalidCredential)

				return
			}

			require.NoError(t, err)
		})
	}
}

func TestPAT_Validate(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		mutate  func(*domain.PAT)
		wantErr string
	}{
		{name: "valid", mutate: func(*domain.PAT) {}},
		{name: "missing id", mutate: func(p *domain.PAT) { p.ID = "" }, wantErr: "validation: id: id is required"},
		{
			name:    "missing user id",
			mutate:  func(p *domain.PAT) { p.UserID = "" },
			wantErr: "validation: userId: user_id is required",
		},
		{
			name:    "blank name",
			mutate:  func(p *domain.PAT) { p.Name = "   " },
			wantErr: "validation: name: name is required",
		},
		{
			name:    "missing secret hash",
			mutate:  func(p *domain.PAT) { p.SecretHash = "" },
			wantErr: "validation: secretHash: secret hash is required",
		},
		{
			name:    "missing created at",
			mutate:  func(p *domain.PAT) { p.CreatedAt = time.Time{} },
			wantErr: "validation: createdAt: created_at is required",
		},
		{
			name:    "expiry equal to creation",
			mutate:  func(p *domain.PAT) { p.ExpiresAt = p.CreatedAt },
			wantErr: "validation: expiresAt: expires_at must be after created_at",
		},
		{
			name:    "missing expiry",
			mutate:  func(p *domain.PAT) { p.ExpiresAt = time.Time{} },
			wantErr: "validation: expiresAt: expires_at must be after created_at",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			p := validPAT(now)
			tt.mutate(&p)

			err := p.Validate()

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}

func TestValidatePATName(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		input   string
		wantErr string
	}{
		{name: "simple", input: "ci laptop"},
		{name: "exactly max runes", input: strings.Repeat("я", domain.MaxPATNameLen)},
		{name: "empty", input: "", wantErr: "validation: name: name is required"},
		{name: "whitespace only", input: " \t ", wantErr: "validation: name: name is required"},
		{
			name:    "one rune over max",
			input:   strings.Repeat("я", domain.MaxPATNameLen+1),
			wantErr: "validation: name: name must be at most 128 characters",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := domain.ValidatePATName(tt.input)

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}

func TestIsPATSecret(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  bool
	}{
		{name: "pat prefix", input: "elp_abc", want: true},
		{name: "bare prefix", input: "elp_", want: true},
		{name: "service token secret", input: "elr_abc"},
		{name: "prefix not at start", input: "xelp_abc"},
		{name: "upper-case prefix", input: "ELP_abc"},
		{name: "empty", input: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, domain.IsPATSecret(tt.input))
		})
	}
}

func TestNewPATSecret(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "secret carries prefix and matches its hash"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			raw, hash, err := domain.NewPATSecret()
			require.NoError(t, err)

			assert.True(t, domain.IsPATSecret(raw))
			assert.Len(t, raw, len(domain.PATSecretPrefix)+43) // 32 bytes, raw base64url
			assert.Equal(t, domain.HashPATSecret(raw), hash)
			assert.Len(t, hash, 64)
			assert.NotContains(t, hash, domain.PATSecretPrefix)

			raw2, hash2, err := domain.NewPATSecret()
			require.NoError(t, err)
			assert.NotEqual(t, raw, raw2)
			assert.NotEqual(t, hash, hash2)
		})
	}
}

func TestHashPATSecret(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		input string
		want  string
	}{
		{
			name:  "sha-256 hex of the raw secret",
			input: "abc",
			want:  "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
		},
		{
			name:  "empty",
			input: "",
			want:  "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			assert.Equal(t, tt.want, domain.HashPATSecret(tt.input))
		})
	}
}

func TestPATEvent_Validate(t *testing.T) {
	t.Parallel()

	now := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

	tests := []struct {
		name    string
		mutate  func(*domain.PATEvent)
		wantErr string
	}{
		{name: "valid", mutate: func(*domain.PATEvent) {}},
		{name: "missing id", mutate: func(e *domain.PATEvent) { e.ID = "" }, wantErr: "validation: id: id is required"},
		{
			name:    "missing type",
			mutate:  func(e *domain.PATEvent) { e.Type = "" },
			wantErr: "validation: type: type is required",
		},
		{
			name:    "missing pat id",
			mutate:  func(e *domain.PATEvent) { e.PATID = "" },
			wantErr: "validation: patId: pat_id is required",
		},
		{
			name:    "missing user id",
			mutate:  func(e *domain.PATEvent) { e.UserID = "" },
			wantErr: "validation: userId: user_id is required",
		},
		{
			name:    "missing timestamp",
			mutate:  func(e *domain.PATEvent) { e.Timestamp = time.Time{} },
			wantErr: "validation: timestamp: timestamp is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			e := domain.PATEvent{
				ID:        "evt-1",
				PATID:     "pat-1",
				UserID:    "user-1",
				Type:      domain.PATEventCreated,
				Timestamp: now,
			}
			tt.mutate(&e)

			err := e.Validate()

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
