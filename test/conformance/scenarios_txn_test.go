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
		{name: "txn_compares", run: func(e *env) {
			id := e.grant("grant", leaseTTL)
			e.mustPut("/conf/txn/k", "v1")                        // +1
			e.mustPut("/conf/txn/k", "v2")                        // +2
			e.mustPut("/conf/txn/l", "l", clientv3.WithLease(id)) // +3

			dir, k, l, none := "/conf/txn/", "/conf/txn/k", "/conf/txn/l", "/conf/txn/none"
			get := []clientv3.Op{clientv3.OpGet(k)}
			cases := []struct {
				step string
				cmp  clientv3.Cmp
			}{
				{"lease_equal", clientv3.Compare(clientv3.LeaseValue(l), "=", id)},
				{"lease_not_equal", clientv3.Compare(clientv3.LeaseValue(l), "!=", id)},
				{"lease_zero_unleased_key", clientv3.Compare(clientv3.LeaseValue(k), "=", clientv3.NoLease)},
				{"value_not_equal", clientv3.Compare(clientv3.Value(k), "!=", "v1")},
				{"value_greater", clientv3.Compare(clientv3.Value(k), ">", "v1")},
				{"mod_less", clientv3.Compare(clientv3.ModRevision(k), "<", e.rev(3))},
				{"mod_greater", clientv3.Compare(clientv3.ModRevision(k), ">", e.rev(2))},
				{"mod_not_equal", clientv3.Compare(clientv3.ModRevision(k), "!=", e.rev(2))},
				{"create_less", clientv3.Compare(clientv3.CreateRevision(k), "<", e.rev(2))},
				{"create_greater", clientv3.Compare(clientv3.CreateRevision(k), ">", e.rev(1))},
				{"version_equal", clientv3.Compare(clientv3.Version(k), "=", 2)},
				{"version_less", clientv3.Compare(clientv3.Version(k), "<", 2)},
				{"missing_version_zero", clientv3.Compare(clientv3.Version(none), "=", 0)},
				{"missing_mod_zero", clientv3.Compare(clientv3.ModRevision(none), "=", 0)},
				{"missing_create_greater", clientv3.Compare(clientv3.CreateRevision(none), ">", 0)},
				{"missing_lease_zero", clientv3.Compare(clientv3.LeaseValue(none), "=", clientv3.NoLease)},
				{"missing_value_equal_empty", clientv3.Compare(clientv3.Value(none), "=", "")},
				{"missing_value_not_equal", clientv3.Compare(clientv3.Value(none), "!=", "x")},
				{"missing_lease_greater", clientv3.Compare(clientv3.LeaseValue(none), ">", clientv3.NoLease)},
				{"range_version_greater", clientv3.Compare(clientv3.Version(dir), ">", 0).WithPrefix()},
				{"range_create_less", clientv3.Compare(clientv3.CreateRevision(dir), "<", e.rev(3)).WithPrefix()},
				{"range_mod_greater", clientv3.Compare(clientv3.ModRevision(dir), ">", e.rev(1)).WithPrefix()},
				{"range_value_greater", clientv3.Compare(clientv3.Value(dir), ">", "a").WithPrefix()},
				{"range_lease_zero", clientv3.Compare(clientv3.LeaseValue(dir), "=", clientv3.NoLease).WithPrefix()},
				{"range_lease_not_equal", clientv3.Compare(clientv3.LeaseValue(dir), "!=", id).WithPrefix()},
				{"range_missing_create_zero", clientv3.Compare(clientv3.CreateRevision(none), "=", 0).WithPrefix()},
				{"range_missing_value_empty", clientv3.Compare(clientv3.Value(none), "=", "").WithPrefix()},
				{
					"range_missing_lease_zero",
					clientv3.Compare(clientv3.LeaseValue(none), "=", clientv3.NoLease).WithPrefix(),
				},
			}

			for _, c := range cases {
				e.txn(c.step, []clientv3.Cmp{c.cmp}, get, nil)
			}

			e.txn("failing_compare_empty_else",
				[]clientv3.Cmp{clientv3.Compare(clientv3.Value(k), "=", "nope")},
				[]clientv3.Op{clientv3.OpPut(k, "never")},
				nil)
			e.txn("multiple_compares_one_false",
				[]clientv3.Cmp{
					clientv3.Compare(clientv3.Value(k), "=", "v2"),
					clientv3.Compare(clientv3.Version(k), "=", 1),
				},
				get,
				[]clientv3.Op{clientv3.OpGet(l)})
			e.txn("nested_txn_failure_branch",
				nil,
				[]clientv3.Op{clientv3.OpTxn(
					[]clientv3.Cmp{clientv3.Compare(clientv3.Value(k), "=", "nope")},
					nil,
					[]clientv3.Op{clientv3.OpGet(k)},
				)},
				nil)
			e.get("final", "/conf/txn/", clientv3.WithPrefix())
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
			e.txn("put_and_delete_prefix",
				nil,
				[]clientv3.Op{
					clientv3.OpPut("/conf/txn/d", "1"),
					clientv3.OpDelete("/conf/txn/", clientv3.WithPrefix()),
				},
				nil)
			e.txn("put_and_delete_from_key",
				nil,
				[]clientv3.Op{
					clientv3.OpPut("/conf/txn/e", "1"),
					clientv3.OpDelete("/conf/txn/e", clientv3.WithFromKey()),
				},
				nil)
			e.txn("duplicate_put_in_failure_branch",
				[]clientv3.Cmp{clientv3.Compare(clientv3.Version("/conf/txn/none"), "=", 0)},
				nil,
				[]clientv3.Op{clientv3.OpPut("/conf/txn/f", "1"), clientv3.OpPut("/conf/txn/f", "2")})
			e.txn("nested_put_duplicates_outer_put",
				nil,
				[]clientv3.Op{
					clientv3.OpPut("/conf/txn/g", "1"),
					clientv3.OpTxn(nil, []clientv3.Op{clientv3.OpPut("/conf/txn/g", "2")}, nil),
				},
				nil)
			e.txn("nested_put_under_outer_delete",
				nil,
				[]clientv3.Op{
					clientv3.OpDelete("/conf/txn/h"),
					clientv3.OpTxn(nil, nil, []clientv3.Op{clientv3.OpPut("/conf/txn/h", "2")}),
				},
				nil)
			e.txn("nested_then_and_else_put_same_key",
				nil,
				[]clientv3.Op{clientv3.OpTxn(
					[]clientv3.Cmp{clientv3.Compare(clientv3.Version("/conf/txn/none"), "=", 0)},
					[]clientv3.Op{clientv3.OpPut("/conf/txn/i", "then")},
					[]clientv3.Op{clientv3.OpPut("/conf/txn/i", "else")},
				)},
				nil)
			e.txn("two_nested_put_same_key",
				nil,
				[]clientv3.Op{
					clientv3.OpTxn(nil, []clientv3.Op{clientv3.OpPut("/conf/txn/j", "1")}, nil),
					clientv3.OpTxn(nil, []clientv3.Op{clientv3.OpPut("/conf/txn/j", "2")}, nil),
				},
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
		{name: "txn_future_rev", run: func(e *env) {
			e.mustPut("/conf/txn/f", "v1") // +1

			// A range at a revision the store has not reached fails the whole
			// Txn, so the put next to it is never applied.
			e.txn("put_and_future_rev_get",
				nil,
				[]clientv3.Op{
					clientv3.OpPut("/conf/txn/f", "v2"),
					clientv3.OpGet("/conf/txn/f", clientv3.WithRev(e.rev(100))),
				},
				nil)
			e.get("after_future_rev_txn", "/conf/txn/f")

			// etcd checks a range against the Txn's read view, the revision
			// before the Txn: a range at the revision its own put allocates is
			// still in the future, and the put is rolled back with it.
			e.txn("put_and_next_rev_get",
				nil,
				[]clientv3.Op{
					clientv3.OpPut("/conf/txn/f", "v3"),
					clientv3.OpGet("/conf/txn/f", clientv3.WithRev(e.rev(2))),
				},
				nil)
			e.get("after_next_rev_txn", "/conf/txn/f")

			// A range at the revision before the Txn reads the state before
			// the put next to it.
			e.txn("put_and_current_rev_get",
				nil,
				[]clientv3.Op{
					clientv3.OpPut("/conf/txn/f", "v4"),
					clientv3.OpGet("/conf/txn/f", clientv3.WithRev(e.rev(1))),
				},
				nil)
			e.get("after_current_rev_txn", "/conf/txn/f")
		}},
	}
}
