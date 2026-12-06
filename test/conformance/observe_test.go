package conformance_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
	pb "go.etcd.io/etcd/api/v3/etcdserverpb"
	"go.etcd.io/etcd/api/v3/mvccpb"
	"go.etcd.io/etcd/api/v3/v3rpc/rpctypes"
	clientv3 "go.etcd.io/etcd/client/v3"
	"google.golang.org/grpc/status"
)

const (
	// watchQuiet is how long a watch must stay silent before a drain decides
	// no more responses are coming.
	watchQuiet = 400 * time.Millisecond
	// watchMax caps a single drain so a chatty watch cannot hang a scenario.
	watchMax = 5 * time.Second
	// createdTimeout bounds the wait for a watch's created (or refused) response.
	createdTimeout = 3 * time.Second
)

// observation is one named, normalised result of a scenario step. Value is a
// canonical JSON rendering so the two sides compare as strings and a
// difference prints readably.
type observation struct {
	step  string
	value string
}

// env is what a scenario runs against: one server's client plus the
// normalisation state for that run.
//
// Scenarios never assert; they record observations and the runner compares
// the two sides. Revisions are reported relative to base (the store revision
// when the scenario started), lease IDs as L1, L2, … in order of first
// appearance, so differences in absolute numbers between the servers vanish.
type env struct {
	t *testing.T
	// ctx is t.Context(), kept as a field because every scenario line uses it.
	ctx    context.Context //nolint:containedctx // same lifetime as env: one scenario run
	cli    *clientv3.Client
	server server
	base   int64
	leases map[clientv3.LeaseID]string
	obs    []observation
}

func newEnv(t *testing.T, srv server, cli *clientv3.Client) *env {
	t.Helper()

	resp, err := cli.Get(t.Context(), "/conf/")
	require.NoError(t, err)

	return &env{
		t:      t,
		ctx:    t.Context(),
		cli:    cli,
		server: srv,
		base:   resp.Header.GetRevision(),
		leases: map[clientv3.LeaseID]string{},
	}
}

// record stores v under step. A step name must be unique within a scenario.
func (e *env) record(step string, v any) {
	e.t.Helper()

	b, err := json.Marshal(v)
	require.NoError(e.t, err)

	for _, o := range e.obs {
		require.NotEqualf(e.t, step, o.step, "duplicate step %q", step)
	}

	e.obs = append(e.obs, observation{step: step, value: string(b)})
}

// rev returns the absolute revision n writes after the scenario baseline.
func (e *env) rev(n int64) int64 { return e.base + n }

// normRev renders an absolute revision relative to the baseline: "0" for the
// zero revision (absent), "pre" for anything at or before the baseline (seed
// data, whose absolute revision differs between servers), "+N" otherwise.
func (e *env) normRev(r int64) string {
	switch {
	case r == 0:
		return "0"
	case r <= e.base:
		return "pre"
	default:
		return "+" + strconv.FormatInt(r-e.base, 10)
	}
}

// headerRev is normRev for a response header revision, which may legitimately
// equal the baseline ("+0").
func (e *env) headerRev(h *pb.ResponseHeader) string {
	r := h.GetRevision()
	if r == e.base {
		return "+0"
	}

	return e.normRev(r)
}

func (e *env) leaseName(id clientv3.LeaseID) string {
	if id == clientv3.NoLease {
		return ""
	}

	if n, ok := e.leases[id]; ok {
		return n
	}

	n := "L" + strconv.Itoa(len(e.leases)+1)
	e.leases[id] = n

	return n
}

// errObs renders an error by its etcd identity: the gRPC code plus the
// rpctypes description clientv3 uses for errors.Is matching.
func errObs(err error) string {
	if err == nil {
		return ""
	}

	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return "context: " + err.Error()
	}

	if ee, ok := errors.AsType[rpctypes.EtcdError](rpctypes.Error(err)); ok {
		return fmt.Sprintf("%s: %s", ee.Code(), ee.Error())
	}

	return fmt.Sprintf("%s: %s", status.Code(err), rpctypes.ErrorDesc(err))
}

type kvObs struct {
	Key     string `json:"key"`
	Value   string `json:"value,omitempty"`
	Create  string `json:"create"`
	Mod     string `json:"mod"`
	Version int64  `json:"version"`
	Lease   string `json:"lease,omitempty"`
}

