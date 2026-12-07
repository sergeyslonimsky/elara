package pat_test

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/storage"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	patrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/pat"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

var (
	testNow     = time.Date(2026, 3, 1, 10, 0, 0, 0, time.UTC)
	errRollback = errors.New("rollback")
)

func newManager(t *testing.T) pkgbbolt.Manager {
	t.Helper()

	store, err := bbolt.Open(filepath.Join(t.TempDir(), "elara.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	return pkgbbolt.NewManager(store.DB())
}

func newPAT(t *testing.T, id, userID string, overrides ...func(*domain.PAT)) *domain.PAT {
	t.Helper()

	p := &domain.PAT{
		ID:         id,
		UserID:     userID,
		Name:       "name-" + id,
		SecretHash: domain.HashPATSecret("elp_" + id),
		CreatedAt:  testNow,
		ExpiresAt:  testNow.Add(24 * time.Hour),
	}
	for _, o := range overrides {
		o(p)
	}

	return p
}

func TestRepository_Create(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name     string
		existing []*domain.PAT
		create   func(t *testing.T) *domain.PAT
		errIs    error
		wantErr  string
	}{
		{
			name:   "stores the pat with every field",
			create: fullPAT,
		},
		{
			name:     "duplicate id is rejected",
			existing: []*domain.PAT{newPAT(t, "p1", "u1")},
			create: func(t *testing.T) *domain.PAT {
				t.Helper()

				return newPAT(t, "p1", "u2", func(p *domain.PAT) { p.SecretHash = domain.HashPATSecret("other") })
			},
			errIs: storage.ErrResourceAlreadyExists,
		},
		{
			name:     "duplicate secret hash is rejected",
			existing: []*domain.PAT{newPAT(t, "p1", "u1")},
			create: func(t *testing.T) *domain.PAT {
				t.Helper()

				return newPAT(t, "p2", "u1", func(p *domain.PAT) { p.SecretHash = domain.HashPATSecret("elp_p1") })
			},
			errIs: storage.ErrResourceAlreadyExists,
		},
		{
			name: "invalid pat is rejected",
			create: func(t *testing.T) *domain.PAT {
				t.Helper()

				return newPAT(t, "p1", "u1", func(p *domain.PAT) { p.Name = "" })
			},
			wantErr: "create pat: validation: name: name is required",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := patrepo.NewRepository(newManager(t))
			ctx := t.Context()

			for _, p := range tt.existing {
				require.NoError(t, repo.Create(ctx, p))
			}

			p := tt.create(t)
			err := repo.Create(ctx, p)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			if tt.wantErr != "" {
				require.EqualError(t, err, tt.wantErr)

				_, getErr := repo.Get(ctx, p.ID)
				require.ErrorIs(t, getErr, storage.ErrResourceNotFound)

				return
			}

			require.NoError(t, err)

			got, err := repo.Get(ctx, p.ID)
			require.NoError(t, err)
			assert.Equal(t, p, got)
		})
	}
}

func fullPAT(t *testing.T) *domain.PAT {
	t.Helper()

	used := testNow.Add(time.Minute)

	return newPAT(t, "p1", "u1", func(p *domain.PAT) {
		p.Scope = domain.PATScope{ReadOnly: true, Namespaces: []string{"dev", "prod"}}
		p.LastUsedAt = &used
		p.LastUsedIP = "10.0.0.1"
	})
}

func TestRepository_Get(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name  string
		id    string
		errIs error
	}{
		{name: "existing", id: "p1"},
		{name: "unknown id", id: "missing", errIs: storage.ErrResourceNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := patrepo.NewRepository(newManager(t))
			want := newPAT(t, "p1", "u1")
			require.NoError(t, repo.Create(t.Context(), want))

			got, err := repo.Get(t.Context(), tt.id)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	}
}

func TestRepository_GetByHash(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name   string
		hash   string
		wantID string
		errIs  error
	}{
		{name: "first pat", hash: domain.HashPATSecret("elp_p1"), wantID: "p1"},
		{name: "second pat", hash: domain.HashPATSecret("elp_p2"), wantID: "p2"},
		{name: "unknown hash", hash: domain.HashPATSecret("elp_unknown"), errIs: storage.ErrResourceNotFound},
		{name: "raw secret is not a hash", hash: "elp_p1", errIs: storage.ErrResourceNotFound},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := patrepo.NewRepository(newManager(t))
			require.NoError(t, repo.Create(t.Context(), newPAT(t, "p1", "u1")))
			require.NoError(t, repo.Create(t.Context(), newPAT(t, "p2", "u1")))

			got, err := repo.GetByHash(t.Context(), tt.hash)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantID, got.ID)
			assert.Equal(t, tt.hash, got.SecretHash)
		})
	}
}

