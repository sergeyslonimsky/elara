package config_test

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/mock/gomock"

	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/storage"
	configuc "github.com/sergeyslonimsky/elara/internal/usecase/config"
)

// notifyCapture records what the service published.
//
// The watch payload is not a return value, so it cannot be asserted from the
// call's result; recording it and checking afterwards keeps the assertion in the
// test body rather than inside a mock expectation.
type notifyCapture struct {
	mu      sync.Mutex
	batches [][]domain.WatchEvent
	created []*domain.Config
	updated []*domain.Config
	deleted []deletedEvent
}

type deletedEvent struct {
	path      string
	namespace string
	revision  int64
}

// captureNotifications installs a recording expectation for the KV path's
// batch notification and sorts each published event by type. AnyTimes because
// "published nothing" is a legitimate outcome the test body asserts on the
// capture, not on the expectation.
func captureNotifications(m mocks, c *notifyCapture) {
	m.watcher.EXPECT().
		NotifyBatch(gomock.Any(), gomock.Any()).
		AnyTimes().
		Do(func(_ context.Context, events []domain.WatchEvent) {
			c.mu.Lock()
			defer c.mu.Unlock()

			c.batches = append(c.batches, events)

			for _, ev := range events {
				switch ev.Type {
				case domain.EventTypeCreated:
					c.created = append(c.created, ev.Config)
				case domain.EventTypeUpdated:
					c.updated = append(c.updated, ev.Config)
				case domain.EventTypeDeleted:
					c.deleted = append(c.deleted, deletedEvent{ev.Path, ev.Namespace, ev.Revision})
				default:
				}
			}
		})
}

func (c *notifyCapture) snapshot() ([]*domain.Config, []*domain.Config, []deletedEvent) {
	c.mu.Lock()
	defer c.mu.Unlock()

	return c.created, c.updated, c.deleted
}

// batchCount is the number of NotifyBatch calls the service made.
func (c *notifyCapture) batchCount() int {
	c.mu.Lock()
	defer c.mu.Unlock()

	return len(c.batches)
}

// prevKVs is the PrevKV of every published event, in publish order.
func (c *notifyCapture) prevKVs() []*domain.KVPair {
	c.mu.Lock()
	defer c.mu.Unlock()

	var out []*domain.KVPair

	for _, batch := range c.batches {
		for _, ev := range batch {
			out = append(out, ev.PrevKV)
		}
	}

	return out
}

// kvs is the KV of every published event, in publish order.
func (c *notifyCapture) kvs() []*domain.KVPair {
	c.mu.Lock()
	defer c.mu.Unlock()

	var out []*domain.KVPair

	for _, batch := range c.batches {
		for _, ev := range batch {
			out = append(out, ev.KV)
		}
	}

	return out
}

// stripTimestamps blanks the wall-clock fields the published config carries, so
// the rest can be compared as a whole value.
func stripTimestamps(cfgs []*domain.Config) []*domain.Config {
	if len(cfgs) == 0 {
		return nil
	}

	out := make([]*domain.Config, 0, len(cfgs))

	for _, cfg := range cfgs {
		clone := *cfg
		clone.CreatedAt = time.Time{}
		clone.UpdatedAt = time.Time{}
		out = append(out, &clone)
	}

	return out
}

// expectPassthroughTx makes the transaction manager run its callback with the
// context it was handed. The real manager flattens a nested WithTx onto the
// outer transaction; the mock cannot, so a nested call shows up as another
// invocation here — times says how many the flow under test makes.
func expectPassthroughTx(m mocks, times int) {
	m.txm.EXPECT().WithTx(gomock.Any(), gomock.Any()).Times(times).DoAndReturn(
		func(ctx context.Context, fn func(context.Context) error) error {
			return fn(ctx)
		},
	)
}

