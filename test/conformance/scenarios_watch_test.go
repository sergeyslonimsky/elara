package conformance_test

import (
	"strconv"
	"strings"

	pb "go.etcd.io/etcd/api/v3/etcdserverpb"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc/metadata"
)

// fragmentValueSize makes three DELETE events with prev_kv exceed
// maxRequestBytes, so etcd must fragment the response.
// etcd fragments once a response exceeds max-request-bytes plus 512 KiB of
// gRPC overhead allowance.
const fragmentValueSize = 600 << 10

func watchScenarios() []scenario {
	return []scenario{
		{name: "watch_key", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/k")
			e.mustPut("/conf/w/k", "v1")
			e.mustPut("/conf/w/other", "x")
			e.mustPut("/conf/w/k", "v2")
			e.mustDelete("/conf/w/k")
			e.sync("events", wch, "/conf/w/k", "DELETE")
		}},
		{name: "watch_prefix", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix())
			e.mustPut("/conf/w/a", "a")
			e.mustPut("/conf/wx", "outside")
			e.mustPut("/conf/w/b", "b")
			e.mustPut("/conf/w/a", "a2")
			e.sync("events", wch, "/conf/w/~sentinel", "DELETE")
		}},
		{name: "watch_delete_range", run: func(e *env) {
			e.mustPut("/conf/w/a", "a")
			e.mustPut("/conf/w/b", "b")
			e.mustPut("/conf/w/c", "c")
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix())
			e.del("delete_range", "/conf/w/", clientv3.WithPrefix())
			e.sync("events", wch, "/conf/w/~sentinel", "DELETE")
		}},
		{name: "watch_txn", run: func(e *env) {
			e.mustPut("/conf/w/c", "c")
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix())
			e.txn("txn", nil, []clientv3.Op{
				clientv3.OpPut("/conf/w/a", "a"),
				clientv3.OpPut("/conf/w/b", "b"),
				clientv3.OpDelete("/conf/w/c"),
			}, nil)
			e.sync("events", wch, "/conf/w/~sentinel", "DELETE")
		}},
		{name: "watch_range", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/b", clientv3.WithRange("/conf/w/d"))
			e.mustPut("/conf/w/a", "a")
			e.mustPut("/conf/w/b", "b")
			e.mustPut("/conf/w/c", "c")
			e.mustPut("/conf/w/d", "d")
			e.sync("events", wch, "/conf/w/c~sentinel", "DELETE")
		}},
		{name: "watch_filters", run: func(e *env) {
			noPut := e.watch(e.ctx, "create_noput", "/conf/w/", clientv3.WithPrefix(), clientv3.WithFilterPut())
			noDel := e.watch(e.ctx, "create_nodelete", "/conf/w/", clientv3.WithPrefix(), clientv3.WithFilterDelete())
			e.mustPut("/conf/w/a", "a")
			e.mustDelete("/conf/w/a")
			e.mustPut("/conf/w/b", "b")
			e.syncEach([]string{"events_noput", "events_nodelete"}, "/conf/w/~sentinel",
				[]string{"DELETE", "PUT"}, noPut, noDel)
			// A second sentinel round shows nothing the filters should have
			// dropped arrives late (the nodelete watch would see the first
			// sentinel's DELETE here).
			e.syncEach([]string{"late_noput", "late_nodelete"}, "/conf/w/~sentinel2",
				[]string{"DELETE", "PUT"}, noPut, noDel)
		}},
		{name: "watch_prev_kv", run: func(e *env) {
			e.mustPut("/conf/w/k", "v0")
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix(), clientv3.WithPrevKV())
			e.mustPut("/conf/w/k", "v1")
			e.mustPut("/conf/w/new", "n")
			e.mustDelete("/conf/w/k")
			e.sync("events", wch, "/conf/w/~sentinel", "DELETE")
		}},
		{name: "watch_prev_kv_txn", run: func(e *env) {
			id := e.grant("grant", leaseTTL)
			// Leases appear in prevKv and in the replayed kvs; the lease of a
			// live PUT event's own kv is covered by watch_live_lease.
			e.mustPut("/conf/w/a", "a0", clientv3.WithLease(id)) // +1
			e.mustPut("/conf/w/b", "b0")                         // +2
			e.mustPut("/conf/w/c", "c0", clientv3.WithLease(id)) // +3
			live := e.watch(e.ctx, "create_live", "/conf/w/", clientv3.WithPrefix(), clientv3.WithPrevKV())
			e.txn("txn", nil, []clientv3.Op{ // +4: two existing keys rewritten, a leased one deleted
				clientv3.OpPut("/conf/w/b", "b1"),
				clientv3.OpPut("/conf/w/a", "a1"),
				clientv3.OpDelete("/conf/w/c"),
			}, nil)
			e.mustDelete("/conf/w/a")    // +5
			e.mustPut("/conf/w/a", "a2") // +6: recreated, no previous state
			replay := e.watch(e.ctx, "create_replay", "/conf/w/", clientv3.WithPrefix(),
				clientv3.WithPrevKV(), clientv3.WithRev(e.rev(1)))
			e.syncAll("events", "/conf/w/~sentinel", "DELETE", live, replay)
		}},
		{name: "watch_live_lease", run: func(e *env) {
			// A live PUT event reports the lease the write left the key on,
			// and a replaying watcher sees the very same kvs.
			first := e.grant("grant_first", leaseTTL)
			second := e.grant("grant_second", leaseTTL)
			live := e.watch(e.ctx, "create_live", "/conf/w/", clientv3.WithPrefix())
			e.mustPut("/conf/w/a", "a1", clientv3.WithLease(first))  // +1: attached
			e.mustPut("/conf/w/b", "b1")                             // +2: no lease
			e.mustPut("/conf/w/a", "a2", clientv3.WithLease(second)) // +3: re-attached
			e.mustPut("/conf/w/a", "a3", clientv3.WithIgnoreLease()) // +4: kept
			e.txn("txn", nil, []clientv3.Op{                         // +5: a leased put inside a txn
				clientv3.OpPut("/conf/w/b", "b2", clientv3.WithLease(first)),
			}, nil)
			e.mustPut("/conf/w/a", "a4") // +6: detached
			replay := e.watch(e.ctx, "create_replay", "/conf/w/", clientv3.WithPrefix(),
				clientv3.WithRev(e.rev(1)))
			e.syncAll("events", "/conf/w/~sentinel", "DELETE", live, replay)
		}},
		{name: "watch_start_revision", run: func(e *env) {
			e.mustPut("/conf/w/k", "v1") // +1
			e.mustPut("/conf/w/k", "v2") // +2
			e.mustDelete("/conf/w/k")    // +3
			e.mustPut("/conf/w/k", "v3") // +4
			wch := e.watch(e.ctx, "create", "/conf/w/k", clientv3.WithRev(e.rev(2)))
			e.mustPut("/conf/w/k", "v4")
			e.sync("events", wch, "/conf/w/k", "DELETE")
		}},
		{name: "watch_start_revision_prev_kv", run: func(e *env) {
			e.mustPut("/conf/w/k", "v1")
			e.mustPut("/conf/w/k", "v2")
			e.mustDelete("/conf/w/k")
			wch := e.watch(e.ctx, "create", "/conf/w/k", clientv3.WithRev(e.rev(1)), clientv3.WithPrevKV())
			e.sync("events", wch, "/conf/w/k", "DELETE")
		}},
		{name: "watch_start_revision_filter", run: func(e *env) {
			e.mustPut("/conf/w/a", "a")
			e.mustDelete("/conf/w/a")
			e.mustPut("/conf/w/b", "b")
			e.mustDelete("/conf/w/b")
			noPut := e.watch(e.ctx, "create_noput", "/conf/w/", clientv3.WithPrefix(),
				clientv3.WithRev(e.rev(1)), clientv3.WithFilterPut())
			noDel := e.watch(e.ctx, "create_nodelete", "/conf/w/", clientv3.WithPrefix(),
				clientv3.WithRev(e.rev(1)), clientv3.WithFilterDelete())
			e.syncEach([]string{"events_noput", "events_nodelete"}, "/conf/w/~sentinel",
				[]string{"DELETE", "PUT"}, noPut, noDel)
		}},
		{name: "watch_start_revision_txn", run: func(e *env) {
			e.mustPut("/conf/w/d", "d0")     // +1
			e.txn("txn", nil, []clientv3.Op{ // +2: one revision, four changes
				clientv3.OpPut("/conf/w/c", "c1"),
				clientv3.OpPut("/conf/w/a", "a1"),
				clientv3.OpPut("/conf/w/b", "b1"),
				clientv3.OpDelete("/conf/w/d"),
			}, nil)
			e.mustDelete("/conf/w/a", clientv3.WithRange("/conf/w/c")) // +3: deletes a and b
			e.mustPut("/conf/w/k", "v1")                               // +4
			e.mustDelete("/conf/w/k")                                  // +5
			e.mustPut("/conf/w/k", "v2")                               // +6: a new generation
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix(), clientv3.WithRev(e.rev(2)))
			e.sync("events", wch, "/conf/w/~sentinel", "DELETE")
		}},
		{name: "watch_future_revision", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix(), clientv3.WithRev(e.rev(3)))
			e.mustPut("/conf/w/1", "1")
			e.mustPut("/conf/w/2", "2")
			e.mustPut("/conf/w/3", "3")
			e.mustPut("/conf/w/4", "4")
			e.sync("events", wch, "/conf/w/~sentinel", "DELETE")
		}},
		{name: "watch_multi_stream", run: func(e *env) {
			// Different outgoing metadata puts each watch on its own gRPC
			// stream (clientv3 groups watches per metadata).
			streams := []string{"1", "2", "3"}
			wchs := make([]clientv3.WatchChan, 0, len(streams))

			for _, s := range streams {
				ctx := metadata.AppendToOutgoingContext(e.ctx, "conformance-stream", s)
				wchs = append(wchs, e.watch(ctx, "create_"+s, "/conf/w/k"))
			}

			e.mustPut("/conf/w/k", "v1")
			e.mustPut("/conf/w/k", "v2")
			e.syncAll("events", "/conf/w/k", "DELETE", wchs...)
		}},
		{name: "watch_raw_cancel", run: watchRawCancel},
		{name: "watch_raw_fragment", run: watchRawFragment},
		{name: "watch_progress_notify", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/p", clientv3.WithProgressNotify())
			e.mustPut("/conf/w/other", "x")
			e.awaitProgress("progress", wch)
		}},
		{name: "watch_request_progress", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/rp")
			e.mustPut("/conf/w/rp", "x")
			e.mustPut("/conf/w/other", "y")
			e.sync("events", wch, "/conf/w/rp", "DELETE")

			err := e.cli.RequestProgress(e.ctx)
			e.record("request_progress_err", map[string]string{"err": errObs(err)})
			e.awaitProgress("progress", wch)
		}},
		{name: "watch_invalid_keys", run: func(e *env) {
			e.watch(e.ctx, "no_leading_slash", "conf/w/k")
			e.watch(e.ctx, "namespace_only", "/conf")
			e.watch(e.ctx, "empty_key", "")
			root := e.watch(e.ctx, "root_prefix", "/", clientv3.WithPrefix())
			all := e.watch(e.ctx, "full_keyspace", "\x00", clientv3.WithFromKey())
			e.mustPut("/conf/w/k", "v")
			e.syncAll("events", "/conf/w/~sentinel", "DELETE", root, all)
		}},
	}
}

