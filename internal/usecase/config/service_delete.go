package config

import (
	"context"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/usecase/txevents"
)

type DeleteInput struct {
	Namespace string
	Path      string
}

func (s *Service) Delete(ctx context.Context, in DeleteInput) error {
	err := s.events.WithTx(ctx, func(ctx context.Context) error {
		revision, err := s.storage.Delete(ctx, in.Path, in.Namespace)
		if err != nil {
			return fmt.Errorf("delete config: %w", mapStorageErr(err, in.Path))
		}

		txevents.Add(ctx, func(ctx context.Context) {
			s.watcher.NotifyDeleted(ctx, in.Path, in.Namespace, revision)
		})

		return nil
	})
	if err != nil {
		return fmt.Errorf("delete config tx: %w", err)
	}

	return nil
}
