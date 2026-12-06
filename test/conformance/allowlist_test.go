package conformance_test

import (
	_ "embed"
	"encoding/json"
)

// diffKind classifies an expected difference between etcd and Elara.
type diffKind string

const (
	// deliberate: Elara differs by design; the step passes and logs the
	// difference.
	deliberate diffKind = "deliberate"
	// gap: a product gap not yet fixed; the step is skipped with the reason,
	// so it shows up as SKIP in -v output. Once fixed, the difference
	// disappears and the step fails as stale until the entry is removed.
	gap diffKind = "gap"
)

type expectedDiff struct {
	kind   diffKind
	reason string
}

// pinnedJSON holds, for every allowlist entry, Elara's exact current answer
// at that step (the normalised observation). An entry only excuses that one
// answer: if Elara answers anything else, the step fails as "difference
// changed". Regenerate after an intended change with CONFORMANCE_GOLDEN (see
// conformance_test.go) and review the diff.
//
//go:embed testdata/pinned.json
var pinnedJSON []byte

// pinned maps an allowlist key to Elara's pinned answer.
var pinned = func() map[string]string {
	m := map[string]string{}
	if err := json.Unmarshal(pinnedJSON, &m); err != nil {
		panic("testdata/pinned.json: " + err.Error())
	}

	return m
}()

// Deliberate differences.
const (
	reasonAuthAPI = "etcd's Auth API is not applicable: Elara has its own auth model " +
		"(tokens, PATs, groups-only RBAC) and does not serve the etcd Auth service"
	reasonCompact = "Compact is a no-op: Elara keeps its full revision history, so reads " +
		"and watches at a 'compacted' revision still succeed"
	reasonSynthetic = "Maintenance Status / Cluster MemberList are synthetic: a single-node " +
		"server without raft reports a fixed version, no db size and no peer URLs"
	reasonNamespace = "keys must name a namespace (/{ns}/{path}): a key without a leading " +
		"'/' namespace segment is rejected (Range/Put InvalidArgument, Watch canceled)"
	reasonLeaseTTL = "a non-positive lease TTL is rejected with ErrGRPCInvalidLeaseTTL " +
		"instead of being clamped to the minimum TTL"
	reasonMinTTL = "the minimum lease TTL is a server setting: etcd derives 2s from its " +
		"election timeout and clamps up to it, the Elara harness configures 1s"
)

// Known product gaps.
const (
	gapWatchPrevKv = "watch prev_kv is not applied: events carry no prev_kv even when " +
		"the watch asked for it (live and replayed)"
	gapProgressNotify = "ProgressNotify is not applied: a watch created with " +
		"progress_notify never receives periodic progress responses"
	gapFutureRev = "a Range at a revision above the current one returns the current " +
		"data instead of ErrFutureRev"
	gapReplayCreateRev = "events replayed from history (start_revision) carry " +
		"create_revision 0 instead of the key's create revision"
	gapWatchFutureRev = "a watch whose start_revision is above the current revision " +
		"delivers every event from now on instead of only events at or after start_revision"
	gapWatchSameRevision = "a watch delivers only the first event of a revision: the " +
		"watcher's dedup ('rev <= lastSent' in WatchServer.forwardEvent) drops the other " +
		"keys of a multi-key DeleteRange or lease revoke, which share one revision"
	gapHistoryRead = "a Range at a past revision reports the key's current version (and, " +
		"when other keys changed in between, a wrong mod_revision) instead of the values " +
		"at that revision"
	gapCountLimit = "Range count is the number of keys returned after limit/filters; " +
		"etcd's count is the total in the range, before limit and min/max revision " +
		"filters (with count_only and a limit Elara also sets more=true)"
	gapIgnoreValue = "Put ignore_value is not implemented (Unimplemented) instead of " +
		"keeping the stored value, or ErrKeyNotFound for a missing key"
	gapIgnoreLease = "Put ignore_lease on a missing key fails with codes.Internal and an " +
		"internal message instead of ErrKeyNotFound"
	gapNamespaceOnlyKey = "a Put to a key that is only a namespace ('/conf') succeeds but " +
		"the key is stored and returned as '/conf/'"
	gapKeysOnlySort = "keys_only with sort by value sorts as if every value were empty " +
		"(key order) instead of by the stored values"
	gapLeaseNotFound = "a Put (or Txn put) with an unknown lease fails with codes.Internal " +
		"and an internal message instead of ErrLeaseNotFound"
	gapLeaseCompare = "a Txn compare on LeaseValue never succeeds: '= <lease>' on a " +
		"leased key and '= 0' on an unleased or missing key are false"
	gapMissingValueCompare = "a Txn compare Value(missing key) = \"\" succeeds; etcd treats " +
		"a value compare on a missing key as false"
	gapTxnRevision = "a Txn spends one revision per write op instead of one revision for " +
		"the whole transaction: ops get different mod revisions, the header reports the " +
		"last one, and watchers see one response per op"
	gapNestedTxnHeader = "a nested txn response carries a header where etcd sends an " +
		"empty one"
	gapTxnDuplicateKey = "a Txn writing the same key twice (put+put or put+delete) is " +
		"applied instead of rejected with ErrDuplicateKey"
	gapWatchIDs = "watch IDs on a stream start at 1; etcd starts at 0 (harmless for " +
		"clientv3, visible to raw clients)"
	gapCancelUnknown = "canceling an unknown watch ID gets a canceled response; etcd " +
		"sends nothing"
	gapFragment = "watch fragment is not applied: a response over the size limit is not " +
		"split into fragment responses"
	gapNsOrder = "a range spanning sibling namespaces is ordered by (namespace, path) " +
		"instead of by key bytes: '/ns/a' sorts before '/ns-x/a' although '-' < '/'"
	gapNsRange = "a range whose bounds lie in different namespaces covers the wrong keys: " +
		"keys of namespaces between the bounds in byte order are missed ('/ns/' inside " +
		"['/ns-x/', '/ns0/')) and keys outside the bounds are included ('/ns-x/*' in " +
		"['/ns/x', '/ns0/'))"
	gapNsDelete = "a DeleteRange whose bounds lie in different namespaces deletes nothing " +
		"(['/ns-x/b', '/ns/b') must delete /ns-x/b and /ns/a)"
	gapNsFollowUp = "follows from the cross-namespace DeleteRange gap: the keys it failed " +
		"to delete are still there, and the later revisions shift by one"
)

