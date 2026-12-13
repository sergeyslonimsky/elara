// Package session is the bbolt-backed repository for domain.Session and
// domain.SessionEvent (server-side user sessions + their audit log).
//
// Repository contract:
//   - Pure CRUD (Get, Create, Update) on Repository is "dumb": callers
//     prepare every field, the repo writes verbatim.
//   - Create / PurgeBefore keep the `sessions_by_user` secondary index in sync.
//     Atomicity of the multi-bucket write is the caller's responsibility:
//     wrap in Manager.WithTx if the partial state matters.
//   - RevokeAllForUser is a load-then-write fan-out across many sessions —
//     caller MUST wrap in Manager.WithTx to keep the bulk update atomic.
//   - EventRepository (in event_repository.go) is the append-only audit
//     log; same contract: caller owns atomicity across primary bucket and
//     two indexes.
//   - All methods read/write through the pkg/bbolt querier, which joins
//     the surrounding transaction when present in ctx.
package session

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/collection"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/ownerindex"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/sweep"
	"github.com/sergeyslonimsky/elara/internal/storage/internal"
	"github.com/sergeyslonimsky/elara/internal/util/sliceutil"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

type Repository struct {
	dbm      bbolt.Manager
	sessions collection.Collection[internal.SessionMeta, *domain.Session]
	byUser   ownerindex.Index // a user's sessions
}

func NewRepository(dbm bbolt.Manager) *Repository {
	return &Repository{
		dbm:    dbm,
		byUser: ownerindex.Index{Bucket: bucketSessionsByUser},
		sessions: collection.Collection[internal.SessionMeta, *domain.Session]{
			DBM:    dbm,
			Bucket: bucketSessions,
			Kind:   "session",
			ToDomain: func(_ []byte, m internal.SessionMeta) *domain.Session {
				return internal.SessionMetaToDomain(m)
			},
			ToMeta: internal.DomainToSessionMeta,
		},
	}
}

// Get returns the Session identified by id.
// Returns storage.ErrResourceNotFound if missing.
func (r *Repository) Get(ctx context.Context, id string) (*domain.Session, error) {
	return r.sessions.Get(ctx, []byte(id))
}

// Create stores a new Session and writes a secondary index entry by user ID.
//
// Atomicity across the two buckets is the caller's responsibility.
func (r *Repository) Create(ctx context.Context, s *domain.Session) error {
	q := r.dbm.GetQuerier(ctx)

	if err := bbolt.Put(q, bucketSessions, []byte(s.ID), internal.DomainToSessionMeta(s)); err != nil {
		return fmt.Errorf("create session: %w", err)
	}

	if err := r.byUser.Add(q, s.UserID, s.ID); err != nil {
		return fmt.Errorf("create session: index: %w", err)
	}

	return nil
}

// Update replaces a Session in place. Returns storage.ErrResourceNotFound if missing.
func (r *Repository) Update(ctx context.Context, s *domain.Session) error {
	return r.sessions.Update(ctx, []byte(s.ID), s)
}

// ListByUser returns all sessions belonging to userID.
func (r *Repository) ListByUser(ctx context.Context, userID string) ([]*domain.Session, error) {
	sessions, err := r.listByUserPrefix(ctx, userID, false)
	if err != nil {
		return nil, fmt.Errorf("list sessions by user: %w", err)
	}

	return sessions, nil
}

// ListActiveByUser returns sessions for userID that have not been revoked.
func (r *Repository) ListActiveByUser(ctx context.Context, userID string) ([]*domain.Session, error) {
	sessions, err := r.listByUserPrefix(ctx, userID, true)
	if err != nil {
		return nil, fmt.Errorf("list active sessions by user: %w", err)
	}

	return sessions, nil
}

