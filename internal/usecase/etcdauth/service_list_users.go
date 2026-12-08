package etcdauth

import (
	"context"
	"fmt"
	"slices"

	"github.com/sergeyslonimsky/elara/internal/storage"
)

// ListUsers returns every user's email, sorted.
func (s *Service) ListUsers(ctx context.Context) ([]string, error) {
	names, err := storage.InReadTx(ctx, s.txm, func(ctx context.Context) ([]string, error) {
		users, err := s.users.ListAll(ctx)
		if err != nil {
			return nil, fmt.Errorf("list users: %w", err)
		}

		names := make([]string, 0, len(users))
		for _, u := range users {
			names = append(names, u.Email)
		}

		return names, nil
	})
	if err != nil {
		return nil, fmt.Errorf("etcd auth: %w", err)
	}

	slices.Sort(names)

	return names, nil
}
