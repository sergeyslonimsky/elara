// Package schema is the bbolt-backed repository for
// domain.SchemaAttachment.
package schema

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/collection"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

const bucketName = "schemas"

type Repository struct {
	dbm     bbolt.Manager
	schemas collection.Collection[internal.SchemaMeta, *domain.SchemaAttachment]
}

func NewRepository(dbm bbolt.Manager) *Repository {
	return &Repository{
		dbm: dbm,
		schemas: collection.Collection[internal.SchemaMeta, *domain.SchemaAttachment]{
			DBM:    dbm,
			Bucket: bucketName,
			Kind:   "schema",
			Label: func(key []byte) string {
				_, pathPattern := parseSchemaKey(key)

				return pathPattern
			},
			ToDomain: func(key []byte, m internal.SchemaMeta) *domain.SchemaAttachment {
				namespace, pathPattern := parseSchemaKey(key)

				return internal.SchemaMetaToDomain(m, namespace, pathPattern)
			},
			ToMeta: internal.DomainToSchemaMeta,
			Ops:    collection.Ops{Delete: "detach schema"},
		},
	}
}

// Attach upserts a schema attachment. On update CreatedAt is preserved from
// the existing record; on insert it defaults to time.Now() when unset.
func (r *Repository) Attach(ctx context.Context, s *domain.SchemaAttachment) error {
	err := r.dbm.WithTx(ctx, func(ctx context.Context) error {
		q := r.dbm.GetQuerier(ctx)
		key := schemaKey(s.Namespace, s.PathPattern)

		existing, err := bbolt.Get[internal.SchemaMeta](q, bucketName, key)
		switch {
		case err == nil:
			s.CreatedAt = existing.CreatedAt
		case errors.Is(err, bbolt.ErrNotFound):
			if s.CreatedAt.IsZero() {
				s.CreatedAt = time.Now()
			}
		default:
			return fmt.Errorf("get: %w", err)
		}

		if err := bbolt.Put(q, bucketName, key, internal.DomainToSchemaMeta(s)); err != nil {
			return fmt.Errorf("put: %w", err)
		}

		return nil
	})
	if err != nil {
		return fmt.Errorf("attach schema: %w", err)
	}

	return nil
}

func (r *Repository) Detach(ctx context.Context, namespace, pathPattern string) error {
	return r.schemas.Delete(ctx, schemaKey(namespace, pathPattern))
}

func (r *Repository) Get(
	ctx context.Context,
	namespace, pathPattern string,
) (*domain.SchemaAttachment, error) {
	return r.schemas.Get(ctx, schemaKey(namespace, pathPattern))
}

func (r *Repository) List(ctx context.Context, namespace string) ([]*domain.SchemaAttachment, error) {
	attachments, err := storage.InReadTx(ctx, r.dbm, func(ctx context.Context) ([]*domain.SchemaAttachment, error) {
		var attachments []*domain.SchemaAttachment

		prefix := schemaKeyPrefix(namespace)

		err := bbolt.Each(r.dbm.GetQuerier(ctx), bucketName, prefix, func(k []byte, m internal.SchemaMeta) error {
			_, pathPattern, _ := bytes.Cut(k, []byte{keySep})

			attachments = append(
				attachments,
				internal.SchemaMetaToDomain(m, namespace, string(pathPattern)),
			)

			return nil
		})

		return attachments, err
	})
	if err != nil {
		return nil, fmt.Errorf("list schemas: %w", err)
	}

	return attachments, nil
}
