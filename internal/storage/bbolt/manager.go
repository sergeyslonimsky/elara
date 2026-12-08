package bbolt

import (
	"context"
	"errors"
	"fmt"

	"go.etcd.io/bbolt"

	"github.com/sergeyslonimsky/elara/internal/storage"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

var (
	_ storage.Manager     = (*Manager)(nil)
	_ storage.StatsReader = (*Manager)(nil)
	_ storage.Snapshotter = (*Manager)(nil)
)

// errNoTx means a callback of WithReadTx found no transaction in its context,
// which only a broken pkg/bbolt could cause.
var errNoTx = errors.New("no transaction in context")

// Manager implements storage.Manager for bbolt as a thin facade over
// pkg/bbolt.DBManager. The underlying ctx-key is shared with the pkg layer,
// so writers opened by either side see the same transaction handle and
// nested WithTx flattens correctly.
type Manager struct {
	pm *pkgbbolt.DBManager
}

// NewManager wraps a *bbolt.DB in a Manager backed by pkg/bbolt.DBManager.
func NewManager(db *bbolt.DB) *Manager {
	return &Manager{pm: pkgbbolt.NewManager(db)}
}

// WithTx delegates to pkg/bbolt.DBManager.WithTx.
func (m *Manager) WithTx(ctx context.Context, callback func(ctx context.Context) error) error {
	if err := m.pm.WithTx(ctx, callback); err != nil {
		return fmt.Errorf("bbolt: with tx: %w", toStorageErr(err))
	}

	return nil
}

// WithReadTx delegates to pkg/bbolt.DBManager.WithReadTx.
func (m *Manager) WithReadTx(ctx context.Context, callback func(ctx context.Context) error) error {
	if err := m.pm.WithReadTx(ctx, callback); err != nil {
		return fmt.Errorf("bbolt: with read tx: %w", toStorageErr(err))
	}

	return nil
}

// Stats reports the database size the way etcd does for its own bbolt
// backend: Size is the size the transaction sees (the high-water mark of
// allocated pages), SizeInUse is Size less the pages on the freelist.
func (m *Manager) Stats(ctx context.Context) (storage.Stats, error) {
	stats, err := storage.InReadTx(ctx, m.pm, func(ctx context.Context) (storage.Stats, error) {
		tx, ok := pkgbbolt.TxFromContext(ctx)
		if !ok {
			return storage.Stats{}, errNoTx
		}

		db := tx.DB()
		free := int64(db.Stats().FreePageN) * int64(db.Info().PageSize)
		size := tx.Size()

		return storage.Stats{Size: size, SizeInUse: max(size-free, 0)}, nil
	})
	if err != nil {
		return storage.Stats{}, fmt.Errorf("bbolt: stats: %w", err)
	}

	return stats, nil
}

// Snapshot passes fn a read-only bbolt transaction, which is the snapshot
// itself: Tx.Size and Tx.WriteTo copy the database as of the transaction's
// start. It opens its own transaction instead of joining one from ctx; inside
// a write transaction it would copy uncommitted state, and a second
// transaction on the same goroutine can deadlock bbolt's remap.
func (m *Manager) Snapshot(ctx context.Context, fn func(snap storage.Snapshot) error) error {
	if _, ok := pkgbbolt.TxFromContext(ctx); ok {
		return storage.ErrSnapshotInTransaction
	}

	err := m.pm.WithReadTx(ctx, func(ctx context.Context) error {
		tx, ok := pkgbbolt.TxFromContext(ctx)
		if !ok {
			return errNoTx
		}

		return fn(tx)
	})
	if err != nil {
		return fmt.Errorf("bbolt: snapshot: %w", err)
	}

	return nil
}

// toStorageErr adds the backend-agnostic sentinel to pkg/bbolt's read-only
// refusal, so callers can match storage.ErrReadOnlyTx whether the refused
// write came from a usecase's WithTx or from a repository deeper down.
func toStorageErr(err error) error {
	if errors.Is(err, pkgbbolt.ErrTxReadOnly) && !errors.Is(err, storage.ErrReadOnlyTx) {
		return fmt.Errorf("%w: %w", storage.ErrReadOnlyTx, err)
	}

	return err
}
