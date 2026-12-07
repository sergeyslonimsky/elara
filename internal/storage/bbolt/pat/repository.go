// Package pat is the bbolt-backed repository for domain.PAT (users' personal
// access tokens) and their append-only audit log, domain.PATEvent.
//
// Repository contract:
//   - Create writes the primary record and both indexes (by secret hash, by
//     user); Update rewrites the primary record only — the secret hash and the
//     owner never change after issue. Atomicity across buckets is the
//     caller's responsibility: wrap in Manager.WithTx when partial state
//     matters.
//   - All methods read/write through the pkg/bbolt querier, which joins the
//     surrounding transaction when present in ctx.
package pat

import (
	"context"
	"errors"
	"fmt"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

type Repository struct {
	dbm bbolt.Manager
}

func NewRepository(dbm bbolt.Manager) *Repository {
	return &Repository{dbm: dbm}
}

// Create stores a new PAT. Returns storage.ErrResourceAlreadyExists when the
// ID or the secret hash is already taken.
func (r *Repository) Create(ctx context.Context, p *domain.PAT) error {
	if err := p.Validate(); err != nil {
		return fmt.Errorf("create pat: %w", err)
	}

	q := r.dbm.GetQuerier(ctx)

	if bbolt.Exists(q, bucketPATs, []byte(p.ID)) || bbolt.Exists(q, bucketPATsByHash, []byte(p.SecretHash)) {
		return fmt.Errorf("pat %s: %w", p.ID, storage.ErrResourceAlreadyExists)
	}

	if err := bbolt.Put(q, bucketPATs, []byte(p.ID), internal.DomainToPATMeta(p)); err != nil {
		return fmt.Errorf("create pat: %w", err)
	}

	if err := q.Bucket(bucketPATsByHash).Put([]byte(p.SecretHash), []byte(p.ID)); err != nil {
		return fmt.Errorf("create pat: hash index: %w", err)
	}

	if err := q.Bucket(bucketPATsByUser).Put(byOwnerKey(p.UserID, p.ID), nil); err != nil {
		return fmt.Errorf("create pat: user index: %w", err)
	}

	return nil
}

// Get returns the PAT identified by id, or storage.ErrResourceNotFound.
func (r *Repository) Get(ctx context.Context, id string) (*domain.PAT, error) {
	m, err := bbolt.Get[internal.PATMeta](r.dbm.GetQuerier(ctx), bucketPATs, []byte(id))
	if errors.Is(err, bbolt.ErrNotFound) {
		return nil, fmt.Errorf("pat %s: %w", id, storage.ErrResourceNotFound)
	}

	if err != nil {
		return nil, fmt.Errorf("get pat: %w", err)
	}

	return internal.PATMetaToDomain(m), nil
}

// GetByHash returns the PAT whose secret hashes to hash, or
// storage.ErrResourceNotFound.
func (r *Repository) GetByHash(ctx context.Context, hash string) (*domain.PAT, error) {
	id := r.dbm.GetQuerier(ctx).Bucket(bucketPATsByHash).Get([]byte(hash))
	if id == nil {
		return nil, fmt.Errorf("pat by hash: %w", storage.ErrResourceNotFound)
	}

	return r.Get(ctx, string(id))
}

// Update rewrites an existing PAT. Returns storage.ErrResourceNotFound when it
// does not exist.
func (r *Repository) Update(ctx context.Context, p *domain.PAT) error {
	q := r.dbm.GetQuerier(ctx)

	if !bbolt.Exists(q, bucketPATs, []byte(p.ID)) {
		return fmt.Errorf("pat %s: %w", p.ID, storage.ErrResourceNotFound)
	}

	if err := bbolt.Put(q, bucketPATs, []byte(p.ID), internal.DomainToPATMeta(p)); err != nil {
		return fmt.Errorf("update pat: %w", err)
	}

	return nil
}

// ListByUser returns every PAT of userID, revoked ones included, in ID order.
func (r *Repository) ListByUser(ctx context.Context, userID string) ([]*domain.PAT, error) {
	q := r.dbm.GetQuerier(ctx)

	ids, err := childIDs(q.Bucket(bucketPATsByUser), userID)
	if err != nil {
		return nil, fmt.Errorf("list pats by user: %w", err)
	}

	pats := make([]*domain.PAT, 0, len(ids))

	for _, id := range ids {
		m, err := bbolt.Get[internal.PATMeta](q, bucketPATs, []byte(id))
		if errors.Is(err, bbolt.ErrNotFound) {
			continue // orphaned index entry
		}

		if err != nil {
			return nil, fmt.Errorf("list pats by user: get %s: %w", id, err)
		}

		pats = append(pats, internal.PATMetaToDomain(m))
	}

	return pats, nil
}
