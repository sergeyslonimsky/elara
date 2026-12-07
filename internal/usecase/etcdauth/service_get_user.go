package etcdauth

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// UserRoles returns the roles (group names, sorted) of the user named by
// email, compared as at login. An unknown or unparsable name fails with
// domain.ErrNotFound.
func (s *Service) UserRoles(ctx context.Context, name string) ([]string, error) {
	email, err := domain.NormalizeEmail(name)
	if err != nil {
		return nil, fmt.Errorf("etcd auth: user %q: %w", name, domain.ErrNotFound)
	}

	var user *domain.User

	err = s.txm.WithReadTx(ctx, func(ctx context.Context) error {
		user, err = s.users.GetByEmail(ctx, email)

		return err
	})
	if errors.Is(err, storage.ErrResourceNotFound) || errors.Is(err, domain.ErrNotFound) {
		return nil, fmt.Errorf("etcd auth: user %q: %w", name, domain.ErrNotFound)
	}

	if err != nil {
		return nil, fmt.Errorf("etcd auth: get user: %w", err)
	}

	// Memberships live in Casbin, outside the read transaction: a user or group
	// deleted after the lookup above can still show in, or be missing from,
	// the answer. The window is harmless for a read-only view, so it is left
	// open.
	roles, err := s.access.UserGroupNames(user.ID.String())
	if err != nil {
		return nil, fmt.Errorf("etcd auth: user groups: %w", err)
	}

	slices.Sort(roles)

	return roles, nil
}