func (e *env) kv(kv *mvccpb.KeyValue) *kvObs {
	if kv == nil {
		return nil
	}

	return &kvObs{
		Key:     string(kv.GetKey()),
		Value:   string(kv.GetValue()),
		Create:  e.normRev(kv.GetCreateRevision()),
		Mod:     e.normRev(kv.GetModRevision()),
		Version: kv.GetVersion(),
		Lease:   e.leaseName(clientv3.LeaseID(kv.GetLease())),
	}
}

func (e *env) kvs(in []*mvccpb.KeyValue) []*kvObs {
	out := make([]*kvObs, 0, len(in))
	for _, kv := range in {
		out = append(out, e.kv(kv))
	}

	return out
}

type rangeObs struct {
	Err   string   `json:"err,omitempty"`
	Rev   string   `json:"rev,omitempty"`
	Kvs   []*kvObs `json:"kvs,omitempty"`
	More  bool     `json:"more,omitempty"`
	Count int64    `json:"count"`
}

func (e *env) rangeResp(r *pb.RangeResponse) rangeObs {
	return rangeObs{Rev: e.headerRev(r.GetHeader()), Kvs: e.kvs(r.GetKvs()), More: r.GetMore(), Count: r.GetCount()}
}

type putObs struct {
	Err    string `json:"err,omitempty"`
	Rev    string `json:"rev,omitempty"`
	PrevKv *kvObs `json:"prevKv,omitempty"`
}

func (e *env) putResp(r *pb.PutResponse) putObs {
	return putObs{Rev: e.headerRev(r.GetHeader()), PrevKv: e.kv(r.GetPrevKv())}
}

type deleteObs struct {
	Err     string   `json:"err,omitempty"`
	Rev     string   `json:"rev,omitempty"`
	Deleted int64    `json:"deleted"`
	PrevKvs []*kvObs `json:"prevKvs,omitempty"`
}

func (e *env) deleteResp(r *pb.DeleteRangeResponse) deleteObs {
	return deleteObs{Rev: e.headerRev(r.GetHeader()), Deleted: r.GetDeleted(), PrevKvs: e.kvs(r.GetPrevKvs())}
}

type txnObs struct {
	Err       string `json:"err,omitempty"`
	Rev       string `json:"rev,omitempty"`
	Succeeded bool   `json:"succeeded"`
	Responses []any  `json:"responses,omitempty"`
}

func (e *env) txnResp(r *pb.TxnResponse) txnObs {
	out := txnObs{Rev: e.headerRev(r.GetHeader()), Succeeded: r.GetSucceeded()}

	for _, op := range r.GetResponses() {
		switch {
		case op.GetResponseRange() != nil:
			out.Responses = append(out.Responses, map[string]any{"range": e.rangeResp(op.GetResponseRange())})
		case op.GetResponsePut() != nil:
			out.Responses = append(out.Responses, map[string]any{"put": e.putResp(op.GetResponsePut())})
		case op.GetResponseDeleteRange() != nil:
			out.Responses = append(out.Responses, map[string]any{"delete": e.deleteResp(op.GetResponseDeleteRange())})
		case op.GetResponseTxn() != nil:
			out.Responses = append(out.Responses, map[string]any{"txn": e.txnResp(op.GetResponseTxn())})
		default:
			out.Responses = append(out.Responses, "empty")
		}
	}

	return out
}

// get, put, del and txn run one KV call and record its normalised outcome.

func (e *env) get(step, key string, opts ...clientv3.OpOption) {
	e.t.Helper()

	resp, err := e.cli.Get(e.ctx, key, opts...)
	if err != nil {
		e.record(step, rangeObs{Err: errObs(err)})

		return
	}

	e.record(step, e.rangeResp((*pb.RangeResponse)(resp)))
}

func (e *env) put(step, key, val string, opts ...clientv3.OpOption) {
	e.t.Helper()

	resp, err := e.cli.Put(e.ctx, key, val, opts...)
	if err != nil {
		e.record(step, putObs{Err: errObs(err)})

		return
	}

	e.record(step, e.putResp((*pb.PutResponse)(resp)))
}