func TestService_PutKey(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name        string
		namespace   string
		path        string
		value       []byte
		mockFunc    func(m mocks)
		wantErr     string
		wantPrev    *domain.KVPair
		wantRev     int64
		wantCreated []*domain.Config
		wantUpdated []*domain.Config
		// wantPrevKVs is the PrevKV of each published event.
		wantPrevKVs []*domain.KVPair
	}{
		{
			name:      "no previous value publishes created",
			namespace: "prod",
			path:      "/lock.json",
			value:     []byte(`{"a":1}`),
			mockFunc: func(m mocks) {
				m.schemaValidator.EXPECT().
					Validate(gomock.Any(), "prod", "/lock.json", `{"a":1}`, domain.FormatJSON).
					Return(nil)
				expectPassthroughTx(m, 1)
				m.kv.EXPECT().
					PutKey(gomock.Any(), "prod", "/lock.json", []byte(`{"a":1}`), gomock.Any()).
					Return(nil, int64(7), nil)
			},
			wantRev: 7,
			wantCreated: []*domain.Config{{
				Path:           "/lock.json",
				Namespace:      "prod",
				Content:        `{"a":1}`,
				Format:         domain.FormatJSON,
				Revision:       7,
				Version:        1,
				CreateRevision: 7,
			}},
			wantPrevKVs: []*domain.KVPair{nil},
		},
		{
			name:      "previous value publishes updated and preserves create revision",
			namespace: "prod",
			path:      "/lock.json",
			value:     []byte(`{"a":2}`),
			mockFunc: func(m mocks) {
				m.schemaValidator.EXPECT().
					Validate(gomock.Any(), "prod", "/lock.json", `{"a":2}`, domain.FormatJSON).
					Return(nil)
				expectPassthroughTx(m, 1)
				m.kv.EXPECT().
					PutKey(gomock.Any(), "prod", "/lock.json", []byte(`{"a":2}`), gomock.Any()).
					Return(&domain.KVPair{
						Namespace: "prod", Path: "/lock.json", Value: []byte(`{"a":1}`),
						Version: 4, CreateRevision: 2, ModRevision: 8,
					}, int64(9), nil)
			},
			wantPrev: &domain.KVPair{
				Namespace: "prod", Path: "/lock.json", Value: []byte(`{"a":1}`),
				Version: 4, CreateRevision: 2, ModRevision: 8,
			},
			wantRev: 9,
			wantUpdated: []*domain.Config{{
				Path:           "/lock.json",
				Namespace:      "prod",
				Content:        `{"a":2}`,
				Format:         domain.FormatJSON,
				Revision:       9,
				Version:        5,
				CreateRevision: 2,
			}},
			wantPrevKVs: []*domain.KVPair{{
				Namespace: "prod", Path: "/lock.json", Value: []byte(`{"a":1}`),
				Version: 4, CreateRevision: 2, ModRevision: 8,
			}},
		},
		{
			name:      "schema validation rejects before any transaction opens",
			namespace: "prod",
			path:      "/lock.json",
			value:     []byte(`{"a":1}`),
			mockFunc: func(m mocks) {
				m.schemaValidator.EXPECT().
					Validate(gomock.Any(), "prod", "/lock.json", `{"a":1}`, domain.FormatJSON).
					Return(errors.New("schema mismatch"))
			},
			wantErr: "schema validation: schema mismatch",
		},
		{
			name:      "storage error publishes nothing",
			namespace: "prod",
			path:      "/lock.json",
			value:     []byte(`{"a":1}`),
			mockFunc: func(m mocks) {
				m.schemaValidator.EXPECT().
					Validate(gomock.Any(), "prod", "/lock.json", `{"a":1}`, domain.FormatJSON).
					Return(nil)
				expectPassthroughTx(m, 1)
				m.kv.EXPECT().
					PutKey(gomock.Any(), "prod", "/lock.json", []byte(`{"a":1}`), gomock.Any()).
					Return(nil, int64(0), errors.New("db error"))
			},
			wantErr: "put key tx: put key: db error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)
			expectNamespacesRegistered(m)

			capture := &notifyCapture{}
			captureNotifications(m, capture)
			tt.mockFunc(m)

			prev, rev, err := svc.PutKey(t.Context(), configuc.KVPutOp{
				Namespace: tt.namespace, Path: tt.path, Value: tt.value,
			})

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				created, updated, deleted := capture.snapshot()
				assert.Empty(t, created)
				assert.Empty(t, updated)
				assert.Empty(t, deleted)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantPrev, prev)
			assert.Equal(t, tt.wantRev, rev)

			created, updated, deleted := capture.snapshot()
			assert.Equal(t, tt.wantCreated, stripTimestamps(created))
			assert.Equal(t, tt.wantUpdated, stripTimestamps(updated))
			assert.Empty(t, deleted)
			assert.Equal(t, 1, capture.batchCount(), "one put is one batch")
			assert.Equal(t, tt.wantPrevKVs, capture.prevKVs(), "the event carries the key's previous state")
		})
	}
}

