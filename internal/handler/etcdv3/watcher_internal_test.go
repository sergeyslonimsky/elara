package etcdv3

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.etcd.io/etcd/api/v3/etcdserverpb"

	"github.com/sergeyslonimsky/elara/internal/authctx"
	"github.com/sergeyslonimsky/elara/internal/domain"
	"github.com/sergeyslonimsky/elara/internal/domain/domaintest"
	"github.com/sergeyslonimsky/elara/internal/service/authz/etcdauthz"
	"github.com/sergeyslonimsky/elara/internal/service/authz/tokenscope"
)

// makeWatcher constructs a watcher whose filter fields are derived from
// (key, rangeEnd) using the same logic as createWatcher. This lets us test the
// matchers in isolation with realistic input. Its caller is the auth-disabled
// principal, so only the range filters.
func makeWatcher(t *testing.T, key, rangeEnd []byte) *watcher {
	t.Helper()

	return makeWatcherWithPrincipal(t, key, rangeEnd, domain.AuthDisabledPrincipal())
}

// makeWatcherWithPrincipal builds a watcher scoped to principal through the
// production authorizer — mirrors what createWatcher does.
func makeWatcherWithPrincipal(t *testing.T, key, rangeEnd []byte, principal *domain.Principal) *watcher {
	t.Helper()

	keys, ok := parseKeyRange(key, rangeEnd)
	if !ok {
		t.Fatalf("invalid key/rangeEnd: %q / %q", key, rangeEnd)
	}

	s := &WatchServer{authz: etcdauthz.New(tokenscope.New(), nil)}

	return &watcher{keys: keys, readable: s.readScope(authctx.WithPrincipal(t.Context(), principal))}
}

// matchesKey, matchesEvent and matchesRecord answer as booleans for the
// tables below, which never expect the authorizer to fail.
func (w *watcher) matchesKey(namespace, path string) bool {
	return mustMatch(w.matchKey(domain.KeyRef{Namespace: namespace, Path: path}))
}

func (w *watcher) matchesEvent(ev domain.WatchEvent) bool {
	return mustMatch(w.matchEvent(ev))
}

func (w *watcher) matchesRecord(rec *domain.RevisionRecord) bool {
	return mustMatch(w.matchRecord(rec))
}

func mustMatch(matched bool, err error) bool {
	if err != nil {
		panic(err)
	}

	return matched
}

func TestWatcher_MatchesKey_DeniedByScopedClaims(t *testing.T) {
	t.Parallel()

	// Boundary namespaces "a" and "z" are in scope; "m" lies between them in
	// the byte range but was never granted — matchesKey must still reject it.
	claims := tokenPrincipal(domain.RoleReader, "a", "z")
	w := makeWatcherWithPrincipal(t, []byte("/a/x"), []byte("/z/y"), claims)

	assert.True(t, w.matchesKey("a", "/x"), "in-scope start namespace still matches")
	assert.True(t, w.matchesKey("z", "/a"), "in-scope end namespace still matches")
	assert.False(t, w.matchesKey("m", "/anything"), "in-range but out-of-scope namespace is denied")
}

func TestWatcher_MatchesKey_ScanAll_WildcardClaimsStillMatchAll(t *testing.T) {
	t.Parallel()

	claims := tokenPrincipal(domain.RoleReader, "*")
	w := makeWatcherWithPrincipal(t, []byte("/a/"), []byte{0}, claims)

	assert.True(t, w.matchesKey("default", "/any"))
	assert.True(t, w.matchesKey("prod", "/services/api"))
}

func TestWatcher_MatchesKey_ScanAll_ScopedClaimsDenyOtherNamespaces(t *testing.T) {
	t.Parallel()

	// scanAll watchers are only ever created for wildcard tokens (checkWatchAccess
	// rejects the rest at creation time); this exercises the defense-in-depth
	// path directly, independent of that creation-time gate.
	claims := tokenPrincipal(domain.RoleReader, "prod")
	w := makeWatcherWithPrincipal(t, []byte("/a/"), []byte{0}, claims)

	assert.True(t, w.matchesKey("prod", "/any"), "scoped namespace still matches")
	assert.False(t, w.matchesKey("staging", "/any"), "out-of-scope namespace denied despite scanAll")
}

func TestWatcher_MatchesKey_AuthDisabledAllowsAll(t *testing.T) {
	t.Parallel()

	w := makeWatcherWithPrincipal(
		t,
		[]byte("/a/x"),
		[]byte("/z/y"),
		&domain.Principal{Kind: domain.PrincipalAuthDisabled},
	)

	assert.True(t, w.matchesKey("m", "/anything"), "auth disabled — no namespace restriction")
}

