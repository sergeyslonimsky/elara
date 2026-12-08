package lockhistory_test

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/sergeyslonimsky/elara/internal/domain"
	storagebbolt "github.com/sergeyslonimsky/elara/internal/storage/bbolt"
	"github.com/sergeyslonimsky/elara/internal/storage/bbolt/internal/lockhistory"
	"github.com/sergeyslonimsky/elara/pkg/bbolt"
)

// The on-disk names are spelled out rather than taken from the package so a
// rename there fails here: existing databases hold these exact bytes.
const (
	bucketSys    = "sys"
	sysLockSeq   = "lock_event_seq"
	historyName  = "lock_history"
	changelogKey = "lock_changelog"
)

type lockWrite struct {
	namespace, path string
	eventType       domain.EventType
}

type rawRow struct {
	key   string
	value map[string]any
}

func TestWrite(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name          string
		seedSeq       []byte
		writes        []lockWrite
		wantSeq       []byte
		wantHistory   []string
		wantChangelog []rawRow
	}{
		{
			name:    "namespace event is keyed under the empty path",
			writes:  []lockWrite{{namespace: "ns", eventType: domain.EventTypeLocked}},
			wantSeq: seq(1),
			wantHistory: []string{
				"ns\x00\x00" + string(seq(1)),
			},
			wantChangelog: []rawRow{
				{key: string(seq(1)), value: changelogJSON(domain.EventTypeLocked, "ns", "")},
			},
		},
		{
			name:    "config event is keyed under its path",
			writes:  []lockWrite{{namespace: "ns", path: "app/db", eventType: domain.EventTypeUnlocked}},
			wantSeq: seq(1),
			wantHistory: []string{
				"ns\x00app/db\x00" + string(seq(1)),
			},
			wantChangelog: []rawRow{
				{key: string(seq(1)), value: changelogJSON(domain.EventTypeUnlocked, "ns", "app/db")},
			},
		},
		{
			name: "interleaved namespace and config writes share one sequence",
			writes: []lockWrite{
				{namespace: "ns", eventType: domain.EventTypeLocked},
				{namespace: "ns", path: "a", eventType: domain.EventTypeLocked},
				{namespace: "ns", eventType: domain.EventTypeUnlocked},
				{namespace: "other", path: "b", eventType: domain.EventTypeLocked},
			},
			wantSeq: seq(4),
			wantHistory: []string{
				"ns\x00\x00" + string(seq(1)),
				"ns\x00\x00" + string(seq(3)),
				"ns\x00a\x00" + string(seq(2)),
				"other\x00b\x00" + string(seq(4)),
			},
			wantChangelog: []rawRow{
				{key: string(seq(1)), value: changelogJSON(domain.EventTypeLocked, "ns", "")},
				{key: string(seq(2)), value: changelogJSON(domain.EventTypeLocked, "ns", "a")},
				{key: string(seq(3)), value: changelogJSON(domain.EventTypeUnlocked, "ns", "")},
				{key: string(seq(4)), value: changelogJSON(domain.EventTypeLocked, "other", "b")},
			},
		},
		{
			name:        "continues from the stored sequence",
			seedSeq:     seq(41),
			writes:      []lockWrite{{namespace: "ns", path: "a", eventType: domain.EventTypeLocked}},
			wantSeq:     seq(42),
			wantHistory: []string{"ns\x00a\x00" + string(seq(42))},
			wantChangelog: []rawRow{
				{key: string(seq(42)), value: changelogJSON(domain.EventTypeLocked, "ns", "a")},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := newManager(t)
			ctx := t.Context()

			if tt.seedSeq != nil {
				require.NoError(t, mgr.WithTx(ctx, func(ctx context.Context) error {
					return mgr.GetQuerier(ctx).Bucket(bucketSys).Put([]byte(sysLockSeq), tt.seedSeq)
				}))
			}

			before := time.Now()

			for _, w := range tt.writes {
				require.NoError(t, mgr.WithTx(ctx, func(ctx context.Context) error {
					return lockhistory.Write(mgr.GetQuerier(ctx), w.namespace, w.path, w.eventType)
				}))
			}

			after := time.Now()

			assert.Equal(t, tt.wantSeq, sysValue(t, mgr, sysLockSeq))

			history := rows(t, mgr, historyName)
			assert.Equal(t, tt.wantHistory, slices.Sorted(maps.Keys(history)))

			for k, v := range history {
				assert.ElementsMatch(
					t,
					[]string{"type", "timestamp"},
					slices.Collect(maps.Keys(v)),
					"history row %q",
					k,
				)
				assertTimestampBetween(t, v["timestamp"], before, after)
			}

			changelog := rows(t, mgr, changelogKey)
			require.Len(t, changelog, len(tt.wantChangelog))

			for _, want := range tt.wantChangelog {
				got, ok := changelog[want.key]
				require.True(t, ok, "changelog row %x missing", want.key)
				assertTimestampBetween(t, got["timestamp"], before, after)
				delete(got, "timestamp")
				assert.Equal(t, want.value, got)
			}
		})
	}
}

