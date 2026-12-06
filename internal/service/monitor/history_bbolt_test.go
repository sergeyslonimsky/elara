package monitor_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/service/monitor"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	clienthistoryrepo "github.com/sergeyslonimsky/elara/internal/storage/bbolt/client_history"
	pkgbbolt "github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// TestHistoryStore_Bbolt runs the store against the real bbolt repo. The
// repo reads through cursors, which return nothing outside a transaction, so
// a mocked repo cannot catch a store that forgets to open one.
func TestHistoryStore_Bbolt(t *testing.T) {
	t.Parallel()

	base := time.Now().Add(-time.Minute)
	snapshot := func(id, name string, offset time.Duration) *domain.Client {
		return &domain.Client{
			ID:             id,
			ClientName:     name,
			K8sNamespace:   "prod",
			ConnectedAt:    base,
			DisconnectedAt: new(base.Add(offset)),
		}
	}

	tests := []struct {
		name       string
		cfg        monitor.HistoryConfig
		records    []*domain.Client
		wantAll    []string
		wantByName []string
	}{
		{
			name:       "disconnected client is listed",
			records:    []*domain.Client{snapshot("c1", "api", time.Second)},
			wantAll:    []string{"c1"},
			wantByName: []string{"c1"},
		},
		{
			name: "lists newest first and filters by client",
			records: []*domain.Client{
				snapshot("c1", "api", time.Second),
				snapshot("c2", "worker", 2*time.Second),
				snapshot("c3", "api", 3*time.Second),
			},
			wantAll:    []string{"c3", "c2", "c1"},
			wantByName: []string{"c3", "c1"},
		},
		{
			name: "count retention evicts the oldest",
			cfg:  monitor.HistoryConfig{MaxRecords: 2},
			records: []*domain.Client{
				snapshot("c1", "api", time.Second),
				snapshot("c2", "api", 2*time.Second),
				snapshot("c3", "api", 3*time.Second),
			},
			wantAll:    []string{"c3", "c2"},
			wantByName: []string{"c3", "c2"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			store, err := bbolt.Open(filepath.Join(t.TempDir(), "elara.db"))
			require.NoError(t, err)
			t.Cleanup(func() { require.NoError(t, store.Close()) })

			repo := clienthistoryrepo.NewRepository(pkgbbolt.NewManager(store.DB()))
			sut := monitor.NewHistoryStore(t.Context(), tt.cfg, repo, bbolt.NewManager(store.DB()))

			for _, c := range tt.records {
				sut.Record(c)
			}
			// Shutdown drains the async writer, so every Record is persisted.
			require.NoError(t, sut.Shutdown(t.Context()))

			all, err := sut.List(t.Context(), 0)
			require.NoError(t, err)
			assert.Equal(t, tt.wantAll, clientIDs(all))

			byName, err := sut.ListByClient(t.Context(), "api", "prod", 0)
			require.NoError(t, err)
			assert.Equal(t, tt.wantByName, clientIDs(byName))
		})
	}
}

func clientIDs(clients []*domain.Client) []string {
	ids := make([]string, 0, len(clients))
	for _, c := range clients {
		ids = append(ids, c.ID)
	}

	return ids
}