// watchRawCancel drives a raw Watch stream, because clientv3 swallows the
// server's cancel response: two watches on one stream, cancel the first, then
// write both keys. The server must confirm the cancel and stop the first
// watch while the second keeps delivering.
func watchRawCancel(e *env) {
	rs, err := e.rawWatchStream(e.ctx)
	if err != nil {
		e.record("stream", map[string]string{"err": errObs(err)})

		return
	}

	// send records the responses up to stop and returns the watch ID of the
	// last one (the created watch's ID, for a create).
	send := func(step string, req *pb.WatchRequest, stop func(*pb.WatchResponse) bool) int64 {
		if err := rs.stream.Send(req); err != nil {
			e.record(step, map[string]string{"err": errObs(err)})

			return -1
		}

		var id int64 = -1

		e.record(step, e.rawReadUntil(rs, func(r *pb.WatchResponse) bool {
			id = r.GetWatchId()

			return stop(r)
		}))

		return id
	}

	isCreated := func(r *pb.WatchResponse) bool { return r.GetCreated() }

	idA := send("create_a", &pb.WatchRequest{RequestUnion: &pb.WatchRequest_CreateRequest{
		CreateRequest: &pb.WatchCreateRequest{Key: []byte("/conf/w/a")},
	}}, isCreated)
	send("create_b", &pb.WatchRequest{RequestUnion: &pb.WatchRequest_CreateRequest{
		CreateRequest: &pb.WatchCreateRequest{Key: []byte("/conf/w/b")},
	}}, isCreated)
	send("cancel_a", &pb.WatchRequest{RequestUnion: &pb.WatchRequest_CancelRequest{
		CancelRequest: &pb.WatchCancelRequest{WatchId: idA},
	}}, func(r *pb.WatchResponse) bool { return r.GetCanceled() })

	e.mustPut("/conf/w/a", "a")
	e.mustPut("/conf/w/b", "b")
	e.record("after_cancel", e.rawReadUntil(rs, hasEventOn("/conf/w/b")))

	// Cancel an ID that never existed, then create another watch: whatever
	// the server answers to the unknown cancel (etcd: nothing) shows up
	// before the created response.
	if err := rs.stream.Send(&pb.WatchRequest{RequestUnion: &pb.WatchRequest_CancelRequest{
		CancelRequest: &pb.WatchCancelRequest{WatchId: 42},
	}}); err != nil {
		e.record("cancel_unknown", map[string]string{"err": errObs(err)})

		return
	}

	send("cancel_unknown_then_create", &pb.WatchRequest{RequestUnion: &pb.WatchRequest_CreateRequest{
		CreateRequest: &pb.WatchCreateRequest{Key: []byte("/conf/w/c")},
	}}, isCreated)
}

