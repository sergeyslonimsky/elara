package etcdauth

import (
	"context"
	"fmt"
	"slices"

	"github.com/sergeyslonimsky/elara/internal/storage"
)

// ListRoles returns every group's name, sorted.
func (s *Service) ListRoles(ctx context.Context) ([]string, error) {
	names, err := storage.InReadTx(ctx, s.txm, func(ctx context.Context) ([]string, error) {
		groups, err := s.groups.ListAll(ctx)
		if err != nil {
			return nil, fmt.Errorf("list groups: %w", err)
		}

		names := make([]string, 0, len(groups))
		for _, g := range groups {
			names = append(names, g.Name)
		}

		return names, nil
	})
	if err != nil {
		return nil, fmt.Errorf("etcd auth: %w", err)
	}

	slices.Sort(names)

	return names, nil
}