func TestWatcher_MatchKey_NoPrincipalIsAnAuthorizationFailure(t *testing.T) {
	t.Parallel()

	w := makeWatcherWithPrincipal(t, []byte("/a/x"), []byte("/z/y"), nil)

	matched, err := w.matchKey(domain.KeyRef{Namespace: "m", Path: "/anything"})
	assert.False(t, matched, "an unauthenticated stream sees nothing")

	var authzErr *watchAuthzError
	require.ErrorAs(t, err, &authzErr, "and the failure ends the watch rather than dropping events")
}

func TestWatcher_MatchKey_WithoutReadScopeFailsClosed(t *testing.T) {
	t.Parallel()

	w := &watcher{keys: domaintest.FullKeyRange()}

	matched, err := w.matchKey(domain.KeyRef{Namespace: "m", Path: "/x"})
	assert.False(t, matched)
	require.ErrorIs(t, err, errNoReadScope)
}

func TestWatcher_MatchKey_OutOfRangeNeverAsksTheAuthorizer(t *testing.T) {
	t.Parallel()

	w := makeWatcher(t, []byte("/a/x"), nil)
	w.readable = func(domain.KeyRef) error { panic("authorizer asked about a key outside the range") }

	matched, err := w.matchKey(domain.KeyRef{Namespace: "b", Path: "/x"})
	require.NoError(t, err)
	assert.False(t, matched)
}

func TestWatcher_MatchesKey_SingleKey(t *testing.T) {
	t.Parallel()

	w := makeWatcher(t, []byte("/default/foo.json"), nil)

	assert.True(t, w.matchesKey("default", "/foo.json"), "exact hit")
	assert.False(t, w.matchesKey("default", "/foo.json.bak"), "suffix must not match")
	assert.False(t, w.matchesKey("default", "/foo.jsonx"), "different path")
	assert.False(t, w.matchesKey("default", "/other.json"), "different path")
	assert.False(t, w.matchesKey("prod", "/foo.json"), "different namespace")
}

func TestWatcher_MatchesKey_Prefix_SameNamespace(t *testing.T) {
	t.Parallel()

	// clientv3 WithPrefix("/default/") increments the last byte: rangeEnd = "/default0".
	w := makeWatcher(t, []byte("/default/"), []byte("/default0"))

	assert.True(t, w.matchesKey("default", "/foo.json"))
	assert.True(t, w.matchesKey("default", "/sub/nested.yaml"))
	assert.True(t, w.matchesKey("default", "/"), "root path within namespace")
	assert.False(t, w.matchesKey("prod", "/foo.json"), "different namespace")
	assert.False(t, w.matchesKey("other", "/x"), "lexically outside range")
}

func TestWatcher_MatchesKey_ScanAll(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		key       []byte
		rangeEnd  []byte
		namespace string
		path      string
		want      bool
	}{
		{
			// clientv3 Watch("", WithPrefix()) / WithFromKey(): key="\x00", range_end="\x00".
			name:      "full keyspace matches any namespace",
			key:       []byte{0},
			rangeEnd:  []byte{0},
			namespace: "default",
			path:      "/any",
			want:      true,
		},
		{
			name:      "full keyspace matches lowest namespace",
			key:       []byte{0},
			rangeEnd:  []byte{0},
			namespace: "a",
			path:      "/",
			want:      true,
		},
		{
			// clientv3 Watch("/", WithPrefix()): key="/", range_end="0".
			name:      "slash prefix matches any namespace",
			key:       []byte("/"),
			rangeEnd:  []byte("0"),
			namespace: "prod",
			path:      "/services/api",
			want:      true,
		},
		{
			name:      "from-key rejects key below start",
			key:       []byte("/m/"),
			rangeEnd:  []byte{0},
			namespace: "a",
			path:      "/x",
			want:      false,
		},
		{
			name:      "from-key rejects key just below start in same namespace prefix",
			key:       []byte("/m/b"),
			rangeEnd:  []byte{0},
			namespace: "m",
			path:      "/a",
			want:      false,
		},
		{
			name:      "from-key accepts start key itself",
			key:       []byte("/m/b"),
			rangeEnd:  []byte{0},
			namespace: "m",
			path:      "/b",
			want:      true,
		},
		{
			name:      "from-key accepts key in start namespace",
			key:       []byte("/m/"),
			rangeEnd:  []byte{0},
			namespace: "m",
			path:      "/a",
			want:      true,
		},
		{
			name:      "from-key accepts key above start",
			key:       []byte("/m/"),
			rangeEnd:  []byte{0},
			namespace: "z",
			path:      "/y",
			want:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := makeWatcher(t, tt.key, tt.rangeEnd)

			assert.Equal(t, tt.want, w.matchesKey(tt.namespace, tt.path))
		})
	}
}

