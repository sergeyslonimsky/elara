package conformance_test

import (
	clientv3 "go.etcd.io/etcd/client/v3"
)

func txnScenarios() []scenario {
	return []scenario{
		{name: "txn_cas", run: func(e *env) {
			e.mustPut("/conf/txn/k", "v1") // +1

			e.txn("value_equal_success",
				[]clientv3.Cmp{clientv3.Compare(clientv3.Value("/conf/txn/k"), "=", "v1")},
				[]clientv3.Op{clientv3.OpPut("/conf/txn/k", "v2", clientv3.WithPrevKV())},
				[]clientv3.Op{clientv3.OpGet("/conf/txn/k")})
			e.txn("value_equal_failure",
				[]clientv3.Cmp{clientv3.Compare(clientv3.Value("/conf/txn/k"), "=", "v1")},
				[]clientv3.Op{clientv3.OpPut("/conf/txn/k", "v3")},
				[]clientv3.Op{clientv3.OpGet("/conf/txn/k")})
			e.txn("mod_revision_equal",
				[]clientv3.Cmp{clientv3.Compare(clientv3.ModRevision("/conf/txn/k"), "=", e.rev(2))},
				[]clientv3.Op{clientv3.OpPut("/conf/txn/k", "v3")},
				nil)
			e.txn("create_revision_zero_absent_key",
				[]clientv3.Cmp{clientv3.Compare(clientv3.CreateRevision("/conf/txn/lock"), "=", 0)},
				[]clientv3.Op{clientv3.OpPut("/conf/txn/lock", "owner-1")},
				[]clientv3.Op{clientv3.OpGet("/conf/txn/lock")})
			e.txn("create_revision_zero_present_key",
				[]clientv3.Cmp{clientv3.Compare(clientv3.CreateRevision("/conf/txn/lock"), "=", 0)},
				[]clientv3.Op{clientv3.OpPut("/conf/txn/lock", "owner-2")},
				[]clientv3.Op{clientv3.OpGet("/conf/txn/lock")})
			e.txn("version_greater",
				[]clientv3.Cmp{clientv3.Compare(clientv3.Version("/conf/txn/k"), ">", 2)},
				[]clientv3.Op{clientv3.OpGet("/conf/txn/k")},
				[]clientv3.Op{clientv3.OpDelete("/conf/txn/k", clientv3.WithPrevKV())})
			e.txn("value_less_prefix_range",
				[]clientv3.Cmp{clientv3.Compare(clientv3.Value("/conf/txn/"), "<", "zzz").WithPrefix()},
				[]clientv3.Op{clientv3.OpGet("/conf/txn/", clientv3.WithPrefix())},
				nil)
			e.txn("empty_txn", nil, nil, nil)
		}},
		{name: "txn_multi_op", run: func(e *env) {
			e.mustPut("/conf/txn/c", "c")
			e.txn("multi_op",
				nil,
				[]clientv3.Op{
					clientv3.OpPut("/conf/txn/a", "a"),
					clientv3.OpPut("/conf/txn/b", "b"),
					clientv3.OpDelete("/conf/txn/c", clientv3.WithPrevKV()),
					clientv3.OpGet("/conf/txn/", clientv3.WithPrefix()),
				},
				nil)
			e.get("after_multi_op", "/conf/txn/", clientv3.WithPrefix())
			e.txn("nested_txn",
				nil,
				[]clientv3.Op{
					clientv3.OpTxn(
						[]clientv3.Cmp{clientv3.Compare(clientv3.Value("/conf/txn/a"), "=", "a")},
						[]clientv3.Op{clientv3.OpPut("/conf/txn/n", "nested")},
						nil),
				},
				nil)
			e.get("after_nested", "/conf/txn/n")
		}},
		{name: "txn_errors", run: func(e *env) {
			e.txn("duplicate_put",
				nil,
				[]clientv3.Op{clientv3.OpPut("/conf/txn/d", "1"), clientv3.OpPut("/conf/txn/d", "2")},
				nil)
			e.txn("put_and_delete_same_key",
				nil,
				[]clientv3.Op{clientv3.OpPut("/conf/txn/d", "1"), clientv3.OpDelete("/conf/txn/d")},
				nil)
			e.txn("empty_key_put",
				nil,
				[]clientv3.Op{clientv3.OpPut("", "1")},
				nil)
			e.txn("missing_lease_put",
				nil,
				[]clientv3.Op{clientv3.OpPut("/conf/txn/l", "1", clientv3.WithLease(0x7eadbeef))},
				nil)
		}},
	}
}
