package namespace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// Update changes a namespace's description. Authorization
// (namespace/write on `name`) is enforced at the handler boundary.
func (s *Service) Update(ctx context.Context, name, description string) (*domain.Namespace, error) {
	updated, err := storage.InTx(ctx, s.txm, func(ctx context.Context) (*domain.Namespace, error) {
		existing, err := s.store.Get(ctx, name)
		if err != nil {
			if errors.Is(err, storage.ErrResourceNotFound) {
				return nil, fmt.Errorf("get namespace: %w", domain.ErrNotFound)
			}

			return nil, fmt.Errorf("get namespace: %w", err)
		}

		if existing.Locked {
			return nil, fmt.Errorf("namespace %q: %w", name, domain.ErrNamespaceLocked)
		}

		existing.Description = description
		existing.UpdatedAt = time.Now()

		if err := s.store.Update(ctx, existing); err != nil {
			return nil, fmt.Errorf("update namespace: %w", err)
		}

		return existing, s.populateConfigCount(ctx, existing)
	})
	if err != nil {
		return nil, fmt.Errorf("update namespace tx: %w", err)
	}

	return updated, nil
}
