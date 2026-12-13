package session_test

import (
	"context"

	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	storage_mock "github.com/sergeyslonimsky/elara/internal/storage/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/session"
	session_mock "github.com/sergeyslonimsky/elara/internal/usecase/session/mocks"
)

const (
	ownerID = "00000000-0000-0000-0000-00000000000a"
	adminID = "00000000-0000-0000-0000-00000000000b"
)

var (
	owner = domain.AuthInfo{UserID: ownerID, Email: "owner@example.com"}
	admin = domain.AuthInfo{UserID: adminID, Email: "admin@example.com"}
	anon  = domain.AuthInfo{}
)

type mocks struct {
	txm      *storage_mock.MockManager
	sessions *session_mock.MocksessionService
	scope    *session_mock.MockuserScope
	pdp      *session_mock.Mockpdp
}

func newMocks(ctrl *gomock.Controller) mocks {
	return mocks{
		txm:      storage_mock.NewMockManager(ctrl),
		sessions: session_mock.NewMocksessionService(ctrl),
		scope:    session_mock.NewMockuserScope(ctrl),
		pdp:      session_mock.NewMockpdp(ctrl),
	}
}

func (m mocks) service() *session.Service {
	return session.New(m.txm, m.sessions, m.scope, m.pdp)
}

// passTx makes WithTx run its callback inline, times times.
func (m mocks) passTx(times int) {
	m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			return fn(ctx)
		},
	).Times(times)
}

// passReadTx makes WithReadTx run its callback inline, times times.
func (m mocks) passReadTx(times int) {
	m.txm.EXPECT().WithReadTx(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			return fn(ctx)
		},
	).Times(times)
}