func (e *env) del(step, key string, opts ...clientv3.OpOption) {
	e.t.Helper()

	resp, err := e.cli.Delete(e.ctx, key, opts...)
	if err != nil {
		e.record(step, deleteObs{Err: errObs(err)})

		return
	}

	e.record(step, e.deleteResp((*pb.DeleteRangeResponse)(resp)))
}

func (e *env) txn(step string, cmps []clientv3.Cmp, then, els []clientv3.Op) {
	e.t.Helper()

	resp, err := e.cli.Txn(e.ctx).If(cmps...).Then(then...).Else(els...).Commit()
	if err != nil {
		e.record(step, txnObs{Err: errObs(err)})

		return
	}

	e.record(step, e.txnResp((*pb.TxnResponse)(resp)))
}

// mustPut writes setup data that is not itself an observation; a failure
// here means the scenario cannot run at all on this server.
func (e *env) mustPut(key, val string, opts ...clientv3.OpOption) {
	e.t.Helper()

	_, err := e.cli.Put(e.ctx, key, val, opts...)
	require.NoErrorf(e.t, err, "%s: setup put %q", e.server, key)
}

type eventObs struct {
	Type   string `json:"type"`
	Kv     *kvObs `json:"kv"`
	PrevKv *kvObs `json:"prevKv,omitempty"`
}

// watchObs is the flattened content of every response a watch delivered in a
// drain window. Events are flattened because servers may batch them into
// responses differently, which is not observable through the etcd contract.
type watchObs struct {
	Created      bool       `json:"created,omitempty"`
	Canceled     bool       `json:"canceled,omitempty"`
	CancelReason string     `json:"cancelReason,omitempty"`
	CompactRev   string     `json:"compactRev,omitempty"`
	Err          string     `json:"err,omitempty"`
	Progress     bool       `json:"progress,omitempty"`
	ProgressRev  string     `json:"progressRev,omitempty"`
	Events       []eventObs `json:"events,omitempty"`
	Closed       bool       `json:"closed,omitempty"`
	TimedOut     bool       `json:"timedOut,omitempty"`
}

func (e *env) addWatchResp(o *watchObs, r *clientv3.WatchResponse) {
	if r.Created {
		o.Created = true
	}

	if r.Canceled {
		o.Canceled = true
		o.CancelReason = r.CancelReason
	}

	if r.CompactRevision != 0 {
		o.CompactRev = e.normRev(r.CompactRevision)
	}

	if err := r.Err(); err != nil {
		o.Err = errObs(err)
	}

	if r.IsProgressNotify() {
		o.Progress = true
		o.ProgressRev = e.headerRev(r.Header)
	}

	for _, ev := range r.Events {
		o.Events = append(o.Events, eventObs{
			Type:   ev.GetType().String(),
			Kv:     e.kv(ev.GetKv()),
			PrevKv: e.kv(ev.GetPrevKv()),
		})
	}
}

// watch opens a watch with a created notification and records the first
// response under step (normally {created:true}; a refused watch shows up here
// as canceled). Waiting for the created response guarantees later writes are
// seen by the watch.
func (e *env) watch(
	ctx context.Context,
	step, key string,
	opts ...clientv3.OpOption,
) clientv3.WatchChan {
	e.t.Helper()

	wch := e.cli.Watch(ctx, key, append(opts, clientv3.WithCreatedNotify())...)

	var o watchObs

	select {
	case r, ok := <-wch:
		if !ok {
			o.Closed = true

			break
		}

		e.addWatchResp(&o, &r)
	case <-time.After(createdTimeout):
		o.TimedOut = true
	}

	e.record(step, o)

	return wch
}

// drain collects watch responses until the watch stays quiet for quiet (or
// the channel closes) and records them under step.
func (e *env) drain(step string, wch clientv3.WatchChan, quiet time.Duration) {
	e.t.Helper()

	var o watchObs

	deadline := time.After(watchMax)

loop:
	for {
		select {
		case r, ok := <-wch:
			if !ok {
				o.Closed = true

				break loop
			}

			e.addWatchResp(&o, &r)
		case <-time.After(quiet):
			break loop
		case <-deadline:
			break loop
		}
	}

	e.record(step, o)
}
