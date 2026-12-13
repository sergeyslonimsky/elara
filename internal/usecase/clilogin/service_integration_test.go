package clilogin_test

import (
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/clicode"
	"github.com/sergeyslonimsky/elara/internal/service/auth/sessions"
	sessionrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/session"
	userrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/user"
	"github.com/sergeyslonimsky/elara/internal/usecase/clilogin"
	"github.com/sergeyslonimsky/elara/internal/usecase/session"
	"github.com/sergeyslonimsky/elara/test/bbolttest"
)

// integrationEnv is the CLI login over the real code store, the real
// sessions service and the real bbolt repositories.
type integrationEnv struct {
	svc      *clilogin.Service
	sessions *sessions.Service
	mine     *session.Service
	users    *userrepo.Repository
}

func newIntegrationEnv(t *testing.T) integrationEnv {
	t.Helper()

	stack := bbolttest.OpenStack(t)
	users := userrepo.NewRepository(stack.PkgManager)
	sessionSvc := sessions.New(
		sessionrepo.NewRepository(stack.PkgManager),
		sessionrepo.NewEventRepository(stack.PkgManager),
		sessions.RealClock{},
	)

	return integrationEnv{
		svc:      clilogin.New(stack.Txm, clicode.New(time.Now), users, sessionSvc),
		sessions: sessionSvc,
		// ListMine reads only the caller's own sessions: no scope or pdp.
		mine:  session.New(stack.Txm, sessionSvc, nil, nil),
		users: users,
	}
}

func (e integrationEnv) createUser(t *testing.T, status domain.UserStatus) *domain.User {
	t.Helper()

	id := uuid.New()
	user := &domain.User{ID: id, Email: id.String() + "@example.com", Status: status}
	require.NoError(t, e.users.Create(t.Context(), user))

	return user
}

func TestService_Integration_LoginOpensCLISession(t *testing.T) {
	t.Parallel()

	env := newIntegrationEnv(t)
	user := env.createUser(t, domain.UserStatusActive)

	code, err := env.svc.Authorize(t.Context(), clilogin.AuthorizeInput{
		UserID:      user.ID,
		Challenge:   testChallenge,
		RedirectURI: testRedirect,
	})
	require.NoError(t, err)

	gotUser, sess, err := env.svc.Exchange(t.Context(), clilogin.ExchangeInput{
		Code:        code,
		Verifier:    testVerifier,
		RedirectURI: testRedirect,
		IP:          "10.0.0.7",
		UserAgent:   "elara-cli/1.0",
	})
	require.NoError(t, err)
	assert.Equal(t, user.ID, gotUser.ID)
	assert.Equal(t, domain.ClientTypeCLI, sess.ClientType)

	validated, err := env.sessions.Validate(t.Context(), sess.ID)
	require.NoError(t, err)
	assert.Equal(t, user.ID.String(), validated.UserID)
	assert.Equal(t, domain.ClientTypeCLI, validated.ClientType)
	assert.Equal(t, "10.0.0.7", validated.IP)
	assert.Equal(t, "elara-cli/1.0", validated.UserAgent)

	listed, err := env.mine.ListMine(t.Context(), domain.AuthInfo{UserID: user.ID.String()})
	require.NoError(t, err)
	require.Len(t, listed, 1)
	assert.Equal(t, sess.ID, listed[0].ID)
	assert.Equal(t, domain.ClientTypeCLI, listed[0].ClientType)

	// The code is spent: replaying it opens nothing.
	_, _, err = env.svc.Exchange(t.Context(), clilogin.ExchangeInput{
		Code:        code,
		Verifier:    testVerifier,
		RedirectURI: testRedirect,
	})
	require.ErrorIs(t, err, domain.ErrInvalidCredential)
}

func TestService_Integration_ExchangeRefused(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		status   domain.UserStatus
		verifier string
		// missingUser approves the login for a user the repository never had.
		missingUser bool
		errIs       error
	}{
		{
			name:        "user not in the repository",
			verifier:    testVerifier,
			missingUser: true,
			errIs:       domain.ErrInvalidCredential,
		},
		{
			name:     "deactivated user",
			status:   domain.UserStatusDeactivated,
			verifier: testVerifier,
			errIs:    domain.ErrUserDeactivated,
		},
		{
			name:     "wrong verifier",
			status:   domain.UserStatusActive,
			verifier: testVerifier[:42] + "x",
			errIs:    domain.ErrInvalidCredential,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			env := newIntegrationEnv(t)

			userID := uuid.New()
			if !tt.missingUser {
				userID = env.createUser(t, tt.status).ID
			}

			code, err := env.svc.Authorize(t.Context(), clilogin.AuthorizeInput{
				UserID:      userID,
				Challenge:   testChallenge,
				RedirectURI: testRedirect,
			})
			require.NoError(t, err)

			_, _, err = env.svc.Exchange(t.Context(), clilogin.ExchangeInput{
				Code:        code,
				Verifier:    tt.verifier,
				RedirectURI: testRedirect,
			})
			require.ErrorIs(t, err, tt.errIs)

			listed, err := env.mine.ListMine(t.Context(), domain.AuthInfo{UserID: userID.String()})
			require.NoError(t, err)
			assert.Empty(t, listed)
		})
	}
}
