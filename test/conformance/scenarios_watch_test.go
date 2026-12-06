package conformance_test

import (
	"context"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
)

// progressWindow is how long a ProgressNotify watch is observed: several
// etcd progress intervals (progressNotifyInterval).
const progressWindow = 1500 * time.Millisecond

// drainFor collects watch responses for exactly window (or until the channel
// closes), for watches that are never quiet — a ProgressNotify watch keeps
// receiving periodic responses.
func (e *env) drainFor(step string, wch clientv3.WatchChan, window time.Duration) {
	e.t.Helper()

	var o watchObs

	deadline := time.After(window)

loop:
	for {
		select {
		case r, ok := <-wch:
			if !ok {
				o.Closed = true

				break loop
			}

			e.addWatchResp(&o, &r)
		case <-deadline:
			break loop
		}
	}

	e.record(step, o)
}

func watchScenarios() []scenario {
	return []scenario{
		{name: "watch_key", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/k")
			e.mustPut("/conf/w/k", "v1")
			e.mustPut("/conf/w/other", "x")
			e.mustPut("/conf/w/k", "v2")
			_, _ = e.cli.Delete(e.ctx, "/conf/w/k")
			e.drain("events", wch, watchQuiet)
		}},
		{name: "watch_prefix", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix())
			e.mustPut("/conf/w/a", "a")
			e.mustPut("/conf/wx", "outside")
			e.mustPut("/conf/w/b", "b")
			_, _ = e.cli.Delete(e.ctx, "/conf/w/", clientv3.WithPrefix())
			e.drain("events", wch, watchQuiet)
		}},
		{name: "watch_delete_range", run: func(e *env) {
			e.mustPut("/conf/w/a", "a")
			e.mustPut("/conf/w/b", "b")
			e.mustPut("/conf/w/c", "c")
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix())
			e.del("delete_range", "/conf/w/", clientv3.WithPrefix())
			e.drain("events", wch, watchQuiet)
		}},
		{name: "watch_txn", run: func(e *env) {
			e.mustPut("/conf/w/c", "c")
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix())
			e.txn("txn", nil, []clientv3.Op{
				clientv3.OpPut("/conf/w/a", "a"),
				clientv3.OpPut("/conf/w/b", "b"),
				clientv3.OpDelete("/conf/w/c"),
			}, nil)
			e.drain("events", wch, watchQuiet)
		}},
		{name: "watch_range", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/b", clientv3.WithRange("/conf/w/d"))
			e.mustPut("/conf/w/a", "a")
			e.mustPut("/conf/w/b", "b")
			e.mustPut("/conf/w/c", "c")
			e.mustPut("/conf/w/d", "d")
			e.drain("events", wch, watchQuiet)
		}},
		{name: "watch_filters", run: func(e *env) {
			noPut := e.watch(e.ctx, "create_noput", "/conf/w/", clientv3.WithPrefix(), clientv3.WithFilterPut())
			noDel := e.watch(e.ctx, "create_nodelete", "/conf/w/", clientv3.WithPrefix(), clientv3.WithFilterDelete())
			e.mustPut("/conf/w/a", "a")
			_, _ = e.cli.Delete(e.ctx, "/conf/w/a")
			e.mustPut("/conf/w/b", "b")
			e.drain("events_noput", noPut, watchQuiet)
			e.drain("events_nodelete", noDel, watchQuiet)
		}},
		{name: "watch_prev_kv", run: func(e *env) {
			e.mustPut("/conf/w/k", "v0")
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix(), clientv3.WithPrevKV())
			e.mustPut("/conf/w/k", "v1")
			e.mustPut("/conf/w/new", "n")
			_, _ = e.cli.Delete(e.ctx, "/conf/w/k")
			e.drain("events", wch, watchQuiet)
		}},
		{name: "watch_start_revision", run: func(e *env) {
			e.mustPut("/conf/w/k", "v1")            // +1
			e.mustPut("/conf/w/k", "v2")            // +2
			_, _ = e.cli.Delete(e.ctx, "/conf/w/k") // +3
			e.mustPut("/conf/w/k", "v3")            // +4
			wch := e.watch(e.ctx, "create", "/conf/w/k", clientv3.WithRev(e.rev(2)))
			e.drain("replay", wch, watchQuiet)
			e.mustPut("/conf/w/k", "v4")
			e.drain("live_after_replay", wch, watchQuiet)
		}},
		{name: "watch_start_revision_prev_kv", run: func(e *env) {
			e.mustPut("/conf/w/k", "v1")
			e.mustPut("/conf/w/k", "v2")
			_, _ = e.cli.Delete(e.ctx, "/conf/w/k")
			wch := e.watch(e.ctx, "create", "/conf/w/k", clientv3.WithRev(e.rev(1)), clientv3.WithPrevKV())
			e.drain("replay", wch, watchQuiet)
		}},
		{name: "watch_future_revision", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/", clientv3.WithPrefix(), clientv3.WithRev(e.rev(3)))
			e.mustPut("/conf/w/1", "1")
			e.mustPut("/conf/w/2", "2")
			e.mustPut("/conf/w/3", "3")
			e.mustPut("/conf/w/4", "4")
			e.drain("events", wch, watchQuiet)
		}},
		{name: "watch_cancel", run: func(e *env) {
			ctxA, cancelA := context.WithCancel(e.ctx)
			defer cancelA()

			a := e.watch(ctxA, "create_a", "/conf/w/a")
			b := e.watch(e.ctx, "create_b", "/conf/w/b")
			cancelA()
			e.drain("a_after_cancel", a, watchQuiet)
			e.mustPut("/conf/w/a", "a")
			e.mustPut("/conf/w/b", "b")
			e.drain("b_still_live", b, watchQuiet)
		}},
		{name: "watch_progress_notify", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/p", clientv3.WithProgressNotify())
			e.mustPut("/conf/w/other", "x")
			e.drainFor("window", wch, progressWindow)
		}},
		{name: "watch_request_progress", run: func(e *env) {
			wch := e.watch(e.ctx, "create", "/conf/w/rp")
			e.mustPut("/conf/w/rp", "x")
			e.mustPut("/conf/w/other", "y")
			e.drain("events", wch, watchQuiet)

			err := e.cli.RequestProgress(e.ctx)
			e.record("request_progress_err", errObs(err))
			e.drain("progress", wch, watchQuiet)
		}},
		{name: "watch_invalid_keys", run: func(e *env) {
			e.watch(e.ctx, "no_leading_slash", "conf/w/k")
			e.watch(e.ctx, "namespace_only", "/conf")
			e.watch(e.ctx, "empty_key", "")
			root := e.watch(e.ctx, "root_prefix", "/", clientv3.WithPrefix())
			all := e.watch(e.ctx, "full_keyspace", "\x00", clientv3.WithFromKey())
			e.mustPut("/conf/w/k", "v")
			e.drain("root_prefix_events", root, watchQuiet)
			e.drain("full_keyspace_events", all, watchQuiet)
		}},
	}
}