// watchRawFragment deletes three large keys in one DeleteRange under a raw
// watch that asked for fragments and prev_kv: the single-revision response
// exceeds the request limit, so etcd splits it into fragment responses.
func watchRawFragment(e *env) {
	big := strings.Repeat("x", fragmentValueSize)
	for _, k := range []string{"a", "b", "c"} {
		e.put("put_"+k, "/conf/frag/"+k, big)
	}

	rs, err := e.rawWatchStream(e.ctx)
	if err != nil {
		e.record("stream", map[string]string{"err": errObs(err)})

		return
	}

	err = rs.stream.Send(&pb.WatchRequest{RequestUnion: &pb.WatchRequest_CreateRequest{
		CreateRequest: &pb.WatchCreateRequest{
			Key: []byte("/conf/frag/"), RangeEnd: []byte("/conf/frag0"), PrevKv: true, Fragment: true,
		},
	}})
	if err != nil {
		e.record("create", map[string]string{"err": errObs(err)})

		return
	}

	e.record("create", e.rawReadUntil(rs, func(r *pb.WatchResponse) bool { return r.GetCreated() }))

	e.del("delete_range", "/conf/frag/", clientv3.WithPrefix())
	e.mustPut("/conf/frag/~sentinel", "s")

	l := e.rawReadUntil(rs, hasEventOn("/conf/frag/~sentinel"))

	// The 400 KiB values would swamp the observation; keep their length.
	for i := range l.Items {
		for j := range l.Items[i].Events {
			for _, kv := range []*kvObs{l.Items[i].Events[j].Kv, l.Items[i].Events[j].PrevKv} {
				if kv != nil && len(kv.Value) > 64 {
					kv.Value = "<" + strconv.Itoa(len(kv.Value)) + " bytes>"
				}
			}
		}
	}

	e.record("events", l)
}