func TestRepository_Update(t *testing.T) {
	t.Parallel()

	revokedAt := testNow.Add(time.Hour)

	tests := []struct {
		name   string
		update *domain.PAT
		errIs  error
	}{
		{
			name: "revocation is persisted",
			update: &domain.PAT{
				ID:         "p1",
				UserID:     "u1",
				Name:       "name-p1",
				SecretHash: domain.HashPATSecret("elp_p1"),
				CreatedAt:  testNow,
				ExpiresAt:  testNow.Add(24 * time.Hour),
				RevokedAt:  &revokedAt,
				RevokedBy:  "admin-1",
			},
		},
		{
			name:   "unknown pat",
			update: &domain.PAT{ID: "missing"},
			errIs:  storage.ErrResourceNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			repo := patrepo.NewRepository(newManager(t))
			require.NoError(t, repo.Create(t.Context(), newPAT(t, "p1", "u1")))

			err := repo.Update(t.Context(), tt.update)

			if tt.errIs != nil {
				require.ErrorIs(t, err, tt.errIs)

				_, getErr := repo.Get(t.Context(), tt.update.ID)
				require.ErrorIs(t, getErr, storage.ErrResourceNotFound)

				return
			}

			require.NoError(t, err)

			got, err := repo.Get(t.Context(), tt.update.ID)
			require.NoError(t, err)
			assert.Equal(t, tt.update, got)

			byHash, err := repo.GetByHash(t.Context(), tt.update.SecretHash)
			require.NoError(t, err)
			assert.Equal(t, tt.update, byHash)
		})
	}
}

func TestRepository_ListByUser(t *testing.T) {
	t.Parallel()

	revokedAt := testNow.Add(time.Hour)

	// Index keys sort as user-0, user-1, user-10, user-3: user-1 and user-10
	// share a prefix and user-10 sits between two other owners.
	tests := []struct {
		name    string
		userID  string
		inTx    bool // list inside a read transaction instead of auto-tx
		wantIDs []string
	}{
		{
			name:    "all pats of the user in id order, revoked included",
			userID:  "user-1",
			wantIDs: []string{"a", "b", "c"},
		},
		{
			name:    "all pats of the user inside a read transaction",
			userID:  "user-1",
			inTx:    true,
			wantIDs: []string{"a", "b", "c"},
		},
		{name: "user whose id shares a prefix is not mixed in", userID: "user-10", wantIDs: []string{"d"}},
		{
			name:    "owner sorting between other owners, inside a read transaction",
			userID:  "user-10",
			inTx:    true,
			wantIDs: []string{"d"},
		},
		{name: "first owner in key order", userID: "user-0", inTx: true, wantIDs: []string{"e"}},
		{name: "last owner in key order", userID: "user-3", inTx: true, wantIDs: []string{"f"}},
		{name: "user without pats sorting between owners", userID: "user-2", wantIDs: []string{}},
		{name: "user without pats sorting after every owner", userID: "user-9", inTx: true, wantIDs: []string{}},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := newManager(t)
			repo := patrepo.NewRepository(mgr)
			for _, p := range []*domain.PAT{
				newPAT(t, "c", "user-1"),
				newPAT(t, "a", "user-1"),
				newPAT(t, "b", "user-1", func(p *domain.PAT) { p.RevokedAt = &revokedAt }),
				newPAT(t, "d", "user-10"),
				newPAT(t, "e", "user-0"),
				newPAT(t, "f", "user-3"),
			} {
				require.NoError(t, repo.Create(t.Context(), p))
			}

			var (
				got []*domain.PAT
				err error
			)

			if tt.inTx {
				require.NoError(t, mgr.WithReadTx(t.Context(), func(ctx context.Context) error {
					got, err = repo.ListByUser(ctx, tt.userID)

					return nil
				}))
			} else {
				got, err = repo.ListByUser(t.Context(), tt.userID)
			}

			require.NoError(t, err)

			ids := make([]string, 0, len(got))
			for _, p := range got {
				assert.Equal(t, tt.userID, p.UserID)
				ids = append(ids, p.ID)
			}

			assert.Equal(t, tt.wantIDs, ids)
		})
	}
}

func TestRepository_Create_JoinsTransaction(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name string
	}{
		{name: "rolled back transaction leaves no pat and no index entries"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := newManager(t)
			repo := patrepo.NewRepository(mgr)
			p := newPAT(t, "p1", "u1")

			err := mgr.WithTx(t.Context(), func(ctx context.Context) error {
				require.NoError(t, repo.Create(ctx, p))

				return errRollback
			})
			require.ErrorIs(t, err, errRollback)

			_, err = repo.Get(t.Context(), p.ID)
			require.ErrorIs(t, err, storage.ErrResourceNotFound)

			_, err = repo.GetByHash(t.Context(), p.SecretHash)
			require.ErrorIs(t, err, storage.ErrResourceNotFound)

			list, err := repo.ListByUser(t.Context(), p.UserID)
			require.NoError(t, err)
			assert.Empty(t, list)
		})
	}
}
