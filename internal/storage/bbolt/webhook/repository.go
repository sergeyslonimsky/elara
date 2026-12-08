// Package webhook is the bbolt-backed repository for domain.Webhook.
//
// The repository is intentionally "dumb": it owns no transaction lifetime,
// no defaults, no input preparation. Callers (services) mint IDs, set
// timestamps, normalize fields, and perform any read-modify-write needed
// to preserve fields across updates. The repo just persists what it is given.
//
// Repository errors are storage-level (storage.ErrResourceNotFound,
// storage.ErrResourceAlreadyExists). Callers translate them to domain
// errors at the usecase boundary.
package webhook

import (
	"context"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/collection"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

const bucketName = "webhooks"

type Repository struct {
	webhooks collection.Collection[internal.WebhookMeta, *domain.Webhook]
}

func NewRepository(dbm bbolt.Manager) *Repository {
	return &Repository{
		webhooks: collection.Collection[internal.WebhookMeta, *domain.Webhook]{
			DBM:    dbm,
			Bucket: bucketName,
			Kind:   "webhook",
			ToDomain: func(key []byte, m internal.WebhookMeta) *domain.Webhook {
				return internal.WebhookMetaToDomain(m, string(key))
			},
			ToMeta: internal.WebhookDomainToMeta,
			Ops:    collection.Ops{Get: "get", Create: "put", Update: "put", Delete: "delete", List: "list"},
		},
	}
}

func (r *Repository) Create(ctx context.Context, w *domain.Webhook) error {
	return r.webhooks.Create(ctx, []byte(w.ID), w)
}

func (r *Repository) Get(ctx context.Context, id string) (*domain.Webhook, error) {
	return r.webhooks.Get(ctx, []byte(id))
}

func (r *Repository) Update(ctx context.Context, w *domain.Webhook) error {
	return r.webhooks.Update(ctx, []byte(w.ID), w)
}

func (r *Repository) Delete(ctx context.Context, id string) error {
	return r.webhooks.Delete(ctx, []byte(id))
}

func (r *Repository) List(ctx context.Context) ([]*domain.Webhook, error) {
	return r.webhooks.List(ctx)
}
