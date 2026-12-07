package pat_test

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

const (
	patSecret = "elp_secret"
	patIP     = "10.0.0.7"
)

// txKind marks the context a transaction callback runs with, so that an
// expectation can require a call to happen inside that transaction.
type txKind struct{}

const (
	readTx  = "read"
	writeTx = "write"
)

// runReadTx makes WithReadTx run its callback inline, once, with a context
// marked as inside a read transaction.
func (m mocks) runReadTx() {
	m.txm.EXPECT().WithReadTx(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			return fn(context.WithValue(ctx, txKind{}, readTx))
		},
	)
}

// runWriteTx makes WithTx run its callback inline, once, with a context
// marked as inside a write transaction, and answers with the callback's error.
func (m mocks) runWriteTx() {
	m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			return fn(context.WithValue(ctx, txKind{}, writeTx))
		},
	)
}

// inTx matches a context inside the transaction of kind.
func inTx(kind string) gomock.Matcher {
	return gomock.Cond(func(ctx context.Context) bool {
		return ctx.Value(txKind{}) == kind
	})
}

func activePAT() *domain.PAT {
	return &domain.PAT{
		ID:     "p1",
		UserID: ownerID,
		Scope:  domain.PATScope{ReadOnly: true, Namespaces: []string{"ns"}},
	}
}

func activeOwner() *domain.User {
	return &domain.User{ID: ownerUUID, Email: "alice@example.com", Status: domain.UserStatusActive}
}

func wantPrincipal() *domain.Principal {
	return &domain.Principal{
		Kind: domain.PrincipalPAT,
		PAT: &domain.PATGrant{
			PATID:      "p1",
			OwnerID:    ownerID,
			OwnerEmail: "alice@example.com",
			Scope:      domain.PATScope{ReadOnly: true, Namespaces: []string{"ns"}},
		},
	}
}

func TestService_Authenticate(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		mockFunc func(m mocks)
		errIs    error
		// notErrIs is an error the result must not wrap.
		notErrIs error
		wantErr  string
		want     *domain.Principal
	}{
		{
			name: "valid pat with active owner records the due use in a write tx",
			mockFunc: func(m mocks) {
				pat := activePAT()
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(pat, nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
				m.pats.EXPECT().UseDue(pat).Return(true)
				m.runWriteTx()
				m.pats.EXPECT().MarkUsed(inTx(writeTx), "p1", patIP).Return(nil)
			},
			want: wantPrincipal(),
		},
		{
			name: "use not due opens no write tx and records nothing",
			mockFunc: func(m mocks) {
				pat := activePAT()
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(pat, nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
				m.pats.EXPECT().UseDue(pat).Return(false)
			},
			want: wantPrincipal(),
		},
		{
			name: "failure to record the use does not fail authentication",
			mockFunc: func(m mocks) {
				pat := activePAT()
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(pat, nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
				m.pats.EXPECT().UseDue(pat).Return(true)
				m.runWriteTx()
				m.pats.EXPECT().MarkUsed(inTx(writeTx), "p1", patIP).Return(errors.New("db down"))
			},
			want: wantPrincipal(),
		},
		{
			name: "invalid secret propagates as invalid token",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().
					Validate(inTx(readTx), patSecret).
					Return(nil, fmt.Errorf("pats: pat p1 revoked: %w", domain.ErrInvalidToken))
			},
			errIs:   domain.ErrInvalidToken,
			wantErr: "authenticate pat: pats: pat p1 revoked",
		},
		{
			name: "owner not found is invalid token",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(nil, storage.ErrResourceNotFound)
			},
			errIs:   domain.ErrInvalidToken,
			wantErr: "authenticate pat: pat p1: owner not found",
		},
		{
			name: "owner not found as a domain error is invalid token",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(nil, domain.NewNotFoundError("user", ownerID))
			},
			errIs:   domain.ErrInvalidToken,
			wantErr: "authenticate pat: pat p1: owner not found",
		},
		{
			name: "deactivated owner is invalid token",
			mockFunc: func(m mocks) {
				owner := activeOwner()
				owner.Status = domain.UserStatusDeactivated
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(owner, nil)
			},
			errIs:   domain.ErrInvalidToken,
			wantErr: "authenticate pat: pat p1: owner is deactivated",
		},
		{
			name: "unparsable owner id is invalid token without a lookup",
			mockFunc: func(m mocks) {
				pat := activePAT()
				pat.UserID = "not-a-uuid"
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(pat, nil)
			},
			errIs:   domain.ErrInvalidToken,
			wantErr: `authenticate pat: pat p1: owner id "not-a-uuid"`,
		},
		{
			name: "owner lookup infrastructure failure is not a credential failure",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(nil, errors.New("db down"))
			},
			notErrIs: domain.ErrInvalidToken,
			wantErr:  "authenticate pat: pat p1: get owner: db down",
		},
		{
			name: "validate infrastructure failure is not a credential failure",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(nil, errors.New("db down"))
			},
			notErrIs: domain.ErrInvalidToken,
			wantErr:  "authenticate pat: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, err := m.service().Authenticate(t.Context(), patSecret, patIP)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, got)

				return
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.NotErrorIs(t, err, tt.notErrIs)
				assert.Nil(t, got)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}

func TestService_Login(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		userName string
		mockFunc func(m mocks)
		errIs    error
		wantErr  string
		want     *domain.Principal
	}{
		{
			name:     "owner email in another case and padded logs in",
			userName: " Alice@Example.com",
			mockFunc: func(m mocks) {
				pat := activePAT()
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(pat, nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
				m.pats.EXPECT().UseDue(pat).Return(true)
				m.runWriteTx()
				m.pats.EXPECT().MarkUsed(inTx(writeTx), "p1", patIP).Return(nil)
			},
			want: wantPrincipal(),
		},
		{
			name:     "exact owner email with use not due logs in without a write",
			userName: "alice@example.com",
			mockFunc: func(m mocks) {
				pat := activePAT()
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(pat, nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
				m.pats.EXPECT().UseDue(pat).Return(false)
			},
			want: wantPrincipal(),
		},
		{
			name:     "another user's email is invalid token and records no use",
			userName: "bob@example.com",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
			},
			errIs:   domain.ErrInvalidToken,
			wantErr: "pat login p1: user name is not the owner's email",
		},
		{
			name:     "unparsable user name is invalid token",
			userName: "not an email",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
			},
			errIs:   domain.ErrInvalidToken,
			wantErr: "pat login p1: user name is not the owner's email",
		},
		{
			name:     "deactivated owner is invalid token even with the right email",
			userName: "alice@example.com",
			mockFunc: func(m mocks) {
				owner := activeOwner()
				owner.Status = domain.UserStatusDeactivated
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(owner, nil)
			},
			errIs:   domain.ErrInvalidToken,
			wantErr: "authenticate pat: pat p1: owner is deactivated",
		},
		{
			name:     "invalid secret is invalid token",
			userName: "alice@example.com",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().
					Validate(inTx(readTx), patSecret).
					Return(nil, fmt.Errorf("pats: unknown secret: %w", domain.ErrInvalidToken))
			},
			errIs:   domain.ErrInvalidToken,
			wantErr: "authenticate pat: pats: unknown secret",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			got, err := m.service().Login(t.Context(), tt.userName, patSecret, patIP)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)
				assert.Nil(t, got)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, got)
		})
	}
}
