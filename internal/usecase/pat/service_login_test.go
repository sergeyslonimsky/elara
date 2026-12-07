package pat_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
)

func TestService_Login(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		userName string
		mockFunc func(m mocks)
		errIs    error
		// notErrIs is an error the result must not wrap.
		notErrIs error
		wantErr  string
	}{
		{
			name:     "owner email in another case and padded logs in and records the use",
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
		},
		{
			name:     "failure to record the use does not fail the login",
			userName: "alice@example.com",
			mockFunc: func(m mocks) {
				pat := activePAT()
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(pat, nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
				m.pats.EXPECT().UseDue(pat).Return(true)
				m.runWriteTx()
				m.pats.EXPECT().MarkUsed(inTx(writeTx), "p1", patIP).Return(errors.New("db down"))
			},
		},
		{
			name:     "another user's email is invalid credential and records no use",
			userName: "bob@example.com",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "login: pat p1: user name is not the owner's email",
		},
		{
			name:     "unparsable user name is invalid credential",
			userName: "not an email",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(activeOwner(), nil)
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "login: pat p1: user name is not the owner's email",
		},
		{
			name:     "deactivated owner is invalid credential even with the right email",
			userName: "alice@example.com",
			mockFunc: func(m mocks) {
				owner := activeOwner()
				owner.Status = domain.UserStatusDeactivated
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(owner, nil)
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "login: authenticate pat: pat p1: owner is deactivated",
		},
		{
			name:     "invalid secret is invalid credential and the name is never compared",
			userName: "bob@example.com",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().
					Validate(inTx(readTx), patSecret).
					Return(nil, fmt.Errorf("pats: unknown secret: %w", domain.ErrInvalidCredential))
			},
			errIs:   domain.ErrInvalidCredential,
			wantErr: "login: authenticate pat: pats: unknown secret",
		},
		{
			name:     "owner lookup infrastructure failure is not a credential failure",
			userName: "alice@example.com",
			mockFunc: func(m mocks) {
				m.runReadTx()
				m.pats.EXPECT().Validate(inTx(readTx), patSecret).Return(activePAT(), nil)
				m.users.EXPECT().GetByID(inTx(readTx), ownerUUID).Return(nil, errors.New("db down"))
			},
			notErrIs: domain.ErrInvalidCredential,
			wantErr:  "login: authenticate pat: pat p1: get owner: db down",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			m := newMocks(gomock.NewController(t))
			tt.mockFunc(m)

			err := m.service().Login(t.Context(), tt.userName, patSecret, patIP)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)
				require.NotErrorIs(t, err, tt.notErrIs)

				return
			}
			require.NoError(t, err)
		})
	}
}