func TestService_PutKey_CreatedCarriesCreationTimestamp(t *testing.T) {
	t.Parallel()

	svc, m, _ := setupService(t)
	expectNamespacesRegistered(m)

	capture := &notifyCapture{}
	captureNotifications(m, capture)

	m.schemaValidator.EXPECT().
		Validate(gomock.Any(), "prod", "/a.json", "v", domain.FormatJSON).
		Return(nil)
	expectPassthroughTx(m, 1)
	m.kv.EXPECT().
		PutKey(gomock.Any(), "prod", "/a.json", []byte("v"), gomock.Any()).
		Return(nil, int64(1), nil)

	_, _, err := svc.PutKey(t.Context(), configuc.KVPutOp{Namespace: "prod", Path: "/a.json", Value: []byte("v")})
	require.NoError(t, err)

	created, _, _ := capture.snapshot()
	require.Len(t, created, 1)
	assert.False(t, created[0].CreatedAt.IsZero(), "a created config carries CreatedAt")
	assert.Equal(t, created[0].UpdatedAt, created[0].CreatedAt)
}

func TestService_PutKey_RegistersNamespace(t *testing.T) {
	t.Parallel()

	// " ünï 日本 ": spaces at the edges plus Latin and Han letters.
	unicodeNS := " ünï " + string([]rune{0x65e5, 0x672c}) + " "

	tests := []struct {
		name      string
		namespace string
		mockFunc  func(m mocks)
		wantErr   string
	}{
		{
			name:      "a registered namespace is left untouched",
			namespace: "prod",
			mockFunc: func(m mocks) {
				m.namespaceProvider.EXPECT().Get(gomock.Any(), "prod").Return(&domain.Namespace{Name: "prod"}, nil)
				m.kv.EXPECT().
					PutKey(gomock.Any(), "prod", "/a.json", []byte("v"), gomock.Any()).
					Return(nil, int64(1), nil)
			},
		},
		{
			name:      "the first write to an unknown namespace registers it",
			namespace: "stage",
			mockFunc: func(m mocks) {
				m.namespaceProvider.EXPECT().
					Get(gomock.Any(), "stage").
					Return(nil, fmt.Errorf("namespace stage: %w", storage.ErrResourceNotFound))
				m.namespaceProvider.EXPECT().
					Create(gomock.Any(), gomock.Any()).
					DoAndReturn(func(_ context.Context, ns *domain.Namespace) error {
						assert.Equal(t, "stage", ns.Name)
						assert.False(t, ns.Locked)
						assert.False(t, ns.CreatedAt.IsZero(), "a registered namespace carries CreatedAt")
						assert.Equal(t, ns.CreatedAt, ns.UpdatedAt)

						return nil
					})
				m.kv.EXPECT().
					PutKey(gomock.Any(), "stage", "/a.json", []byte("v"), gomock.Any()).
					Return(nil, int64(1), nil)
			},
		},
		{
			name:      "a non-canonical prefix is registered",
			namespace: "My_App",
			mockFunc: func(m mocks) {
				m.namespaceProvider.EXPECT().Get(gomock.Any(), "My_App").Return(nil, storage.ErrResourceNotFound)
				m.namespaceProvider.EXPECT().Create(gomock.Any(), namespaceNamed("My_App")).Return(nil)
				m.kv.EXPECT().
					PutKey(gomock.Any(), "My_App", "/a.json", []byte("v"), gomock.Any()).
					Return(nil, int64(1), nil)
			},
		},
		{
			name:      "a prefix with spaces and Unicode is registered byte for byte",
			namespace: unicodeNS,
			mockFunc: func(m mocks) {
				m.namespaceProvider.EXPECT().Get(gomock.Any(), unicodeNS).Return(nil, storage.ErrResourceNotFound)
				m.namespaceProvider.EXPECT().Create(gomock.Any(), namespaceNamed(unicodeNS)).Return(nil)
				m.kv.EXPECT().
					PutKey(gomock.Any(), unicodeNS, "/a.json", []byte("v"), gomock.Any()).
					Return(nil, int64(1), nil)
			},
		},
		{
			name:      "a wildcard prefix is written but never offered to the registry",
			namespace: "*",
			mockFunc: func(m mocks) {
				m.kv.EXPECT().
					PutKey(gomock.Any(), "*", "/a.json", []byte("v"), gomock.Any()).
					Return(nil, int64(1), nil)
			},
		},
		{
			name:      "a dot-dot prefix is written but never offered to the registry",
			namespace: "..",
			mockFunc: func(m mocks) {
				m.kv.EXPECT().
					PutKey(gomock.Any(), "..", "/a.json", []byte("v"), gomock.Any()).
					Return(nil, int64(1), nil)
			},
		},
		{
			name:      "an invalid UTF-8 prefix is written but never offered to the registry",
			namespace: "a\xffb",
			mockFunc: func(m mocks) {
				m.kv.EXPECT().
					PutKey(gomock.Any(), "a\xffb", "/a.json", []byte("v"), gomock.Any()).
					Return(nil, int64(1), nil)
			},
		},
		{
			name:      "a prefix the registry refuses as invalid is still written",
			namespace: "huge",
			mockFunc: func(m mocks) {
				m.namespaceProvider.EXPECT().Get(gomock.Any(), "huge").Return(nil, storage.ErrResourceNotFound)
				m.namespaceProvider.EXPECT().
					Create(gomock.Any(), namespaceNamed("huge")).
					Return(fmt.Errorf("create namespace: %w",
						domain.NewValidationError("name", "name must be at most 16384 bytes")))
				m.kv.EXPECT().
					PutKey(gomock.Any(), "huge", "/a.json", []byte("v"), gomock.Any()).
					Return(nil, int64(1), nil)
			},
		},
		{
			name:      "a registry read failure aborts before the key is written",
			namespace: "stage",
			mockFunc: func(m mocks) {
				m.namespaceProvider.EXPECT().Get(gomock.Any(), "stage").Return(nil, errors.New("db error"))
			},
			wantErr: "put key tx: get namespace: db error",
		},
		{
			name:      "a registration failure aborts before the key is written",
			namespace: "stage",
			mockFunc: func(m mocks) {
				m.namespaceProvider.EXPECT().Get(gomock.Any(), "stage").Return(nil, storage.ErrResourceNotFound)
				m.namespaceProvider.EXPECT().Create(gomock.Any(), gomock.Any()).Return(errors.New("db error"))
			},
			wantErr: "put key tx: register namespace: db error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)
			captureNotifications(m, &notifyCapture{})

			m.schemaValidator.EXPECT().
				Validate(gomock.Any(), tt.namespace, "/a.json", "v", domain.FormatJSON).
				Return(nil)
			expectPassthroughTx(m, 1)
			tt.mockFunc(m)

			_, _, err := svc.PutKey(t.Context(), configuc.KVPutOp{
				Namespace: tt.namespace, Path: "/a.json", Value: []byte("v"),
			})

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				return
			}
			require.NoError(t, err)
		})
	}
}

