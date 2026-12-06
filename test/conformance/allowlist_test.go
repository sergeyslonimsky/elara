package conformance_test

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

// Reasons shared by several steps.
const (
	reasonAuthAPI = "etcd's Auth API is not applicable: Elara has its own auth model " +
		"(tokens, PATs, groups-only RBAC) and does not serve the etcd Auth service"
	reasonCompact = "Compact is a no-op: Elara keeps its full revision history, " +
		"so reads and watches at a 'compacted' revision still succeed"
	reasonSynthetic = "Maintenance Status / Cluster MemberList are synthetic: a single-node " +
		"server without raft reports a fixed version, no db size and no peer URLs"
	reasonNamespace = "keys must name a namespace (/{ns}/{path}): a key without a " +
		"leading '/' namespace segment is rejected"
	reasonLeaseTTL = "a non-positive lease TTL is rejected with ErrGRPCInvalidLeaseTTL " +
		"instead of being clamped to the minimum TTL"

	gapWatchPrevKv = "watch PrevKv is not applied: events carry no prev_kv " +
		"even when the watch asked for it"
	gapReplayCreateRev = "events replayed from history (StartRevision) carry " +
		"create_revision 0 instead of the key's create revision"
	gapHistoryRead = "a Range at a past revision reports the key's current version " +
		"(and, when other keys changed in between, a wrong mod_revision) instead of the " +
		"values at that revision"
	gapCountLimit = "Range count is the number of keys returned after limit/filters; " +
		"etcd's count is the total number of keys in the range, before limit and " +
		"min/max revision filters"
	gapIgnoreValue = "Put ignore_value is not implemented (Unimplemented) instead of " +
		"keeping the stored value, or ErrKeyNotFound for a missing key"
	gapLeaseNotFound = "a Put with an unknown lease fails with codes.Internal and an " +
		"internal message instead of ErrLeaseNotFound"
	gapTxnRevision = "a Txn spends one revision per write op instead of one revision " +
		"for the whole transaction, so ops in one txn get different mod revisions and " +
		"the header reports the last one"
	gapTxnDuplicateKey = "a Txn writing the same key twice (put+put or put+delete) is " +
		"applied instead of rejected with ErrDuplicateKey"
	gapWatchSameRevision = "a watch delivers only the first event of a revision: the " +
		"watcher's dedup ('rev <= lastSent') drops the other keys of a multi-key " +
		"DeleteRange, which all share one revision"
)

// allowlist maps "scenario/step" to the difference expected at that step.
// Any difference not listed here fails the suite; any listed difference that
// does not occur fails it too.
var allowlist = map[string]expectedDiff{
	// --- Deliberate differences -------------------------------------------

	"auth_api/auth_status": {deliberate, reasonAuthAPI},
	"auth_api/user_list":   {deliberate, reasonAuthAPI},

	"compact/get_compacted_rev": {deliberate, reasonCompact},
	// Also shows gapReplayCreateRev in the replayed events.
	"compact/watch_from_compacted_rev_events": {deliberate, reasonCompact},

	"maintenance/status":      {deliberate, reasonSynthetic},
	"maintenance/member_list": {deliberate, reasonSynthetic},

	"kv_relative_key/put":                 {deliberate, reasonNamespace},
	"kv_relative_key/get":                 {deliberate, reasonNamespace},
	"watch_invalid_keys/no_leading_slash": {deliberate, reasonNamespace},
	"watch_invalid_keys/empty_key":        {deliberate, reasonNamespace},

	"lease_errors/grant_zero_ttl":     {deliberate, reasonLeaseTTL},
	"lease_errors/grant_negative_ttl": {deliberate, reasonLeaseTTL},
	"lease_errors/grant_below_min_ttl": {deliberate, "the minimum lease TTL is a server " +
		"setting: etcd derives 2s from its election timeout and clamps up to it, the " +
		"Elara harness configures 1s"},

	// --- Known product gaps --------------------------------------------------

	"watch_prev_kv/events":                {gap, gapWatchPrevKv},
	"watch_start_revision_prev_kv/replay": {gap, gapWatchPrevKv + "; " + gapReplayCreateRev},
	"watch_progress_notify/window": {gap, "ProgressNotify is not applied: a watch " +
		"created with progress_notify never receives periodic progress responses"},
	"kv_history/future_rev": {gap, "a Range at a revision above the current one returns " +
		"the current data instead of ErrFutureRev"},

	"watch_start_revision/replay": {gap, gapReplayCreateRev},
	"watch_future_revision/events": {gap, "a watch with a start revision above the " +
		"current revision delivers every event from now on instead of only events at " +
		"or after start_revision"},

	"watch_delete_range/events": {gap, gapWatchSameRevision},
	"watch_prefix/events":       {gap, gapWatchSameRevision},

	"kv_history/at_rev_before_overwrite": {gap, gapHistoryRead},
	"kv_history/prefix_at_rev":           {gap, gapHistoryRead},
	"compact/get_at_compact_rev":         {gap, gapHistoryRead},

	"kv_sort_limit/limit":                 {gap, gapCountLimit},
	"kv_count_keys_only/count_only_limit": {gap, gapCountLimit + "; with count_only it also sets more=true"},
	"kv_revision_filters/min_mod_rev":     {gap, gapCountLimit},
	"kv_revision_filters/max_mod_rev":     {gap, gapCountLimit},
	"kv_revision_filters/min_create_rev":  {gap, gapCountLimit},
	"kv_revision_filters/max_create_rev":  {gap, gapCountLimit},

	"kv_ignore_value/missing_key":  {gap, gapIgnoreValue},
	"kv_ignore_value/existing_key": {gap, gapIgnoreValue},
	"kv_ignore_value/after":        {gap, gapIgnoreValue + " (the follow-up write never happened)"},
	"kv_ignore_lease/missing_key": {gap, "Put ignore_lease on a missing key fails with " +
		"codes.Internal and an internal message instead of ErrKeyNotFound"},
	"kv_key_shapes/namespace_only_get": {gap, "a Put to a key that is only a namespace " +
		"('/conf') succeeds but the key is stored and returned as '/conf/'"},

	"lease_errors/put_missing_lease": {gap, gapLeaseNotFound},
	"txn_errors/missing_lease_put":   {gap, gapLeaseNotFound},

	"txn_errors/duplicate_put":           {gap, gapTxnDuplicateKey},
	"txn_errors/put_and_delete_same_key": {gap, gapTxnDuplicateKey},

	"txn_multi_op/multi_op":       {gap, gapTxnRevision},
	"txn_multi_op/after_multi_op": {gap, gapTxnRevision},
	"txn_multi_op/nested_txn": {gap, gapTxnRevision + "; a nested txn response also " +
		"carries a header where etcd sends none"},
	"txn_multi_op/after_nested": {gap, gapTxnRevision},
	"watch_txn/txn":             {gap, gapTxnRevision},
	"watch_txn/events":          {gap, gapTxnRevision},
}
