package conformance_test

import (
	clientv3 "go.etcd.io/etcd/client/v3"
)

func opts(groups ...[]clientv3.OpOption) []clientv3.OpOption {
	var out []clientv3.OpOption
	for _, g := range groups {
		out = append(out, g...)
	}

	return out
}

func kvOptionScenarios() []scenario {
	return []scenario{
		{name: "kv_top_options", run: func(e *env) {
			seedABC(e)
			p := []clientv3.OpOption{clientv3.WithPrefix()}
			e.get("serializable", "/conf/kv/", opts(p, []clientv3.OpOption{clientv3.WithSerializable()})...)
			e.get("first_create", "/conf/kv/", opts(p, clientv3.WithFirstCreate())...)
			e.get("last_create", "/conf/kv/", opts(p, clientv3.WithLastCreate())...)
			e.get("first_rev", "/conf/kv/", opts(p, clientv3.WithFirstRev())...)
			e.get("last_rev", "/conf/kv/", opts(p, clientv3.WithLastRev())...)
			e.get("first_key", "/conf/kv/", opts(p, clientv3.WithFirstKey())...)
			e.get("last_key", "/conf/kv/", opts(p, clientv3.WithLastKey())...)
			e.get("rev_sort_limit", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithRev(e.rev(3)),
				clientv3.WithSort(clientv3.SortByModRevision, clientv3.SortDescend), clientv3.WithLimit(2))
			e.get("keys_only_count_only", "/conf/kv/", clientv3.WithPrefix(),
				clientv3.WithKeysOnly(), clientv3.WithCountOnly())
			e.get("keys_only_limit_sort", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithKeysOnly(),
				clientv3.WithSort(clientv3.SortByValue, clientv3.SortDescend), clientv3.WithLimit(2))
			e.get("keys_only_sort_value", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithKeysOnly(),
				clientv3.WithSort(clientv3.SortByValue, clientv3.SortDescend))
			e.get("keys_only_sort_value_at_rev", "/conf/kv/", clientv3.WithPrefix(), clientv3.WithKeysOnly(),
				clientv3.WithRev(e.rev(3)), clientv3.WithSort(clientv3.SortByValue, clientv3.SortAscend))
			e.txn("txn_keys_only_sort_value", nil, []clientv3.Op{
				clientv3.OpGet("/conf/kv/", clientv3.WithPrefix(), clientv3.WithKeysOnly(),
					clientv3.WithSort(clientv3.SortByValue, clientv3.SortDescend), clientv3.WithLimit(1)),
			}, nil)
		}},
	}
}

// namespaceScenarios probe namespace boundaries with sibling namespaces whose
// names share a prefix ("ns", "ns-x", "ns0" sort as "/ns-x/" < "/ns/" <
// "/ns0/"), bare "/ns" starts and ranges crossing namespaces. etcd has no
// namespaces, so it is the reference for exactly which keys a range covers.
func namespaceScenarios() []scenario {
	seed := func(e *env) {
		for _, k := range []string{
			"/ns/a", "/ns/b", "/ns/x", "/ns-x/a", "/ns-x/b", "/ns0/a", "/ns0/b", "/nsa/a",
		} {
			e.mustPut(k, k)
		}
	}

	keysOnly := clientv3.WithKeysOnly()

	return []scenario{
		{name: "ns_ranges", run: func(e *env) {
			seed(e)
			e.get("bare_prefix", "/ns", clientv3.WithPrefix(), keysOnly)
			e.get("slash_prefix", "/ns/", clientv3.WithPrefix(), keysOnly)
			e.get("from_bare_key", "/ns", clientv3.WithRange("/nt"), keysOnly)
			e.get("sibling_to_sibling", "/ns-x/", clientv3.WithRange("/ns0/"), keysOnly)
			e.get("inside_to_next_namespace", "/ns/x", clientv3.WithRange("/ns0/"), keysOnly)
			e.get("cross_namespace", "/ns-x/b", clientv3.WithRange("/ns0/b"), keysOnly)
			e.get("end_at_bare_namespace", "/ns-x/a", clientv3.WithRange("/ns"), keysOnly)
			e.get("bare_key_get", "/ns")
			e.get("from_key_bare", "/ns0", clientv3.WithFromKey(), keysOnly)
			e.get("count_bare_prefix", "/ns", clientv3.WithPrefix(), clientv3.WithCountOnly())
		}},
		{name: "ns_delete_ranges", run: func(e *env) {
			seed(e)
			e.del("cross_namespace", "/ns-x/b", clientv3.WithRange("/ns/b"), clientv3.WithPrevKV())
			e.get("after_cross", "/ns", clientv3.WithPrefix(), keysOnly)
			e.del("bare_prefix", "/ns0", clientv3.WithPrefix(), clientv3.WithPrevKV())
			e.get("after_bare_prefix", "/ns", clientv3.WithPrefix(), keysOnly)
			e.del("slash_prefix", "/ns/", clientv3.WithPrefix())
			e.get("after_slash_prefix", "/ns", clientv3.WithPrefix(), keysOnly)
		}},
		{name: "ns_watches", run: func(e *env) {
			bare := e.watch(e.ctx, "create_bare_prefix", "/ns", clientv3.WithPrefix())
			slash := e.watch(e.ctx, "create_slash_prefix", "/ns/", clientv3.WithPrefix())
			cross := e.watch(e.ctx, "create_cross_namespace", "/ns-x/b", clientv3.WithRange("/ns/b"))
			seed(e)
			e.mustDelete("/ns-x/", clientv3.WithPrefix())
			// "/ns/~s" is inside the bare and slash prefixes; "/ns-x/~s" is
			// inside the bare prefix and the cross-namespace range, so the
			// bare watch also shows the second sentinel was delivered once.
			e.syncAll("events", "/ns/~s", "DELETE", bare, slash)
			e.syncAll("events_cross_namespace", "/ns-x/~s", "DELETE", cross)
			e.syncAll("events_bare_after", "/ns0/~s", "DELETE", bare)
		}},
	}
}