func TestService_DeleteRangeKeys(t *testing.T) {
	t.Parallel()

	full := func(path string, lease int64) *domain.KVPair {
		return &domain.KVPair{
			Namespace: "prod", Path: path, Value: []byte("v" + path),
			CreateRevision: 3, ModRevision: 5, Version: 2, Lease: lease,
		}
	}

	tests := []struct {
		name        string
		returnPrev  bool
		mockFunc    func(m mocks)
		wantErr     string
		wantDeleted []*domain.KVPair
		wantRev     int64
		wantEvents  []deletedEvent
		wantBatches int
		// wantPrevKVs is the PrevKV of each published event.
		wantPrevKVs []*domain.KVPair
	}{
		{
			name:       "every deleted pair is published in one batch",
			returnPrev: true,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.kv.EXPECT().
					DeleteRangeKeys(gomock.Any(), domaintest.NamespaceKeyRange("prod"), true).
					Return([]*domain.KVPair{full("/a.json", 0), full("/b.json", 0)}, int64(11), nil)
			},
			wantDeleted: []*domain.KVPair{full("/a.json", 0), full("/b.json", 0)},
			wantRev:     11,
			wantEvents: []deletedEvent{
				{path: "/a.json", namespace: "prod", revision: 11},
				{path: "/b.json", namespace: "prod", revision: 11},
			},
			wantBatches: 1,
			wantPrevKVs: []*domain.KVPair{full("/a.json", 0), full("/b.json", 0)},
		},
		{
			name:       "without returnPrev the caller gets key and lease, the events the full pairs",
			returnPrev: false,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.kv.EXPECT().
					DeleteRangeKeys(gomock.Any(), domaintest.NamespaceKeyRange("prod"), true).
					Return([]*domain.KVPair{full("/a.json", 5), full("/b.json", 0)}, int64(11), nil)
				m.leases.EXPECT().
					DetachKey(gomock.Any(), int64(5), domain.KeyRef{Namespace: "prod", Path: "/a.json"}).
					Return(nil)
			},
			wantDeleted: []*domain.KVPair{
				{Namespace: "prod", Path: "/a.json", Lease: 5},
				{Namespace: "prod", Path: "/b.json"},
			},
			wantRev: 11,
			wantEvents: []deletedEvent{
				{path: "/a.json", namespace: "prod", revision: 11},
				{path: "/b.json", namespace: "prod", revision: 11},
			},
			wantBatches: 1,
			wantPrevKVs: []*domain.KVPair{full("/a.json", 5), full("/b.json", 0)},
		},
		{
			name:       "nothing matched publishes nothing",
			returnPrev: true,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.kv.EXPECT().
					DeleteRangeKeys(gomock.Any(), domaintest.NamespaceKeyRange("prod"), true).
					Return(nil, int64(0), nil)
			},
			wantRev: 0,
		},
		{
			name:       "nothing matched without returnPrev publishes nothing",
			returnPrev: false,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.kv.EXPECT().
					DeleteRangeKeys(gomock.Any(), domaintest.NamespaceKeyRange("prod"), true).
					Return(nil, int64(0), nil)
			},
			wantRev: 0,
		},
		{
			name:       "storage error publishes nothing",
			returnPrev: true,
			mockFunc: func(m mocks) {
				expectPassthroughTx(m, 1)
				m.kv.EXPECT().
					DeleteRangeKeys(gomock.Any(), domaintest.NamespaceKeyRange("prod"), true).
					Return(nil, int64(0), errors.New("db error"))
			},
			wantErr: "delete range keys tx: delete range keys: db error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			svc, m, _ := setupService(t)

			capture := &notifyCapture{}
			captureNotifications(m, capture)
			tt.mockFunc(m)

			deleted, rev, err := svc.DeleteRangeKeys(
				t.Context(),
				domaintest.NamespaceKeyRange("prod"),
				tt.returnPrev,
			)

			if tt.wantErr != "" {
				require.ErrorContains(t, err, tt.wantErr)

				_, _, events := capture.snapshot()
				assert.Empty(t, events)

				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantDeleted, deleted)
			assert.Equal(t, tt.wantRev, rev)

			created, updated, events := capture.snapshot()
			assert.Empty(t, created)
			assert.Empty(t, updated)
			assert.Equal(t, tt.wantEvents, nilIfEmpty(events))
			assert.Equal(t, tt.wantBatches, capture.batchCount())
			assert.Equal(t, tt.wantPrevKVs, capture.prevKVs())
		})
	}
}

// nilIfEmpty normalises an unset capture to nil so a case that expects no
// notifications can leave its want field out.
func nilIfEmpty(events []deletedEvent) []deletedEvent {
	if len(events) == 0 {
		return nil
	}

	return events
}

// namespaceNamed matches a *domain.Namespace registration by its name, byte
// for byte; CreatedAt/UpdatedAt are set from the clock and not matched.
func namespaceNamed(name string) gomock.Matcher {
	return gomock.Cond(func(ns *domain.Namespace) bool {
		return ns != nil && ns.Name == name
	})
}
