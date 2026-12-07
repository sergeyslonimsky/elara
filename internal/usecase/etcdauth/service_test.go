package etcdauth_test

import (
	"context"
	"testing"

	"go.uber.org/mock/gomock"

	storage_mock "github.com/sergeyslonimsky/elara/internal/storage/mocks"
	"github.com/sergeyslonimsky/elara/internal/usecase/etcdauth"
	etcdauth_mock "github.com/sergeyslonimsky/elara/internal/usecase/etcdauth/mocks"
)

type mocks struct {
	txm    *storage_mock.MockManager
	users  *etcdauth_mock.MockuserReader
	groups *etcdauth_mock.MockgroupReader
	access *etcdauth_mock.MockaccessModel
}

func setupService(t *testing.T) (*etcdauth.Service, mocks) {
	t.Helper()

	ctrl := gomock.NewController(t)
	m := mocks{
		txm:    storage_mock.NewMockManager(ctrl),
		users:  etcdauth_mock.NewMockuserReader(ctrl),
		groups: etcdauth_mock.NewMockgroupReader(ctrl),
		access: etcdauth_mock.NewMockaccessModel(ctrl),
	}

	return etcdauth.New(m.txm, m.users, m.groups, m.access), m
}

// readTxKey marks the context the read transaction hands its callback, so a
// repo read made outside that transaction does not match its expectation.
type readTxKey struct{}

// inReadTx makes the transaction manager run the callback with a context that
// only the read transaction carries, and returns that context.
func inReadTx(ctx context.Context, m mocks) context.Context {
	txCtx := context.WithValue(ctx, readTxKey{}, true)

	m.txm.EXPECT().WithReadTx(ctx, gomock.Any()).DoAndReturn(
		func(_ context.Context, fn func(context.Context) error) error {
			return fn(txCtx)
		},
	)

	return txCtx
}
