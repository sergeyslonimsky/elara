package user_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth"
	"github.com/sergeyslonimsky/elara/internal/service/auth/pats"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	"github.com/sergeyslonimsky/elara/internal/service/authz"
	"github.com/sergeyslonimsky/elara/internal/storage"
	grouprepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/group"
	patrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/pat"
	sessionrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/session"
	tokenrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/token"
	userrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/user"
	"github.com/sergeyslonimsky/elara/internal/usecase/user"
	usermock "github.com/sergeyslonimsky/elara/internal/usecase/user/mocks"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
	"github.com/sergeyslonimsky/elara/test/bbolttest"
)

const bystanderEmail = "bystander@example.com"

// credentials are the user-bound and service credentials seeded for the
// cascade tests: what a user lifecycle event must and must not touch.
type credentials struct {
	sessionID       string
	patIDs          []string
	patSecrets      []string
	bystanderSecret string
	tokenID         string
}

func createUser(t *testing.T, users *userrepo.Repository, id uuid.UUID, email string) {
	t.Helper()

	require.NoError(t, users.Create(t.Context(), &domain.User{
		ID:          id,
		Email:       email,
		DisplayName: email,
		Status:      domain.UserStatusActive,
		Identities:  []domain.Identity{{Provider: domain.ProviderBasic, Subject: email}},
	}))
}

// seedCredentials gives target a session, two PATs and a service Token it
// issued, and gives another user one PAT.
func seedCredentials(
	t *testing.T,
	txm storage.Manager,
	pkgManager pkgbbolt.Manager,
	target, bystander uuid.UUID,
) credentials {
	t.Helper()

	sessionSvc := sessions.New(
		sessionrepo.NewRepository(pkgManager),
		sessionrepo.NewEventRepository(pkgManager),
		sessions.RealClock{},
	)
	patSvc := newPATService(pkgManager)

	var creds credentials

	require.NoError(t, txm.WithTx(t.Context(), func(ctx context.Context) error {
		sess, err := sessionSvc.Create(ctx, sessions.CreateParams{
			UserID:     target.String(),
			ClientType: string(domain.ClientTypeWeb),
			IP:         "127.0.0.1",
			UserAgent:  "test-agent",
		})
		if err != nil {
			return err
		}

		creds.sessionID = sess.ID

		for _, name := range []string{"laptop", "ci"} {
			p, raw, err := patSvc.Issue(ctx, pats.IssueParams{UserID: target.String(), Name: name})
			if err != nil {
				return err
			}

			creds.patIDs = append(creds.patIDs, p.ID)
			creds.patSecrets = append(creds.patSecrets, raw)
		}

		_, creds.bystanderSecret, err = patSvc.Issue(ctx, pats.IssueParams{UserID: bystander.String(), Name: "other"})
		if err != nil {
			return err
		}

		creds.tokenID = uuid.NewString()

		return tokenrepo.NewRepository(pkgManager).Create(ctx, &domain.Token{
			ID:         creds.tokenID,
			IssuedBy:   targetEmail,
			Name:       "svc",
			Username:   "svc-abc123",
			TokenHash:  domain.HashPATSecret("service-token-secret"),
			Namespaces: []string{"prod"},
			Role:       domain.RoleReader,
			CreatedAt:  time.Now(),
		})
	}))

	return creds
}

func patEventTypes(t *testing.T, pkgManager pkgbbolt.Manager, patID string) []domain.PATEventType {
	t.Helper()

	evs, err := patrepo.NewEventRepository(pkgManager).ListByPAT(t.Context(), patID)
	require.NoError(t, err)

	out := make([]domain.PATEventType, 0, len(evs))
	for _, e := range evs {
		out = append(out, e.Type)
	}

	return out
}