func TestConfigEvents(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		writes    []lockWrite
		raw       map[string]string
		namespace string
		path      string
		want      []domain.EventType
	}{
		{
			name: "returns the config's events oldest first",
			writes: []lockWrite{
				{namespace: "ns", path: "a", eventType: domain.EventTypeLocked},
				{namespace: "ns", path: "a", eventType: domain.EventTypeUnlocked},
			},
			namespace: "ns",
			path:      "a",
			want:      []domain.EventType{domain.EventTypeLocked, domain.EventTypeUnlocked},
		},
		{
			name: "leaves out the namespace's and sibling configs' events",
			writes: []lockWrite{
				{namespace: "ns", eventType: domain.EventTypeLocked},
				{namespace: "ns", path: "a", eventType: domain.EventTypeUnlocked},
				{namespace: "ns", path: "ab", eventType: domain.EventTypeLocked},
				{namespace: "ns2", path: "a", eventType: domain.EventTypeLocked},
			},
			namespace: "ns",
			path:      "a",
			want:      []domain.EventType{domain.EventTypeUnlocked},
		},
		{
			name:      "skips rows that do not decode",
			writes:    []lockWrite{{namespace: "ns", path: "a", eventType: domain.EventTypeLocked}},
			raw:       map[string]string{"ns\x00a\x00" + string(seq(9)): "not-json"},
			namespace: "ns",
			path:      "a",
			want:      []domain.EventType{domain.EventTypeLocked},
		},
		{
			name:      "no events is empty",
			namespace: "ns",
			path:      "a",
			want:      nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := seeded(t, tt.writes, tt.raw)

			got := readEvents(t, mgr, func(q bbolt.Querier) []*domain.HistoryEntry {
				return lockhistory.ConfigEvents(q, tt.namespace, tt.path)
			})

			assert.Equal(t, tt.want, got)
		})
	}
}

func TestNamespaceEvents(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		writes    []lockWrite
		raw       map[string]string
		namespace string
		want      []domain.EventType
	}{
		{
			name: "returns the namespace's own events oldest first",
			writes: []lockWrite{
				{namespace: "ns", eventType: domain.EventTypeLocked},
				{namespace: "ns", path: "a", eventType: domain.EventTypeLocked},
				{namespace: "ns", eventType: domain.EventTypeUnlocked},
			},
			namespace: "ns",
			want:      []domain.EventType{domain.EventTypeLocked, domain.EventTypeUnlocked},
		},
		{
			name: "leaves out a namespace that shares the name as a prefix",
			writes: []lockWrite{
				{namespace: "ns2", eventType: domain.EventTypeLocked},
				{namespace: "ns", eventType: domain.EventTypeUnlocked},
			},
			namespace: "ns",
			want:      []domain.EventType{domain.EventTypeUnlocked},
		},
		{
			name:      "leaves out keys longer than the prefix plus a seq",
			writes:    []lockWrite{{namespace: "ns", eventType: domain.EventTypeLocked}},
			raw:       map[string]string{"ns\x00\x00x\x00" + string(seq(5)): `{"type":3}`},
			namespace: "ns",
			want:      []domain.EventType{domain.EventTypeLocked},
		},
		{
			name:      "skips rows that do not decode",
			raw:       map[string]string{"ns\x00\x00" + string(seq(1)): "not-json"},
			namespace: "ns",
			want:      nil,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			mgr := seeded(t, tt.writes, tt.raw)

			got := readEvents(t, mgr, func(q bbolt.Querier) []*domain.HistoryEntry {
				return lockhistory.NamespaceEvents(q, tt.namespace)
			})

			assert.Equal(t, tt.want, got)
		})
	}
}

