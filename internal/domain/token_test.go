package domain_test

import (
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func validToken() domain.Token {
	return domain.Token{
		ID:         "token-1",
		IssuedBy:   "alice@example.com",
		Name:       "my-token",
		Username:   "my-token-k7x2pq",
		TokenHash:  "abc123def456",
		Namespaces: []string{"prod"},
		Role:       "reader",
		CreatedAt:  time.Now(),
	}
}

func TestToken_Validate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		token   domain.Token
		wantErr bool
		errMsg  string
	}{
		{name: "valid token", token: validToken()},
		{
			name: "empty ID",
			token: func() domain.Token {
				tok := validToken()
				tok.ID = ""

				return tok
			}(),
			wantErr: true, errMsg: "id",
		},
		{
			name: "empty issuedBy",
			token: func() domain.Token {
				tok := validToken()
				tok.IssuedBy = ""

				return tok
			}(),
			wantErr: true, errMsg: "issuedBy",
		},
		{
			name: "invalid email no at sign",
			token: func() domain.Token {
				tok := validToken()
				tok.IssuedBy = "notanemail"

				return tok
			}(),
			wantErr: true, errMsg: "issuedBy",
		},
		{
			name: "empty name",
			token: func() domain.Token {
				tok := validToken()
				tok.Name = ""

				return tok
			}(),
			wantErr: true, errMsg: "name",
		},
		{
			name: "name prefix too long",
			token: func() domain.Token {
				tok := validToken()
				tok.Name = strings.Repeat("a", domain.MaxTokenNamePrefixLen+1)

				return tok
			}(),
			wantErr: true, errMsg: "name",
		},
		{
			name: "name prefix at max length is valid",
			token: func() domain.Token {
				tok := validToken()
				tok.Name = strings.Repeat("a", domain.MaxTokenNamePrefixLen)

				return tok
			}(),
		},
		{
			name: "empty token hash",
			token: func() domain.Token {
				tok := validToken()
				tok.TokenHash = ""

				return tok
			}(),
			wantErr: true, errMsg: "tokenHash",
		},
		{
			name: "name prefix with colon breaks etcdctl --user",
			token: func() domain.Token {
				tok := validToken()
				tok.Name = "ci:prod"

				return tok
			}(),
			wantErr: true, errMsg: "name",
		},
		{
			name: "name prefix with uppercase",
			token: func() domain.Token {
				tok := validToken()
				tok.Name = "CI"

				return tok
			}(),
			wantErr: true, errMsg: "name",
		},
		{
			name: "name prefix ending with separator",
			token: func() domain.Token {
				tok := validToken()
				tok.Name = "ci-"

				return tok
			}(),
			wantErr: true, errMsg: "name",
		},
		{
			name: "name prefix with dots and underscores is valid",
			token: func() domain.Token {
				tok := validToken()
				tok.Name = "billing.ci_deploy-2"

				return tok
			}(),
		},
		{
			name: "empty username",
			token: func() domain.Token {
				tok := validToken()
				tok.Username = ""

				return tok
			}(),
			wantErr: true, errMsg: "username",
		},
		{
			name: "invalid role",
			token: func() domain.Token {
				tok := validToken()
				tok.Role = "admin"

				return tok
			}(),
			wantErr: true, errMsg: "role",
		},
		{
			name: "writer role is valid",
			token: func() domain.Token {
				tok := validToken()
				tok.Role = "writer"

				return tok
			}(),
		},
		{
			name: "empty namespaces returns error",
			token: func() domain.Token {
				tok := validToken()
				tok.Namespaces = nil

				return tok
			}(),
			wantErr: true, errMsg: "namespaces",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tt.token.Validate()

			if tt.wantErr {
				require.Error(t, err)
				assert.True(t, domain.IsValidationError(err))

				if tt.errMsg != "" {
					assert.Contains(t, err.Error(), tt.errMsg)
				}
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestToken_IsExpired(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		expiresAt *time.Time
		want      bool
	}{
		{name: "nil expiry never expires", want: false},
		{name: "past expiry is expired", expiresAt: new(time.Now().Add(-time.Hour)), want: true},
		{
			name:      "future expiry is not expired",
			expiresAt: new(time.Now().Add(time.Hour)),
			want:      false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			tok := validToken()
			tok.ExpiresAt = tt.expiresAt

			assert.Equal(t, tt.want, tok.IsExpired())
		})
	}
}
