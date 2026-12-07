package etcdauth

import (
	"context"
	"fmt"
	"slices"
)

// ListRoles returns every group's name, sorted.
func (s *Service) ListRoles(ctx context.Context) ([]string, error) {
	var names []string

	err := s.txm.WithReadTx(ctx, func(ctx context.Context) error {
		groups, err := s.groups.ListAll(ctx)
		if err != nil {
			return fmt.Errorf("list groups: %w", err)
		}

		names = make([]string, 0, len(groups))
		for _, g := range groups {
			names = append(names, g.Name)
		}

		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("etcd auth: %w", err)
	}

	slices.Sort(names)

	return names, nil
}
