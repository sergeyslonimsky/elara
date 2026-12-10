package patscope_test

import (
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/service/authz/patscope"
	patscope_mock "github.com/sergeyslonimsky/elara/internal/service/authz/patscope/mocks"
)

// TestAuthorizer_AuthorizeRange_NamespaceNames pins that a PAT's namespace
// scope is matched byte for byte (ADR 0005). The owner is made to hold every
// namespace, so only the scope can refuse: a star in a scoped name is no glob,
// and names differing only in case are different namespaces.
func TestAuthorizer_AuthorizeRange_NamespaceNames(t *testing.T) {
	t.Parallel()

	ownerHoldsAll := func(perms *patscope_mock.Mockpermissions) {
		perms.EXPECT().HasNamespace(ownerID, gomock.Any(), domain.ActionRead).Return(true).AnyTimes()
	}

	tests := []struct {
		name     string
		scope    domain.PATScope
		keys     domain.KeyRange
		mockFunc func(perms *patscope_mock.Mockpermissions)
		errIs    error
		wantErr  string
	}{
		{
			name:  "star name reaches its own key",
			scope: domain.PATScope{Namespaces: []string{"a*"}},
			keys:  domaintest.SingleKeyRange(domain.KeyRef{Namespace: "a*", Path: "/k"}),
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, "a*", domain.ActionRead).Return(true)
			},
		},
		{
			name:     "star name does not reach a namespace it would glob",
			scope:    domain.PATScope{Namespaces: []string{"a*"}},
			keys:     domaintest.SingleKeyRange(domain.KeyRef{Namespace: "ab", Path: "/k"}),
			mockFunc: ownerHoldsAll,
			errIs:    domain.ErrForbidden,
			wantErr:  "namespace not in token scope",
		},
		{
			name:     "star name does not reach the whole of a globbed namespace",
			scope:    domain.PATScope{Namespaces: []string{"a*"}},
			keys:     domaintest.NamespaceKeyRange("abc"),
			mockFunc: ownerHoldsAll,
			errIs:    domain.ErrForbidden,
			wantErr:  "namespace not in token scope",
		},
		{
			name:     "star name does not reach its own prefix",
			scope:    domain.PATScope{Namespaces: []string{"a*"}},
			keys:     domaintest.SingleKeyRange(domain.KeyRef{Namespace: "a", Path: "/k"}),
			mockFunc: ownerHoldsAll,
			errIs:    domain.ErrForbidden,
			wantErr:  "namespace not in token scope",
		},
		{
			name:     "star name still narrows a range across namespaces",
			scope:    domain.PATScope{Namespaces: []string{"a*"}},
			keys:     domaintest.FullKeyRange(),
			mockFunc: ownerHoldsAll,
			errIs:    domain.ErrForbidden,
			wantErr:  "range spanning multiple namespaces requires a scope that does not narrow namespaces",
		},
		{
			name:  "mixed case name reaches itself",
			scope: domain.PATScope{Namespaces: []string{"MyApp"}},
			keys:  domaintest.NamespaceKeyRange("MyApp"),
			mockFunc: func(perms *patscope_mock.Mockpermissions) {
				perms.EXPECT().HasNamespace(ownerID, "MyApp", domain.ActionRead).Return(true)
			},
		},
		{
			name:     "mixed case name does not reach the lower case one",
			scope:    domain.PATScope{Namespaces: []string{"MyApp"}},
			keys:     domaintest.SingleKeyRange(domain.KeyRef{Namespace: "myapp", Path: "/k"}),
			mockFunc: ownerHoldsAll,
			errIs:    domain.ErrForbidden,
			wantErr:  "namespace not in token scope",
		},
		{
			name:     "lower case name does not reach the mixed case one",
			scope:    domain.PATScope{Namespaces: []string{"myapp"}},
			keys:     domaintest.NamespaceKeyRange("MyApp"),
			mockFunc: ownerHoldsAll,
			errIs:    domain.ErrForbidden,
			wantErr:  "namespace not in token scope",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			ctrl := gomock.NewController(t)
			perms := patscope_mock.NewMockpermissions(ctrl)
			tt.mockFunc(perms)

			err := patscope.New(perms).AuthorizeRange(t.Context(), patGrant(tt.scope), tt.keys, domain.ActionRead)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}

			require.NoError(t, err)
		})
	}
}
