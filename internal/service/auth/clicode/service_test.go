package clicode_test

import (
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/auth/clicode"
)

const (
	testChallenge = "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	testRedirect  = "http://127.0.0.1:53682/callback"
)

// clock is a manually advanced time source, safe for concurrent reads.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func newClock(t *testing.T) *clock {
	t.Helper()

	return &clock{now: time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)}
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()

	c.now = c.now.Add(d)
}

func issueInput(userID uuid.UUID) clicode.IssueInput {
	return clicode.IssueInput{UserID: userID, Challenge: testChallenge, RedirectURI: testRedirect}
}

func TestStore_IssueTake(t *testing.T) {
	t.Parallel()

	userID := uuid.New()

	tests := []struct {
		name string
		// act issues and takes codes against store, returning the final Take.
		act     func(t *testing.T, store *clicode.Store, clk *clock) (clicode.Grant, error)
		errIs   error
		wantErr string
		want    func(clk *clock) clicode.Grant
	}{
		{
			name: "issued code returns its grant",
			act: func(t *testing.T, store *clicode.Store, _ *clock) (clicode.Grant, error) {
				t.Helper()

				code, err := store.Issue(issueInput(userID))
				require.NoError(t, err)
				assert.Len(t, code, 43, "32 random bytes, unpadded base64url")

				return store.Take(code)
			},
			want: func(clk *clock) clicode.Grant {
				return clicode.Grant{
					UserID:      userID,
					Challenge:   testChallenge,
					RedirectURI: testRedirect,
					ExpiresAt:   clk.Now().Add(clicode.CodeTTL),
				}
			},
		},
		{
			name: "code is single use",
			act: func(t *testing.T, store *clicode.Store, _ *clock) (clicode.Grant, error) {
				t.Helper()

				code, err := store.Issue(issueInput(userID))
				require.NoError(t, err)

				_, err = store.Take(code)
				require.NoError(t, err)

				return store.Take(code)
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "take cli code: invalid credential",
		},
		{
			name: "unknown code",
			act: func(t *testing.T, store *clicode.Store, _ *clock) (clicode.Grant, error) {
				t.Helper()

				_, err := store.Issue(issueInput(userID))
				require.NoError(t, err)

				return store.Take("no-such-code")
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "take cli code: invalid credential",
		},
		{
			name: "code just before ttl is still valid",
			act: func(t *testing.T, store *clicode.Store, clk *clock) (clicode.Grant, error) {
				t.Helper()

				code, err := store.Issue(issueInput(userID))
				require.NoError(t, err)

				clk.Advance(clicode.CodeTTL - time.Nanosecond)

				return store.Take(code)
			},
			want: func(clk *clock) clicode.Grant {
				return clicode.Grant{
					UserID:      userID,
					Challenge:   testChallenge,
					RedirectURI: testRedirect,
					ExpiresAt:   clk.Now().Add(time.Nanosecond),
				}
			},
		},
		{
			name: "code at exactly ttl is expired",
			act: func(t *testing.T, store *clicode.Store, clk *clock) (clicode.Grant, error) {
				t.Helper()

				code, err := store.Issue(issueInput(userID))
				require.NoError(t, err)

				clk.Advance(clicode.CodeTTL)

				return store.Take(code)
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "take cli code: invalid credential",
		},
		{
			name: "expired code stays spent",
			act: func(t *testing.T, store *clicode.Store, clk *clock) (clicode.Grant, error) {
				t.Helper()

				code, err := store.Issue(issueInput(userID))
				require.NoError(t, err)

				clk.Advance(clicode.CodeTTL)

				_, err = store.Take(code)
				require.ErrorIs(t, err, domain.ErrInvalidCredential)

				clk.Advance(-clicode.CodeTTL)

				return store.Take(code)
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "take cli code: invalid credential",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			clk := newClock(t)
			store := clicode.New(clk.Now)

			got, err := tt.act(t, store, clk)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.EqualError(t, err, tt.wantErr)
				assert.Equal(t, clicode.Grant{}, got)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want(clk), got)
		})
	}
}

func TestStore_Issue(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
		// act fills the store and returns the outcome of the Issue under test.
		act     func(t *testing.T, store *clicode.Store, clk *clock) (string, error)
		errIs   error
		wantErr string
	}{
		{
			name: "user at the per-user cap is refused",
			act: func(t *testing.T, store *clicode.Store, _ *clock) (string, error) {
				t.Helper()

				userID := uuid.New()
				for range clicode.MaxPendingPerUser {
					_, err := store.Issue(issueInput(userID))
					require.NoError(t, err)
				}

				return store.Issue(issueInput(userID))
			},
			errIs:   domain.ErrTooManyRequests,
			wantErr: "issue cli code: pending codes for user: too many requests",
		},
		{
			name: "another user can issue while one is at the cap",
			act: func(t *testing.T, store *clicode.Store, _ *clock) (string, error) {
				t.Helper()

				full := uuid.New()
				for range clicode.MaxPendingPerUser {
					_, err := store.Issue(issueInput(full))
					require.NoError(t, err)
				}

				return store.Issue(issueInput(uuid.New()))
			},
		},
		{
			name: "taking a code frees the user's slot",
			act: func(t *testing.T, store *clicode.Store, _ *clock) (string, error) {
				t.Helper()

				userID := uuid.New()
				codes := make([]string, 0, clicode.MaxPendingPerUser)

				for range clicode.MaxPendingPerUser {
					code, err := store.Issue(issueInput(userID))
					require.NoError(t, err)

					codes = append(codes, code)
				}

				_, err := store.Take(codes[0])
				require.NoError(t, err)

				return store.Issue(issueInput(userID))
			},
		},
		{
			name: "full store is refused for a fresh user",
			act: func(t *testing.T, store *clicode.Store, _ *clock) (string, error) {
				t.Helper()

				fillStore(t, store)

				return store.Issue(issueInput(uuid.New()))
			},
			errIs:   domain.ErrTooManyRequests,
			wantErr: "issue cli code: pending codes: too many requests",
		},
		{
			name: "expired codes are purged so the per-user cap frees up",
			act: func(t *testing.T, store *clicode.Store, clk *clock) (string, error) {
				t.Helper()

				userID := uuid.New()
				for range clicode.MaxPendingPerUser {
					_, err := store.Issue(issueInput(userID))
					require.NoError(t, err)
				}

				_, err := store.Issue(issueInput(userID))
				require.ErrorIs(t, err, domain.ErrTooManyRequests)

				clk.Advance(clicode.CodeTTL)

				return store.Issue(issueInput(userID))
			},
		},
		{
			name: "expired codes are purged so the global cap frees up",
			act: func(t *testing.T, store *clicode.Store, clk *clock) (string, error) {
				t.Helper()

				fillStore(t, store)

				_, err := store.Issue(issueInput(uuid.New()))
				require.ErrorIs(t, err, domain.ErrTooManyRequests)

				clk.Advance(clicode.CodeTTL)

				return store.Issue(issueInput(uuid.New()))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			clk := newClock(t)
			store := clicode.New(clk.Now)

			code, err := tt.act(t, store, clk)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.EqualError(t, err, tt.wantErr)
				assert.Empty(t, code)

				return
			}

			require.NoError(t, err)
			assert.NotEmpty(t, code)
		})
	}
}

