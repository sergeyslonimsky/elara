package authctx_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	auth2 "github.com/sergeyslonimsky/elara/internal/authctx"
)

func TestWithPrincipal_And_PrincipalFromContext(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		principal *auth2.Principal
	}{
		{
			name:      "with principal",
			principal: &auth2.Principal{IssuedBy: "alice@example.com", Name: "Alice"},
		},
		{
			name:      "nil principal",
			principal: nil,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()

			ctx := auth2.WithPrincipal(context.Background(), tc.principal)
			got, ok := auth2.PrincipalFromContext(ctx)

			require.True(t, ok)
			assert.Equal(t, tc.principal, got)
		})
	}
}

func TestPrincipalFromContext_Missing(t *testing.T) {
	t.Parallel()

	got, ok := auth2.PrincipalFromContext(context.Background())

	assert.False(t, ok)
	assert.Nil(t, got)
}
