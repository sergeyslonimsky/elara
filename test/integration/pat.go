package integration

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/casbin"
	patuc "github.com/sergeyslonimsky/elara/internal/usecase/pat" //nolint:depguard // test seeding: PATs are issued as the profile UI does
)

// IssuedPAT is a personal access token issued in a test: its ID (to revoke
// it) and the raw secret shown once at issue.
type IssuedPAT struct {
	ID     string
	Secret string
}

// UserInfo returns the AuthInfo of the user with email, as a session for that
// user would carry it.
func (s *Suite) UserInfo(t *testing.T, email string) domain.AuthInfo {
	t.Helper()

	user, err := s.Adapters.AuthUsers.GetByEmail(t.Context(), email)
	require.NoError(t, err)

	return domain.AuthInfo{UserID: user.ID.String(), Email: user.Email}
}

// IssuePAT issues a PAT for the user with email through the PAT usecase, the
// way the profile UI does (default expiry), and returns it with its secret.
func (s *Suite) IssuePAT(t *testing.T, email string, scope domain.PATScope) IssuedPAT {
	t.Helper()

	issued, secret, err := s.Services.PAT.Issue(t.Context(), s.UserInfo(t, email), patuc.IssueInput{
		Name:  "integration",
		Scope: scope,
	})
	require.NoError(t, err)

	return IssuedPAT{ID: issued.ID, Secret: secret}
}

// StoreExpiredPAT stores a PAT for the user with email that expired an hour
// ago and returns its raw secret. The usecase refuses to issue one, so it is
// written straight to the repository.
func (s *Suite) StoreExpiredPAT(t *testing.T, email string) string {
	t.Helper()

	raw, hash, err := domain.NewPATSecret()
	require.NoError(t, err)

	now := time.Now().UTC()
	require.NoError(t, s.Adapters.PATRepo.Create(t.Context(), &domain.PAT{
		ID:         uuid.New().String(),
		UserID:     s.UserInfo(t, email).UserID,
		Name:       "expired",
		SecretHash: hash,
		CreatedAt:  now.Add(-2 * time.Hour),
		ExpiresAt:  now.Add(-time.Hour),
	}))

	return raw
}

// RemoveFromGroup drops the user with email from group. Its p-rules stay, so
// other members keep their rights.
func (s *Suite) RemoveFromGroup(t *testing.T, email, group string) {
	t.Helper()

	userID := s.UserInfo(t, email).UserID

	require.NoError(t, s.Managers.Enforcer.WriteTx(
		t.Context(),
		s.Adapters.StorageManager,
		func(_ context.Context, txe *casbin.TxEnforcer) error {
			return txe.RemoveRoleForUser(userID, domain.GroupResource(group), domain.MembershipDomain)
		},
	))
	require.NoError(t, s.Managers.Enforcer.LoadPolicy())
}

// NamespacePerms grants group each of actions on namespace content in every
// one of namespaces ("*" for all of them).
func NamespacePerms(group string, actions []domain.Action, namespaces ...string) []GroupPerm {
	out := make([]GroupPerm, 0, len(actions)*len(namespaces))

	for _, ns := range namespaces {
		for _, action := range actions {
			out = append(out, GroupPerm{
				Group:  group,
				Object: domain.ObjectNamespace,
				Action: action,
				Domain: domain.NamespaceResource(ns),
			})
		}
	}

	return out
}
