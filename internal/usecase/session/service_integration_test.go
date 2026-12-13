package session_test

import (
	"context"
	"slices"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	sessionrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/session"
	"github.com/sergeyslonimsky/elara/internal/usecase/session"
	session_mock "github.com/sergeyslonimsky/elara/internal/usecase/session/mocks"
	"github.com/sergeyslonimsky/elara/test/bbolttest"
)

// realEnv is the session usecase over the real sessions service and the real
// bbolt repositories. Authorization (scope, pdp) is mocked: the integration
// under test is revocation landing in storage, not the RBAC rules.
type realEnv struct {
	svc      *session.Service
	sessions *sessions.Service
	repo     *sessionrepo.Repository
	events   *sessionrepo.EventRepository
	scope    *session_mock.MockuserScope
}

func newRealEnv(t *testing.T) realEnv {
	t.Helper()

	stack := bbolttest.OpenStack(t)
	repo := sessionrepo.NewRepository(stack.PkgManager)
	events := sessionrepo.NewEventRepository(stack.PkgManager)
	sessionSvc := sessions.New(repo, events, sessions.RealClock{})

	ctrl := gomock.NewController(t)
	scope := session_mock.NewMockuserScope(ctrl)

	return realEnv{
		svc:      session.New(stack.Txm, sessionSvc, scope, session_mock.NewMockpdp(ctrl)),
		sessions: sessionSvc,
		repo:     repo,
		events:   events,
		scope:    scope,
	}
}

// createSessions opens n web sessions for userID and returns their IDs.
func (e realEnv) createSessions(t *testing.T, userID string, n int) []string {
	t.Helper()

	ids := make([]string, 0, n)

	for range n {
		sess, err := e.sessions.Create(t.Context(), sessions.CreateParams{
			UserID:     userID,
			ClientType: string(domain.ClientTypeWeb),
			IP:         "127.0.0.1",
			UserAgent:  "test-agent",
		})
		require.NoError(t, err)

		ids = append(ids, sess.ID)
	}

	return ids
}

func TestService_Integration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// act runs the usecase against sessions created for the owner and
		// returns which of them must end up revoked.
		act         func(t *testing.T, ctx context.Context, env realEnv, ids []string) (revoked []string)
		created     int
		wantEvent   domain.SessionEventType
		wantReason  string
		wantActorID string
	}{
		{
			name:    "revoke mine by handle",
			created: 2,
			act: func(t *testing.T, ctx context.Context, env realEnv, ids []string) []string {
				t.Helper()

				require.NoError(t, env.svc.RevokeMine(ctx, owner, domain.SessionHandle(ids[0])))

				return ids[:1]
			},
			wantEvent:   domain.SessionEventRevokedByUser,
			wantReason:  "revoked by owner",
			wantActorID: ownerID,
		},
		{
			name:    "authorized admin terminates with a reason",
			created: 2,
			act: func(t *testing.T, ctx context.Context, env realEnv, ids []string) []string {
				t.Helper()

				env.scope.EXPECT().RequireManageUser(gomock.Any(), adminID, ownerID).Return(nil)

				require.NoError(t, env.svc.Terminate(ctx, admin, session.TerminateInput{
					UserID: ownerID,
					Handle: domain.SessionHandle(ids[1]),
					Reason: "suspicious login",
				}))

				return ids[1:]
			},
			wantEvent:   domain.SessionEventRevokedByAdmin,
			wantReason:  "suspicious login",
			wantActorID: adminID,
		},
		{
			name:    "revoke my others keeps the current session",
			created: 3,
			act: func(t *testing.T, ctx context.Context, env realEnv, ids []string) []string {
				t.Helper()

				count, err := env.svc.RevokeMyOthers(ctx, owner, ids[1])
				require.NoError(t, err)
				assert.Equal(t, 2, count)

				return []string{ids[0], ids[2]}
			},
			wantEvent:   domain.SessionEventRevokedByUser,
			wantReason:  "other sessions revoked by owner",
			wantActorID: ownerID,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := newRealEnv(t)
			ctx := t.Context()

			ids := env.createSessions(t, ownerID, tt.created)
			revoked := tt.act(t, ctx, env, ids)

			for _, id := range ids {
				_, err := env.sessions.Validate(ctx, id)

				if !slices.Contains(revoked, id) {
					require.NoError(t, err, "untouched session must stay valid")

					continue
				}

				require.ErrorIs(t, err, domain.ErrSessionRevoked)

				evs, err := env.events.ListBySession(ctx, id)
				require.NoError(t, err)
				require.NotEmpty(t, evs)

				last := evs[len(evs)-1]
				assert.Equal(t, tt.wantEvent, last.Type)
				assert.Equal(t, tt.wantReason, last.Reason)

				sess, err := env.repo.Get(ctx, id)
				require.NoError(t, err)
				assert.Equal(t, tt.wantActorID, sess.RevokedBy)
			}

			// The audit log read through the usecase shows the same event first.
			page, err := env.svc.ListEvents(ctx, owner, session.ListEventsInput{UserID: ownerID, Type: tt.wantEvent})
			require.NoError(t, err)
			assert.Equal(t, len(revoked), page.Total)
			require.NotEmpty(t, page.Items)
			assert.Equal(t, tt.wantReason, page.Items[0].Reason)
		})
	}
}