func entries(kind diffKind, reason string, keys ...string) map[string]expectedDiff {
	m := make(map[string]expectedDiff, len(keys))
	for _, k := range keys {
		m[k] = expectedDiff{kind: kind, reason: reason}
	}

	return m
}

// allowlist maps "scenario/step" (optionally "<server>:scenario/step" for one
// Elara variant) to the difference expected at that step. Every entry's
// Elara answer is pinned in testdata/pinned.json. Any difference not listed
// fails the suite; any listed difference that does not occur, or occurs with
// a different Elara answer, fails it too.
var allowlist = func() map[string]expectedDiff {
	groups := []map[string]expectedDiff{
		// --- Deliberate differences ----------------------------------------
		entries(deliberate, reasonAuthAPI, "auth_api/auth_status", "auth_api/user_list"),
		entries(deliberate, reasonCompact,
			"compact/get_compacted_rev", "compact/get_compacted_rev.count", "compact/get_compacted_rev.revs",
			"compact/watch_from_compacted_rev_events", "compact/watch_from_compacted_rev_events.revs"),
		entries(deliberate, reasonSynthetic, "maintenance/status", "maintenance/member_list"),
		entries(deliberate, reasonNamespace,
			"kv_relative_key/put", "kv_relative_key/put.revs",
			"kv_relative_key/get", "kv_relative_key/get.count", "kv_relative_key/get.revs",
			"watch_invalid_keys/no_leading_slash", "watch_invalid_keys/no_leading_slash.revs",
			"watch_invalid_keys/empty_key", "watch_invalid_keys/empty_key.revs"),
		entries(deliberate, reasonLeaseTTL, "lease_errors/grant_zero_ttl", "lease_errors/grant_negative_ttl"),
		entries(deliberate, reasonMinTTL, "lease_errors/grant_below_min_ttl"),

		// --- Known product gaps ----------------------------------------------
		entries(gap, gapWatchPrevKv,
			"watch_prev_kv/events", "watch_prev_kv/events.revs",
			"lease_expiry/events", "lease_expiry/events.revs"),
		entries(gap, gapWatchPrevKv+"; "+gapReplayCreateRev,
			"watch_start_revision_prev_kv/events", "watch_start_revision_prev_kv/events.revs"),
		entries(gap, gapWatchPrevKv+"; "+gapWatchSameRevision,
			"lease_revoke_watch/events", "lease_revoke_watch/events.revs"),
		entries(gap, gapProgressNotify, "watch_progress_notify/progress", "watch_progress_notify/progress.revs"),
		entries(gap, gapFutureRev,
			"kv_history/future_rev", "kv_history/future_rev.count", "kv_history/future_rev.revs"),
		entries(gap, gapReplayCreateRev,
			"watch_start_revision/events.revs", "watch_start_revision_filter/events_nodelete.revs"),
		entries(gap, gapWatchFutureRev, "watch_future_revision/events", "watch_future_revision/events.revs"),
		entries(gap, gapWatchSameRevision,
			"watch_delete_range/events", "watch_delete_range/events.revs",
			"ns_watches/events_a", "ns_watches/events_a.revs"),
		entries(gap, gapHistoryRead,
			"kv_history/at_rev_before_overwrite", "kv_history/at_rev_before_overwrite.revs",
			"kv_history/prefix_at_rev", "compact/get_at_compact_rev",
			"kv_top_options/rev_sort_limit", "kv_top_options/rev_sort_limit.revs"),
		entries(gap, gapCountLimit,
			"kv_sort_limit/limit.count", "kv_count_keys_only/count_only_limit.count",
			"kv_revision_filters/min_mod_rev.count", "kv_revision_filters/max_mod_rev.count",
			"kv_revision_filters/min_create_rev.count", "kv_revision_filters/max_create_rev.count",
			"kv_top_options/first_key.count"),
		entries(gap, gapIgnoreValue,
			"kv_ignore_value/missing_key", "kv_ignore_value/existing_key", "kv_ignore_value/existing_key.revs",
			"kv_ignore_value/after", "kv_ignore_value/after.revs"),
		entries(gap, gapIgnoreLease, "kv_ignore_lease/missing_key"),
		entries(gap, gapNamespaceOnlyKey, "kv_key_shapes/namespace_only_get"),
		entries(
			gap,
			gapKeysOnlySort,
			"kv_top_options/keys_only_limit_sort",
			"kv_top_options/keys_only_limit_sort.revs",
		),
		entries(gap, gapLeaseNotFound, "lease_errors/put_missing_lease", "txn_errors/missing_lease_put"),
		entries(gap, gapLeaseCompare,
			"txn_compares/lease_equal", "txn_compares/lease_equal.count", "txn_compares/lease_equal.revs",
			"txn_compares/lease_zero_unleased_key", "txn_compares/lease_zero_unleased_key.count",
			"txn_compares/lease_zero_unleased_key.revs",
			"txn_compares/missing_lease_zero", "txn_compares/missing_lease_zero.count",
			"txn_compares/missing_lease_zero.revs"),
		entries(gap, gapMissingValueCompare,
			"txn_compares/missing_value_equal_empty", "txn_compares/missing_value_equal_empty.count",
			"txn_compares/missing_value_equal_empty.revs"),
		entries(gap, gapTxnRevision,
			"txn_multi_op/multi_op.revs", "txn_multi_op/after_multi_op.revs", "txn_multi_op/after_nested.revs",
			"watch_txn/txn.revs", "watch_txn/events", "watch_txn/events.revs"),
		entries(gap, gapTxnRevision+"; "+gapNestedTxnHeader, "txn_multi_op/nested_txn.revs"),
		entries(gap, gapNestedTxnHeader, "txn_compares/nested_txn_failure_branch.revs"),
		entries(gap, gapTxnDuplicateKey,
			"txn_errors/duplicate_put", "txn_errors/duplicate_put.revs",
			"txn_errors/put_and_delete_same_key", "txn_errors/put_and_delete_same_key.revs"),
		entries(gap, gapWatchIDs,
			"watch_raw_cancel/create_a.ids", "watch_raw_cancel/create_b.ids", "watch_raw_cancel/cancel_a.ids",
			"watch_raw_cancel/after_cancel.ids", "watch_raw_fragment/create.ids", "watch_raw_fragment/events.ids"),
		entries(gap, gapCancelUnknown+"; "+gapWatchIDs,
			"watch_raw_cancel/cancel_unknown_then_create", "watch_raw_cancel/cancel_unknown_then_create.ids",
			"watch_raw_cancel/cancel_unknown_then_create.revs"),
		entries(gap, gapFragment+"; "+gapWatchSameRevision+"; "+gapWatchPrevKv,
			"watch_raw_fragment/events", "watch_raw_fragment/events.revs"),
		entries(gap, gapNsOrder,
			"ns_ranges/bare_prefix", "ns_ranges/bare_prefix.revs",
			"ns_ranges/from_bare_key", "ns_ranges/from_bare_key.revs"),
		entries(gap, gapNsRange,
			"ns_ranges/cross_namespace", "ns_ranges/cross_namespace.count", "ns_ranges/cross_namespace.revs",
			"ns_ranges/sibling_to_sibling", "ns_ranges/sibling_to_sibling.count", "ns_ranges/sibling_to_sibling.revs",
			"ns_ranges/inside_to_next_namespace", "ns_ranges/inside_to_next_namespace.count",
			"ns_ranges/inside_to_next_namespace.revs"),
		entries(gap, gapNsDelete, "ns_delete_ranges/cross_namespace", "ns_delete_ranges/cross_namespace.revs"),
		entries(gap, gapNsFollowUp+"; "+gapNsOrder,
			"ns_delete_ranges/after_cross", "ns_delete_ranges/after_cross.count", "ns_delete_ranges/after_cross.revs",
			"ns_delete_ranges/after_bare_prefix", "ns_delete_ranges/after_bare_prefix.count",
			"ns_delete_ranges/after_bare_prefix.revs", "ns_delete_ranges/bare_prefix.revs",
			"ns_delete_ranges/slash_prefix", "ns_delete_ranges/slash_prefix.revs",
			"ns_delete_ranges/after_slash_prefix", "ns_delete_ranges/after_slash_prefix.count",
			"ns_delete_ranges/after_slash_prefix.revs"),
	}

	out := map[string]expectedDiff{}

	for _, g := range groups {
		for k, v := range g {
			if _, dup := out[k]; dup {
				panic("duplicate allowlist entry " + k)
			}

			out[k] = v
		}
	}

	return out
}()
