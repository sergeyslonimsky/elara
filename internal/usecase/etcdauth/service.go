// Package etcdauth is the usecase behind etcd's read-only Auth RPCs: it
// describes Elara's users, groups and namespace permissions in etcd's terms.
//
//   - An etcd user is an Elara user, named by email — the name etcdctl --user
//     takes for a personal access token. Service tokens are not users.
//   - An etcd role is an Elara group; a user's roles are their groups.
//   - A role's permissions are the group's namespace permissions: read on a
//     namespace is READ on its key prefix "/<ns>/", write is READWRITE, and a
//     permission on every namespace ("*") covers the whole key space.
//
// Authorization is not done here. The etcd port's Authorizer decides who may
// ask (see patscope's superadmin rule) before any of these methods runs, so
// there is no session actor to check.
package etcdauth

//go:generate mockgen -destination=mocks/service_mock.go -package=etcdauth_mock -source=service.go

import (
	"context"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

type (
	userReader interface {
		ListAll(ctx context.Context) ([]*domain.User, error)
		// GetByEmail takes a normalized email.
		GetByEmail(ctx context.Context, email string) (*domain.User, error)
	}

	groupReader interface {
		ListAll(ctx context.Context) ([]*domain.Group, error)
		Get(ctx context.Context, name string) (*domain.Group, error)
	}

	// accessModel reads group membership and group permissions from the
	// policy store.
	accessModel interface {
		UserGroupNames(userID string) ([]string, error)
		GroupPermissions(name string) []domain.Permission
	}
)

type Service struct {
	txm    storage.Manager
	users  userReader
	groups groupReader
	access accessModel
}

func New(txm storage.Manager, users userReader, groups groupReader, access accessModel) *Service {
	return &Service{txm: txm, users: users, groups: groups, access: access}
}