// TestService_CredentialCascade: deactivating or deleting a user revokes the
// user's sessions and PATs (cascade events, actor = admin), leaves other
// users' PATs working and never touches the service Tokens the user issued.
func TestService_CredentialCascade(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// act runs the lifecycle event and any follow-up (reactivation).
		act func(t *testing.T, svc *user.Service, target uuid.UUID)
		// wantUser asserts the target's account state after act.
		wantUser func(t *testing.T, users *userrepo.Repository, target uuid.UUID)
	}{
		{
			name: "deactivate",
			act: func(t *testing.T, svc *user.Service, target uuid.UUID) {
				t.Helper()

				_, err := svc.Deactivate(t.Context(), adminActor(), target)
				require.NoError(t, err)
			},
			wantUser: func(t *testing.T, users *userrepo.Repository, target uuid.UUID) {
				t.Helper()

				u, err := users.GetByID(t.Context(), target)
				require.NoError(t, err)
				assert.Equal(t, domain.UserStatusDeactivated, u.Status)
			},
		},
		{
			name: "deactivate then reactivate does not restore the pats",
			act: func(t *testing.T, svc *user.Service, target uuid.UUID) {
				t.Helper()

				_, err := svc.Deactivate(t.Context(), adminActor(), target)
				require.NoError(t, err)

				_, err = svc.Reactivate(t.Context(), adminActor(), target)
				require.NoError(t, err)
			},
			wantUser: func(t *testing.T, users *userrepo.Repository, target uuid.UUID) {
				t.Helper()

				u, err := users.GetByID(t.Context(), target)
				require.NoError(t, err)
				assert.Equal(t, domain.UserStatusActive, u.Status)
			},
		},
		{
			name: "delete",
			act: func(t *testing.T, svc *user.Service, target uuid.UUID) {
				t.Helper()

				require.NoError(t, svc.Delete(t.Context(), adminActor(), target))
			},
			wantUser: func(t *testing.T, users *userrepo.Repository, target uuid.UUID) {
				t.Helper()

				_, err := users.GetByID(t.Context(), target)
				require.ErrorIs(t, err, storage.ErrResourceNotFound)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			st := setupServiceReal(t)
			seedAdminAll(t, st)

			target, bystander := uuid.New(), uuid.New()
			createUser(t, st.users, target, targetEmail)
			createUser(t, st.users, bystander, bystanderEmail)

			creds := seedCredentials(t, st.txm, st.pkgManager, target, bystander)

			tt.act(t, st.svc, target)
			tt.wantUser(t, st.users, target)

			sess, err := st.sessionRepo.Get(t.Context(), creds.sessionID)
			require.NoError(t, err)
			assert.False(t, sess.IsActive(), "session must be revoked")

			patSvc := newPATService(st.pkgManager)

			for i, raw := range creds.patSecrets {
				_, err := patSvc.Validate(t.Context(), raw)
				require.ErrorIs(t, err, domain.ErrPATRevoked, "pat %d must be revoked", i)

				p, err := patSvc.Get(t.Context(), creds.patIDs[i])
				require.NoError(t, err)
				assert.Equal(t, adminID, p.RevokedBy)

				assert.ElementsMatch(t,
					[]domain.PATEventType{domain.PATEventCreated, domain.PATEventRevokedCascade},
					patEventTypes(t, st.pkgManager, creds.patIDs[i]))
			}

			list, err := patSvc.ListByUser(t.Context(), target.String())
			require.NoError(t, err)
			assert.Empty(t, list)

			_, err = patSvc.Validate(t.Context(), creds.bystanderSecret)
			require.NoError(t, err, "another user's pat must keep working")

			tok, err := tokenrepo.NewRepository(st.pkgManager).GetByID(t.Context(), creds.tokenID)
			require.NoError(t, err, "service token issued by the user must survive")
			assert.Equal(t, targetEmail, tok.IssuedBy)
			assert.False(t, tok.IsExpired())
		})
	}
}

// TestService_CredentialCascade_Atomic: when PAT revocation fails, the whole
// lifecycle transaction rolls back — the user keeps its state and the
// session revocation that already ran is undone too.
func TestService_CredentialCascade_Atomic(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		act      func(t *testing.T, svc *user.Service, target uuid.UUID) error
		wantErr  string
		wantUser domain.UserStatus
	}{
		{
			name: "deactivate",
			act: func(t *testing.T, svc *user.Service, target uuid.UUID) error {
				t.Helper()

				_, err := svc.Deactivate(t.Context(), adminActor(), target)

				return err
			},
			wantErr:  "revoke personal access tokens: " + assert.AnError.Error(),
			wantUser: domain.UserStatusActive,
		},
		{
			name: "delete",
			act: func(t *testing.T, svc *user.Service, target uuid.UUID) error {
				t.Helper()

				return svc.Delete(t.Context(), adminActor(), target)
			},
			wantErr:  "revoke personal access tokens: " + assert.AnError.Error(),
			wantUser: domain.UserStatusActive,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			stack := bbolttest.OpenStack(t)
			users := userrepo.NewRepository(stack.PkgManager)
			groupRepo := grouprepo.NewRepository(stack.PkgManager)
			sessionRepo := sessionrepo.NewRepository(stack.PkgManager)
			sessionSvc := sessions.New(
				sessionRepo,
				sessionrepo.NewEventRepository(stack.PkgManager),
				sessions.RealClock{},
			)

			target, bystander := uuid.New(), uuid.New()
			createUser(t, users, target, targetEmail)
			createUser(t, users, bystander, bystanderEmail)

			creds := seedCredentials(t, stack.Txm, stack.PkgManager, target, bystander)

			failingPATs := usermock.NewMockpatsService(gomock.NewController(t))
			failingPATs.EXPECT().
				RevokeAllForUser(gomock.Any(), target.String(), adminID, gomock.Any()).
				Return(assert.AnError)

			pdp := authz.NewPDP(stack.Enforcer)
			pap := authz.NewPAP(stack.Enforcer, stack.Txm)
			scope := authz.NewScope(pdp, pap, groupRepo)
			svc := user.New(
				stack.Txm, users, auth.NewUserService(users), groupRepo, sessionSvc, failingPATs, pdp, pap, scope,
			)

			st := realStack{enforcer: stack.Enforcer, txm: stack.Txm}
			seedAdminAll(t, st)

			err := tt.act(t, svc, target)
			require.ErrorIs(t, err, assert.AnError)
			require.ErrorContains(t, err, tt.wantErr)

			u, err := users.GetByID(t.Context(), target)
			require.NoError(t, err, "user must survive the rolled-back transaction")
			assert.Equal(t, tt.wantUser, u.Status)

			sess, err := sessionRepo.Get(t.Context(), creds.sessionID)
			require.NoError(t, err)
			assert.True(t, sess.IsActive(), "session revocation must roll back with the failed pat revocation")

			patSvc := newPATService(stack.PkgManager)
			for _, raw := range creds.patSecrets {
				_, err := patSvc.Validate(t.Context(), raw)
				require.NoError(t, err)
			}
		})
	}
}
