package storage

import (
	"context"
	"errors"
	"io"
)

//go:generate mockgen -destination=mocks/snapshot_mock.go -package=storage_mock -source=snapshot.go

// ErrSnapshotInTransaction means Snapshot was called with a transaction in its
// context. A snapshot copies committed state only, so it never joins one.
var ErrSnapshotInTransaction = errors.New("storage: snapshot inside a transaction")

// Snapshot is a consistent, read-only view of the whole backing database.
type Snapshot interface {
	// Size is the number of bytes WriteTo writes.
	Size() int64
	io.WriterTo
}

// Snapshotter copies the whole backing database.
type Snapshotter interface {
	// Snapshot opens a read-only view of the committed database and passes it
	// to fn; the view stays open, and holds its resources, until fn returns,
	// so fn must not keep it. It returns ErrSnapshotInTransaction when ctx
	// carries a transaction.
	Snapshot(ctx context.Context, fn func(snap Snapshot) error) error
}
