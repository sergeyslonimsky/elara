package storage

import (
	"context"
)

//go:generate mockgen -destination=mocks/stats_mock.go -package=storage_mock -source=stats.go

// Stats describes how much space the backing database takes.
type Stats struct {
	// Size is the size of the database in bytes, as the backend has
	// allocated it (for a file-backed store: the file size it uses).
	Size int64
	// SizeInUse is the part of Size that holds live data; the rest is free
	// space the backend will reuse, which a compaction or defragmentation
	// would give back.
	SizeInUse int64
}

// StatsReader reports the size of the backing database.
type StatsReader interface {
	// Stats joins the transaction carried by ctx, if any.
	Stats(ctx context.Context) (Stats, error)
}
