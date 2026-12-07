package pat_test

import (
	"context"

	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	storage_mock "github.com/sergeyslonimsky/elara/internal/storage/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/pat"
	pat_mock "github.com/sergeyslonimsky/elara/internal/usecase/pat/mocks"
)

var (
	owner = domain.AuthInfo{UserID: "owner", Email: "owner@example.com"}
	admin = domain.AuthInfo{UserID: "admin", Email: "admin@example.com"}
	anon  = domain.AuthInfo{}
)

type mocks struct {
	txm   *storage_mock.MockManager
	pats  *pat_mock.MockpatService
	scope *pat_mock.MockuserScope
}

func newMocks(ctrl *gomock.Controller) mocks {
	return mocks{
		txm:   storage_mock.NewMockManager(ctrl),
		pats:  pat_mock.NewMockpatService(ctrl),
		scope: pat_mock.NewMockuserScope(ctrl),
	}
}

func (m mocks) service() *pat.Service {
	return pat.New(m.txm, m.pats, m.scope)
}

// passTx makes WithTx run its callback inline, times times.
func (m mocks) passTx(times int) {
	m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			return fn(ctx)
		},
	).Times(times)
}