func TestWatcher_MatchesKey_CrossNamespace(t *testing.T) {
	t.Parallel()

	// Range spanning namespaces: /a/x to /z/y
	w := makeWatcher(t, []byte("/a/x"), []byte("/z/y"))

	// In range
	assert.True(t, w.matchesKey("a", "/x"), "start key")
	assert.True(t, w.matchesKey("a", "/y"), "past start within ns a")
	assert.True(t, w.matchesKey("m", "/anything"), "middle namespace")
	assert.True(t, w.matchesKey("z", "/a"), "just before end in ns z")

	// Outside
	assert.False(t, w.matchesKey("a", "/w"), "before start")
	assert.False(t, w.matchesKey("z", "/y"), "at end (exclusive)")
	assert.False(t, w.matchesKey("z", "/z"), "past end")
}

func TestWatcher_MatchesKey_BoundedRangeSameNamespace(t *testing.T) {
	t.Parallel()

	// Range /ns/b to /ns/m — strictly within one namespace.
	w := makeWatcher(t, []byte("/ns/b"), []byte("/ns/m"))

	assert.True(t, w.matchesKey("ns", "/b"), "start (inclusive)")
	assert.True(t, w.matchesKey("ns", "/c/nested"))
	assert.True(t, w.matchesKey("ns", "/l"))
	assert.False(t, w.matchesKey("ns", "/a"), "before start")
	assert.False(t, w.matchesKey("ns", "/m"), "at end (exclusive)")
	assert.False(t, w.matchesKey("ns", "/z"), "past end")
	assert.False(t, w.matchesKey("other", "/c"), "different namespace outside range")
}

func TestWatcher_MatchesEvent_MatchesRecord_Delegation(t *testing.T) {
	t.Parallel()

	// Ensure the two wrappers delegate correctly.
	w := makeWatcher(t, []byte("/default/"), []byte("/default0"))

	ev := domain.WatchEvent{Namespace: "default", Path: "/foo"}
	assert.True(t, w.matchesEvent(ev))

	rec := &domain.RevisionRecord{Key: domain.KeyRef{Namespace: "default", Path: "/foo"}}
	assert.True(t, w.matchesRecord(rec))

	evMiss := domain.WatchEvent{Namespace: "prod", Path: "/foo"}
	assert.False(t, w.matchesEvent(evMiss))

	recMiss := &domain.RevisionRecord{Key: domain.KeyRef{Namespace: "prod", Path: "/foo"}}
	assert.False(t, w.matchesRecord(recMiss))
}

func TestWatcher_MatchesKey_EdgeCases(t *testing.T) {
	t.Parallel()

	// Single-key watch at namespace-root: "/default"
	w := makeWatcher(t, []byte("/default"), nil)
	assert.True(t, w.matchesKey("default", "/"), "singleKey exact match at root")
	assert.False(t, w.matchesKey("default", "/foo"))

	// Prefix range on root of namespace — should cover every path in that ns
	w2 := makeWatcher(t, []byte("/default/"), []byte("/default0"))
	assert.True(t, w2.matchesKey("default", "/"))
	assert.True(t, w2.matchesKey("default", "/a/deep/nested/thing"))
}

func TestWatcher_Matches_UsesRevisionSemantics(t *testing.T) {
	t.Parallel()

	// Regression guard: a past bug used HasPrefix for single-key, causing /foo to match /foo.json.
	w := makeWatcher(t, []byte("/ns/foo"), nil)
	assert.False(t, w.matchesKey("ns", "/foo.json"), "must not prefix-match for single-key")
	assert.False(t, w.matchesKey("ns", "/foobar"))
	assert.True(t, w.matchesKey("ns", "/foo"))
}

func TestWatcher_MatchesEvent_IgnoresTimestampAndConfig(t *testing.T) {
	t.Parallel()

	// matchesEvent must only consider namespace + path; other fields are irrelevant.
	w := makeWatcher(t, []byte("/default/foo"), nil)

	ev := domain.WatchEvent{
		Type:      domain.EventTypeDeleted,
		Namespace: "default",
		Path:      "/foo",
		Revision:  42,
		Config:    nil,
		Timestamp: time.Unix(0, 0),
	}
	assert.True(t, w.matchesEvent(ev))
}

