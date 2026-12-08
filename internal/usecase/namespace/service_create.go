package namespace

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
)

// Create persists a new namespace. Authorization is enforced at the handler
// boundary (namespace/create on DomainAll).
func (s *Service) Create(ctx context.Context, ns *domain.Namespace) (*domain.Namespace, error) {
	if err := ns.Validate(); err != nil {
		return nil, fmt.Errorf("validate namespace: %w", err)
	}

	now := time.Now()
	ns.CreatedAt = now
	ns.UpdatedAt = now

	created, err := storage.InTx(ctx, s.txm, func(ctx context.Context) (*domain.Namespace, error) {
		if err := s.store.Create(ctx, ns); err != nil {
			if errors.Is(err, storage.ErrResourceAlreadyExists) {
				return nil, fmt.Errorf("create namespace: %w", domain.ErrAlreadyExists)
			}

			return nil, fmt.Errorf("create namespace: %w", err)
		}

		u, err := s.store.Get(ctx, ns.Name)
		if err != nil {
			return nil, fmt.Errorf("get created namespace: %w", err)
		}

		return u, nil
	})
	if err != nil {
		return nil, fmt.Errorf("create namespace tx: %w", err)
	}

	return created, nil
}
