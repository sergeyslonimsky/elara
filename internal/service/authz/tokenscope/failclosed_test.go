package tokenscope_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

// The token rules refuse what they were not written for, even for a token
// granted everything.
func TestAuthorizer_AuthorizeRange_FailsClosed(t *testing.T) {
	t.Parallel()

	everything := scoped(domain.RoleWriter, "*")
	key := domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ns", Path: "/k"})

	tests := []struct {
		name   string
		keys   domain.KeyRange
		action domain.Action
		errIs  error
	}{
		{
			name:   "invalid key range",
			keys:   domain.KeyRange{},
			action: domain.ActionRead,
			errIs:  domain.ErrInvalidKeyRange,
		},
		{name: "action all", keys: key, action: domain.ActionAll, errIs: domain.ErrForbidden},
		{name: "empty action", keys: key, action: "", errIs: domain.ErrForbidden},
		{name: "unknown action", keys: key, action: "delete", errIs: domain.ErrForbidden},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			err := tokenscope.New().AuthorizeRange(t.Context(), everything, tt.keys, tt.action)
			require.ErrorIs(t, err, tt.errIs)
			require.ErrorIs(t, err, domain.ErrForbidden)
		})
	}
}
