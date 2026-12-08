package pat_test

import (
	"context"

	"github.com/google/uuid"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	storage_mock "github.com/sergeyslonimsky/elara/internal/storage/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/pat"
	pat_mock "github.com/sergeyslonimsky/elara/internal/usecase/pat/mocks"
)

const (
	ownerID = "00000000-0000-0000-0000-00000000000a"
	adminID = "00000000-0000-0000-0000-00000000000b"
	otherID = "00000000-0000-0000-0000-00000000000c"
)

var (
	ownerUUID = uuid.MustParse(ownerID)

	owner = domain.AuthInfo{UserID: ownerID, Email: "owner@example.com"}
	admin = domain.AuthInfo{UserID: adminID, Email: "admin@example.com"}
	anon  = domain.AuthInfo{}
)

type mocks struct {
	txm   *storage_mock.MockManager
	pats  *pat_mock.MockpatService
	users *pat_mock.MockuserReader
	scope *pat_mock.MockuserScope
}

func newMocks(ctrl *gomock.Controller) mocks {
	return mocks{
		txm:   storage_mock.NewMockManager(ctrl),
		pats:  pat_mock.NewMockpatService(ctrl),
		users: pat_mock.NewMockuserReader(ctrl),
		scope: pat_mock.NewMockuserScope(ctrl),
	}
}

func (m mocks) service() *pat.Service {
	return pat.New(m.txm, m.pats, m.users, m.scope)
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