// RevokeAllForUser marks every active session for userID as revoked.
// Returns the number of sessions that were changed.
//
// Does NOT append SessionEvent records — that is the service layer's responsibility.
//
// The bulk load+write is NOT atomic without a caller-side Manager.WithTx;
// usecases that need a consistent snapshot MUST wrap this call.
func (r *Repository) RevokeAllForUser(ctx context.Context, userID, revokedBy string) (int, error) {
	q := r.dbm.GetQuerier(ctx)
	now := time.Now()

	ids, err := r.byUser.Children(q, userID)
	if err != nil {
		return 0, fmt.Errorf("revoke all sessions for user: %w", err)
	}

	var count int

	for _, id := range ids {
		revoked, err := revokeSessionIfActive(q, id, revokedBy, now)
		if err != nil {
			return 0, fmt.Errorf("revoke all sessions for user: %w", err)
		}

		if revoked {
			count++
		}
	}

	return count, nil
}

// PurgeBefore deletes the sessions that ended — expired or were revoked —
// before cutoff, together with their sessions_by_user entries. It examines at
// most limit sessions following the key after (from the first when empty) and
// reports how many it deleted and where to resume; see storage.PurgeBatch.
//
// It joins the caller's transaction, or opens one: the walk needs a cursor,
// and a session must not lose its row without its index entry.
func (r *Repository) PurgeBefore(
	ctx context.Context,
	cutoff time.Time,
	after string,
	limit int,
) (storage.PurgeBatch, error) {
	batch, err := storage.InTx(ctx, r.dbm, func(ctx context.Context) (storage.PurgeBatch, error) {
		q := r.dbm.GetQuerier(ctx)

		ended, next, err := sweep.Step(q, bucketSessions, after, limit, func(m internal.SessionMeta) bool {
			return internal.SessionMetaToDomain(m).EndedBefore(cutoff)
		})
		if err != nil {
			return storage.PurgeBatch{}, err
		}

		for i := range ended {
			m := &ended[i]

			if err := bbolt.Delete(q, bucketSessions, []byte(m.ID)); err != nil {
				return storage.PurgeBatch{}, fmt.Errorf("delete session %s: %w", m.ID, err)
			}

			if err := r.byUser.Remove(q, m.UserID, m.ID); err != nil {
				return storage.PurgeBatch{}, fmt.Errorf("delete session %s: %w", m.ID, err)
			}
		}

		return storage.PurgeBatch{Deleted: len(ended), Next: next}, nil
	})
	if err != nil {
		return storage.PurgeBatch{}, fmt.Errorf("purge sessions: %w", err)
	}

	return batch, nil
}

// listByUserPrefix loads every session owned by userID through the
// sessions_by_user index. When activeOnly is true, revoked sessions are
// excluded.
func (r *Repository) listByUserPrefix(
	ctx context.Context,
	userID string,
	activeOnly bool,
) ([]*domain.Session, error) {
	metas, err := r.byUser.Load[internal.SessionMeta](r.dbm.GetQuerier(ctx), userID, bucketSessions)
	if err != nil {
		return nil, fmt.Errorf("scan sessions by user: %w", err)
	}

	if activeOnly {
		metas = slices.DeleteFunc(metas, func(m internal.SessionMeta) bool { return m.RevokedAt != nil })
	}

	return sliceutil.Map(metas, internal.SessionMetaToDomain), nil
}

// revokeSessionIfActive loads the session, marks it revoked if it is not
// already, and writes it back. Returns true when a write occurred.
func revokeSessionIfActive(q bbolt.Querier, id, revokedBy string, now time.Time) (bool, error) {
	m, err := bbolt.Get[internal.SessionMeta](q, bucketSessions, []byte(id))
	if errors.Is(err, bbolt.ErrNotFound) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("get session %s: %w", id, err)
	}

	if m.RevokedAt != nil {
		return false, nil
	}

	m.RevokedAt = &now
	m.RevokedBy = revokedBy

	if err := bbolt.Put(q, bucketSessions, []byte(id), m); err != nil {
		return false, fmt.Errorf("put revoked session: %w", err)
	}

	return true, nil
}