func TestStore_Concurrent(t *testing.T) {
	t.Parallel()

	clk := newClock(t)
	store := clicode.New(clk.Now)

	const workers = 32

	var (
		wg       sync.WaitGroup
		mu       sync.Mutex
		taken    int
		replayed []error
		failures []error
	)

	for range workers {
		wg.Go(func() {
			userID := uuid.New()

			for range clicode.MaxPendingPerUser {
				code, issueErr := store.Issue(issueInput(userID))

				var (
					grant   clicode.Grant
					takeErr error
				)

				if issueErr == nil {
					grant, takeErr = store.Take(code)
				}

				_, replayErr := store.Take(code)

				mu.Lock()

				switch {
				case issueErr != nil:
					failures = append(failures, issueErr)
				case takeErr != nil:
					failures = append(failures, takeErr)
				case grant.UserID != userID:
					failures = append(failures, errors.New("grant of another user"))
				default:
					taken++
				}

				replayed = append(replayed, replayErr)
				mu.Unlock()
			}
		})
	}

	wg.Wait()

	assert.Empty(t, failures)
	assert.Equal(t, workers*clicode.MaxPendingPerUser, taken)

	for _, err := range replayed {
		require.ErrorIs(t, err, domain.ErrInvalidCredential)
	}
}

// fillStore issues MaxPending codes spread over users below the per-user cap.
func fillStore(t *testing.T, store *clicode.Store) {
	t.Helper()

	for i := 0; i < clicode.MaxPending; {
		userID := uuid.New()

		for j := 0; j < clicode.MaxPendingPerUser && i < clicode.MaxPending; j++ {
			_, err := store.Issue(issueInput(userID))
			require.NoError(t, err)

			i++
		}
	}
}