// newManager opens a temp database with the store's real bucket set.
func newManager(t *testing.T) bbolt.Manager {
	t.Helper()

	store, err := storagebbolt.Open(filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	t.Cleanup(func() { _ = store.Close() })

	return bbolt.NewManager(store.DB())
}

func seeded(t *testing.T, writes []lockWrite, raw map[string]string) bbolt.Manager {
	t.Helper()

	mgr := newManager(t)

	require.NoError(t, mgr.WithTx(t.Context(), func(ctx context.Context) error {
		q := mgr.GetQuerier(ctx)

		for _, w := range writes {
			if err := lockhistory.Write(q, w.namespace, w.path, w.eventType); err != nil {
				return err
			}
		}

		for k, v := range raw {
			if err := q.Bucket(historyName).Put([]byte(k), []byte(v)); err != nil {
				return err
			}
		}

		return nil
	}))

	return mgr
}

func readEvents(
	t *testing.T,
	mgr bbolt.Manager,
	read func(q bbolt.Querier) []*domain.HistoryEntry,
) []domain.EventType {
	t.Helper()

	var got []domain.EventType

	require.NoError(t, mgr.WithReadTx(t.Context(), func(ctx context.Context) error {
		for _, e := range read(mgr.GetQuerier(ctx)) {
			got = append(got, e.EventType)
		}

		return nil
	}))

	return got
}

// rows decodes every row of bucket as a JSON object, keyed by the raw key.
func rows(t *testing.T, mgr bbolt.Manager, bucket string) map[string]map[string]any {
	t.Helper()

	out := map[string]map[string]any{}

	require.NoError(t, mgr.WithReadTx(t.Context(), func(ctx context.Context) error {
		return mgr.GetQuerier(ctx).Bucket(bucket).ForEach(func(k, v []byte) error {
			var m map[string]any
			if err := json.Unmarshal(v, &m); err != nil {
				return err
			}

			out[string(k)] = m

			return nil
		})
	}))

	return out
}

func sysValue(t *testing.T, mgr bbolt.Manager, key string) []byte {
	t.Helper()

	var v []byte

	require.NoError(t, mgr.WithReadTx(t.Context(), func(ctx context.Context) error {
		v = slices.Clone(mgr.GetQuerier(ctx).Bucket(bucketSys).Get([]byte(key)))

		return nil
	}))

	return v
}

func changelogJSON(eventType domain.EventType, namespace, path string) map[string]any {
	return map[string]any{
		"type":      float64(eventType),
		"namespace": namespace,
		"path":      path,
		"version":   float64(0),
	}
}

func assertTimestampBetween(t *testing.T, raw any, before, after time.Time) {
	t.Helper()

	s, ok := raw.(string)
	require.True(t, ok, "timestamp is %T", raw)

	ts, err := time.Parse(time.RFC3339Nano, s)
	require.NoError(t, err)
	assert.False(t, ts.Before(before), "timestamp %v before %v", ts, before)
	assert.False(t, ts.After(after), "timestamp %v after %v", ts, after)
}

// seq is a sequence number as stored: 8 big-endian bytes.
func seq(n uint64) []byte {
	return binary.BigEndian.AppendUint64(nil, n)
}