// TestWatcher_MatchesByFilterType covers the NOPUT / NODELETE drop flags on
// both the live (matchesEvent) and the replay (matchesRecord) path. Created
// and updated are both PUTs on the wire, so NOPUT drops both of them.
func TestWatcher_MatchesByFilterType(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name      string
		noPut     bool
		noDelete  bool
		eventType domain.EventType
		path      string
		want      bool
	}{
		{name: "no filter, created", eventType: domain.EventTypeCreated, path: "/foo", want: true},
		{name: "no filter, updated", eventType: domain.EventTypeUpdated, path: "/foo", want: true},
		{name: "no filter, deleted", eventType: domain.EventTypeDeleted, path: "/foo", want: true},
		{name: "NOPUT, created", noPut: true, eventType: domain.EventTypeCreated, path: "/foo", want: false},
		{name: "NOPUT, updated", noPut: true, eventType: domain.EventTypeUpdated, path: "/foo", want: false},
		{name: "NOPUT, deleted", noPut: true, eventType: domain.EventTypeDeleted, path: "/foo", want: true},
		{
			name: "NODELETE, created", noDelete: true,
			eventType: domain.EventTypeCreated, path: "/foo", want: true,
		},
		{
			name: "NODELETE, updated", noDelete: true,
			eventType: domain.EventTypeUpdated, path: "/foo", want: true,
		},
		{
			name: "NODELETE, deleted", noDelete: true,
			eventType: domain.EventTypeDeleted, path: "/foo", want: false,
		},
		{
			name: "both, created", noPut: true, noDelete: true,
			eventType: domain.EventTypeCreated, path: "/foo", want: false,
		},
		{
			name: "both, updated", noPut: true, noDelete: true,
			eventType: domain.EventTypeUpdated, path: "/foo", want: false,
		},
		{
			name: "both, deleted", noPut: true, noDelete: true,
			eventType: domain.EventTypeDeleted, path: "/foo", want: false,
		},
		{
			name: "accepted type, key out of range", noDelete: true,
			eventType: domain.EventTypeCreated, path: "/bar", want: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			w := makeWatcher(t, []byte("/default/foo"), nil)
			w.noPut = tt.noPut
			w.noDelete = tt.noDelete

			ev := domain.WatchEvent{Type: tt.eventType, Namespace: "default", Path: tt.path, Revision: 7}
			rec := &domain.RevisionRecord{
				Key:     domain.KeyRef{Namespace: "default", Path: tt.path},
				Rev:     domain.Revision{Main: 7},
				Deleted: tt.eventType == domain.EventTypeDeleted,
			}

			assert.Equal(t, tt.want, w.matchesEvent(ev), "matchesEvent")
			assert.Equal(t, tt.want, w.matchesRecord(rec), "matchesRecord")
		})
	}
}

func TestWatchFilters(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name         string
		filters      []etcdserverpb.WatchCreateRequest_FilterType
		wantNoPut    bool
		wantNoDelete bool
	}{
		{name: "nil"},
		{name: "empty", filters: []etcdserverpb.WatchCreateRequest_FilterType{}},
		{
			name:      "NOPUT",
			filters:   []etcdserverpb.WatchCreateRequest_FilterType{etcdserverpb.WatchCreateRequest_NOPUT},
			wantNoPut: true,
		},
		{
			name:         "NODELETE",
			filters:      []etcdserverpb.WatchCreateRequest_FilterType{etcdserverpb.WatchCreateRequest_NODELETE},
			wantNoDelete: true,
		},
		{
			name: "both",
			filters: []etcdserverpb.WatchCreateRequest_FilterType{
				etcdserverpb.WatchCreateRequest_NODELETE,
				etcdserverpb.WatchCreateRequest_NOPUT,
			},
			wantNoPut:    true,
			wantNoDelete: true,
		},
		{
			name: "duplicates",
			filters: []etcdserverpb.WatchCreateRequest_FilterType{
				etcdserverpb.WatchCreateRequest_NOPUT,
				etcdserverpb.WatchCreateRequest_NOPUT,
			},
			wantNoPut: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			noPut, noDelete := watchFilters(tt.filters)

			assert.Equal(t, tt.wantNoPut, noPut, "noPut")
			assert.Equal(t, tt.wantNoDelete, noDelete, "noDelete")
		})
	}
}

func TestCommonPathPrefix(t *testing.T) {
	t.Parallel()

	tests := []struct {
		a, b string
		want string
	}{
		{"/services/api/v1", "/services/api/v2", "/services/api/v"},
		{"/foo", "/bar", "/"},
		{"/", "/foo", "/"},
		{"/same", "/same", "/same"},
		{"", "/foo", ""},
		{"/foo", "", ""},
		{"/a/b/c", "/a/b/d", "/a/b/"},
		{"/a/b", "/a/b/c", "/a/b"},
	}

	for _, tc := range tests {
		got := commonPathPrefix(tc.a, tc.b)
		assert.Equal(t, tc.want, got, "commonPathPrefix(%q, %q)", tc.a, tc.b)
	}
}
