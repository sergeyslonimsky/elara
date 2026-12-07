package etcdauth

import (
	"context"
	"fmt"
	"slices"
)

// ListUsers returns every user's email, sorted.
func (s *Service) ListUsers(ctx context.Context) ([]string, error) {
	var names []string

	err := s.txm.WithReadTx(ctx, func(ctx context.Context) error {
		users, err := s.users.ListAll(ctx)
		if err != nil {
			return fmt.Errorf("list users: %w", err)
		}

		names = make([]string, 0, len(users))
		for _, u := range users {
			names = append(names, u.Email)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("etcd auth: %w", err)
	}

	slices.Sort(names)

	return names, nil
}
