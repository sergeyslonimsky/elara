package conformance_test

import (
	clientv3 "go.etcd.io/etcd/client/v3"
)

// seedABC writes /conf/kv/a, /conf/kv/b, /conf/kv/c (revisions +1..+3) and
// then overwrites /conf/kv/b (revision +4), so create and mod revisions differ
// for one key.
func seedABC(e *env) {
	e.mustPut("/conf/kv/a", "va")
	e.mustPut("/conf/kv/b", "vb1")
	e.mustPut("/conf/kv/c", "vc")
	e.mustPut("/conf/kv/b", "vb2")
}

func kvScenarios() []scenario {
	return []scenario{
		{name: "kv_put_get", run: func(e *env) {
			e.put("put_new", "/conf/kv/k", "v1")
			e.put("put_overwrite_prev_kv", "/conf/kv/k", "v2", clientv3.WithPrevKV())
			e.put("put_new_prev_kv", "/conf/kv/fresh", "v", clientv3.WithPrevKV())
			e.get("get_single", "/conf/kv/k")
			e.get("get_missing", "/conf/kv/none")
			e.put("put_binary", "/conf/kv/bin", "\x00\xff\xfeok")
			e.get("get_binary", "/conf/kv/bin")
			e.put("put_empty_value", "/conf/kv/empty", "")
			e.get("get_empty_value", "/conf/kv/empty")
		}},
		{name: "kv_range_shapes", run: func(e *env) {
			seedABC(e)
			e.mustPut("/conf/kvx", "outside the kv/ prefix")
			e.get("prefix", "/conf/kv/", clientv3.WithPrefix())
			e.get("range_end", "/conf/kv/a", clientv3.WithRange("/conf/kv/c"))
			e.get("from_key", "/conf/kv/b", clientv3.WithFromKey())
			e.get("conf_prefix", "/conf/", clientv3.WithPrefix())
			e.get("full_keyspace_from_null", "\x00", clientv3.WithFromKey())
			e.get("full_keyspace_count", "\x00", clientv3.WithFromKey(), clientv3.WithCountOnly())
			e.get("empty_range", "/conf/kv/x", clientv3.WithRange("/conf/kv/z"))
		}},
		{name: "kv_sort_limit", run: func(e *env) {
			seedABC(e)
			e.get("limit", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithLimit(2))
			e.get("sort_key_desc", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithSort(clientv3.SortByKey, clientv3.SortDescend))
			e.get("sort_key_desc_limit", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithSort(clientv3.SortByKey, clientv3.SortDescend), clientv3.WithLimit(1))
			e.get("sort_mod_asc", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithSort(clientv3.SortByModRevision, clientv3.SortAscend))
			e.get("sort_create_desc", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithSort(clientv3.SortByCreateRevision, clientv3.SortDescend))
			e.get("sort_version_desc", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithSort(clientv3.SortByVersion, clientv3.SortDescend))
			e.get("sort_value_asc", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithSort(clientv3.SortByValue, clientv3.SortAscend))
		}},
		{name: "kv_count_keys_only", run: func(e *env) {
			seedABC(e)
			e.get("count_only", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithCountOnly())
			e.get("keys_only", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithKeysOnly())
			e.get("count_only_limit", "/conf/kv/",
				clientv3.WithPrefix(), clientv3.WithCountOnly(), clientv3.WithLimit(1))
		}},
		{name: "kv_revision_filters", run: func(e *env) {
			seedABC(e)
			e.get("min_mod_rev", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithMinModRev(e.rev(3)))
			e.get("max_mod_rev", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithMaxModRev(e.rev(2)))
			e.get("min_create_rev", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithMinCreateRev(e.rev(2)))
			e.get("max_create_rev", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithMaxCreateRev(e.rev(1)))
			// more is relative to the keys the filter leaves, count to the range.
			e.get("min_mod_rev_limit", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithMinModRev(e.rev(2)), clientv3.WithLimit(1))
			e.get("max_create_rev_limit_covers", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithMaxCreateRev(e.rev(2)), clientv3.WithLimit(2))
			e.get("min_create_rev_sort_limit", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithMinCreateRev(e.rev(2)), clientv3.WithLimit(1),
				clientv3.WithSort(clientv3.SortByCreateRevision, clientv3.SortDescend))
			e.get("max_mod_rev_count_only_limit", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithMaxModRev(e.rev(2)), clientv3.WithLimit(1), clientv3.WithCountOnly())
			e.get("sort_value_limit", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithLimit(2),
				clientv3.WithSort(clientv3.SortByValue, clientv3.SortDescend))
			e.get("limit_at_rev", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithLimit(1),
				clientv3.WithRev(e.rev(3)))
		}},
		{name: "kv_history", run: func(e *env) {
			seedABC(e)
			e.get("at_rev_before_overwrite", "/conf/kv/b", clientv3.WithRev(e.rev(3)))
			e.get("prefix_at_rev", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithRev(e.rev(2)))
			e.get("at_current_rev", "/conf/kv/b", clientv3.WithRev(e.rev(4)))
			e.get("future_rev", "/conf/kv/b", clientv3.WithRev(e.rev(100)))
		}},
		// A read at a past revision answers with the key space as it was
		// then: keys deleted since are still there, keys created since are
		// not, and every field is the one the key had at that revision.
		{name: "kv_history_deleted", run: func(e *env) {
			e.mustPut("/conf/kvh/a", "v1") // rev 1
			e.mustPut("/conf/kvh/a", "v2") // rev 2
			e.mustDelete("/conf/kvh/a")    // rev 3
			e.mustPut("/conf/kvh/a", "v3") // rev 4
			e.get("at_first_put", "/conf/kvh/a", clientv3.WithRev(e.rev(1)))
			e.get("at_second_put", "/conf/kvh/a", clientv3.WithRev(e.rev(2)))
			e.get("at_delete", "/conf/kvh/a", clientv3.WithRev(e.rev(3)))
			e.get("at_recreate", "/conf/kvh/a", clientv3.WithRev(e.rev(4)))

			e.mustPut("/conf/kvh/p/a", "a")   // rev 5
			e.mustPut("/conf/kvh/p/b", "b")   // rev 6
			e.mustPut("/conf/kvh/p/c", "c")   // rev 7
			e.mustPut("/conf/kvh/p/d", "d")   // rev 8
			e.mustPut("/conf/kvh/p/aa", "aa") // rev 9
			e.mustDelete("/conf/kvh/p/a")     // rev 10
			e.mustDelete("/conf/kvh/p/c")     // rev 11
			e.get("prefix_at_rev", "/conf/kvh/p/", clientv3.WithPrefix(), clientv3.WithRev(e.rev(8)))
			e.get("prefix_at_rev_limit", "/conf/kvh/p/",
				clientv3.WithPrefix(), clientv3.WithRev(e.rev(8)), clientv3.WithLimit(2))
			e.get("prefix_at_rev_count_only", "/conf/kvh/p/",
				clientv3.WithPrefix(), clientv3.WithRev(e.rev(8)), clientv3.WithCountOnly())
			e.get("prefix_at_rev_keys_only", "/conf/kvh/p/",
				clientv3.WithPrefix(), clientv3.WithRev(e.rev(9)), clientv3.WithKeysOnly())
			e.get("prefix_current", "/conf/kvh/p/", clientv3.WithPrefix())
		}},
		{name: "kv_history_lease", run: func(e *env) {
			id := e.grant("grant", leaseTTL)
			// A grant spends no revision in etcd; read the revision instead
			// of counting so a difference there does not shift the reads.
			head, err := e.cli.Get(e.ctx, "/conf/kvhl/none")
			if err != nil {
				e.t.Fatalf("read head revision: %v", err)
			}

			base := head.Header.GetRevision()

			e.mustPut("/conf/kvhl/k", "leased", clientv3.WithLease(id)) // base+1
			e.mustPut("/conf/kvhl/k", "detached")                       // base+2
			e.get("at_leased_put", "/conf/kvhl/k", clientv3.WithRev(base+1))
			e.get("at_detached_put", "/conf/kvhl/k", clientv3.WithRev(base+2))
			e.revoke("revoke", id)
		}},
		{name: "kv_delete", run: func(e *env) {
			seedABC(e)
			e.mustPut("/conf/kv2/x", "x")
			e.del("delete_single_prev_kv", "/conf/kv/a", clientv3.WithPrevKV())
			e.del("delete_missing", "/conf/kv/a")
			e.del("delete_range_prev_kv", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithPrevKV())
			e.get("after_delete", "/conf/", clientv3.WithPrefix())
			e.put("recreate", "/conf/kv/a", "again")
			e.get("recreated_version", "/conf/kv/a")
			e.del("delete_from_key", "/conf/kv2/", clientv3.WithFromKey())
			e.get("full_keyspace_after_from_key_delete", "\x00", clientv3.WithFromKey(), clientv3.WithCountOnly())
		}},
		// Error cases are split into small scenarios: a write that succeeds on
		// one server and fails on the other shifts every later revision, which
		// would turn one difference into a cascade.
		{name: "kv_empty_key", run: func(e *env) {
			e.put("put", "", "v")
			e.get("get", "")
			e.del("delete", "")
		}},
		{name: "kv_ignore_value", run: func(e *env) {
			id := e.grant("grant", leaseTTL)
			wch := e.watch(e.ctx, "create", "/conf/kv/", clientv3.WithPrefix())
			e.put("missing_key", "/conf/kv/none", "", clientv3.WithIgnoreValue())
			e.put("value_provided", "/conf/kv/none", "v", clientv3.WithIgnoreValue())
			e.mustPut("/conf/kv/k", "v")
			e.put("existing_key", "/conf/kv/k", "", clientv3.WithIgnoreValue())
			e.get("after", "/conf/kv/k")
			e.put("attach_lease", "/conf/kv/k", "", clientv3.WithIgnoreValue(),
				clientv3.WithLease(id), clientv3.WithPrevKV())
			e.get("after_attach", "/conf/kv/k")
			e.txn("txn", nil, []clientv3.Op{
				clientv3.OpPut("/conf/kv/k", "", clientv3.WithIgnoreValue(), clientv3.WithIgnoreLease()),
			}, nil)
			e.get("after_txn", "/conf/kv/k")
			e.txn("txn_missing_key", nil, []clientv3.Op{
				clientv3.OpPut("/conf/kv/none", "", clientv3.WithIgnoreValue()),
			}, nil)
			e.sync("events", wch, "/conf/kv/~sentinel", "DELETE")
		}},
		{name: "kv_ignore_lease", run: func(e *env) {
			e.put("missing_key", "/conf/kv/none", "v", clientv3.WithIgnoreLease())
			e.txn("txn_missing_key", nil, []clientv3.Op{
				clientv3.OpPut("/conf/kv/none", "v", clientv3.WithIgnoreLease()),
			}, nil)
			e.mustPut("/conf/kv/k", "v1")
			e.put("existing_key", "/conf/kv/k", "v2", clientv3.WithIgnoreLease())
			e.get("after", "/conf/kv/k")
			e.put("lease_provided", "/conf/kv/k", "v3", clientv3.WithIgnoreLease(), clientv3.WithLease(1))
		}},
		{name: "kv_key_shapes", run: func(e *env) {
			e.put("namespace_only", "/conf", "v")
			e.get("namespace_only_get", "/conf")
		}},
		{name: "kv_relative_key", run: func(e *env) {
			e.put("put", "conf/kv/k", "v")
			e.get("get", "conf/kv/k")
		}},
		{name: "kv_nul_path", run: func(e *env) {
			e.mustPut("/conf/kv/a", "va")
			e.mustPut("/conf/kv/b", "vb")
			// Paging bound start = lastKey + "\x00": still accepted by Elara.
			e.get("page_after", "/conf/kv/a\x00", clientv3.WithRange("/conf/kv/c"))
			// Writing a key whose path holds NUL: etcd stores it, Elara refuses.
			e.put("put", "/conf/kv/nul\x00path", "v")
			e.txn("txn_put", nil, []clientv3.Op{clientv3.OpPut("/conf/kv/nul\x00path", "v")}, nil)
			e.get("get", "/conf/kv/nul\x00path")
		}},
	}
}
