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
	"google.golang.org/protobuf/proto"
)

const (
	// syncTimeout bounds every wait for an expected server reaction (a
	// sentinel event, a created response, a progress notification, a lease
	// expiry). It is a ceiling, never a pause: waits end as soon as the
	// awaited thing happens.
	syncTimeout = 10 * time.Second
	// pollInterval is the step of the deadline-bounded polling loops.
	pollInterval = 25 * time.Millisecond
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
// the sides. Revisions are reported relative to base (the store revision when
// the scenario started), lease IDs as L1, L2, … in order of first appearance,
// so differences in absolute numbers between the servers vanish.
type env struct {
	t *testing.T
	// ctx is t.Context(), kept as a field because nearly every scenario line
	// uses it.
	ctx    context.Context //nolint:containedctx // same lifetime as env: one scenario run
	cli    *clientv3.Client
	server server
	base   int64
	leases map[clientv3.LeaseID]string
	obs    []observation
	steps  map[string]bool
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
		steps:  map[string]bool{},
	}
}

// facetOf maps a JSON field name to the facet it is recorded under. Every
// recorded value is split into up to four steps so a known difference in one
// aspect does not mask the rest:
//   - "<step>" — everything not listed here;
//   - "<step>.revs" — revision fields (rev, create, mod, compactRev);
//   - "<step>.count" — count and more;
//   - "<step>.ids" — raw watch IDs.
var facetOf = map[string]string{
	"rev": ".revs", "create": ".revs", "mod": ".revs", "compactRev": ".revs",
	"count": ".count", "more": ".count",
	"watchId": ".ids",
}

// facetOrder fixes the order facets are recorded in.
var facetOrder = []string{".revs", ".count", ".ids"}

// record stores v under step (split into facets). A step name must be unique
// within a scenario.
func (e *env) record(step string, v any) {
	e.t.Helper()

	b, err := json.Marshal(v)
	require.NoError(e.t, err)

	var tree any
	require.NoError(e.t, json.Unmarshal(b, &tree))

	main, facets := splitFacets(tree)

	e.add(step, main)

	for _, suffix := range facetOrder {
		if f, ok := facets[suffix]; ok {
			e.add(step+suffix, f)
		}
	}
}

func (e *env) add(step string, v any) {
	e.t.Helper()

	require.Falsef(e.t, e.steps[step], "duplicate step %q", step)
	e.steps[step] = true

	b, err := json.Marshal(v)
	require.NoError(e.t, err)

	e.obs = append(e.obs, observation{step: step, value: string(b)})
}

// splitFacets separates facet fields from the rest of a JSON tree, keeping
// their position (map keys, array indexes) so each facet stays readable. A
// facet with no fields at all is absent from the returned map.
func splitFacets(v any) (any, map[string]any) {
	switch x := v.(type) {
	case map[string]any:
		main := map[string]any{}
		facets := map[string]map[string]any{}

		put := func(suffix, k string, val any) {
			if facets[suffix] == nil {
				facets[suffix] = map[string]any{}
			}

			facets[suffix][k] = val
		}

		for k, child := range x {
			if suffix, ok := facetOf[k]; ok {
				put(suffix, k, child)

				continue
			}

			m, sub := splitFacets(child)
			main[k] = m

			for suffix, f := range sub {
				put(suffix, k, f)
			}
		}

		out := make(map[string]any, len(facets))
		for suffix, f := range facets {
			out[suffix] = f
		}

		return main, out
	case []any:
		main := make([]any, len(x))
		facets := map[string][]any{}

		for i, child := range x {
			m, sub := splitFacets(child)
			main[i] = m

			for suffix, f := range sub {
				if facets[suffix] == nil {
					facets[suffix] = make([]any, len(x))
				}

				facets[suffix][i] = f
			}
		}

		out := make(map[string]any, len(facets))
		for suffix, f := range facets {
			out[suffix] = f
		}

		return main, out
	default:
		return v, nil
	}
}

// rev returns the absolute revision n writes after the scenario baseline.
func (e *env) rev(n int64) int64 { return e.base + n }

// normRev renders a key's create/mod revision relative to the baseline: "0"
// for the zero revision (absent), "pre" for anything at or before the
// baseline (seed data, whose absolute revisions and write order differ
// between servers), "+N" otherwise.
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

// headerRev is normRev for a response header, where the baseline itself is a
// meaningful answer ("+0": nothing written since the scenario started).
func (e *env) headerRev(h *pb.ResponseHeader) string {
	if r := h.GetRevision(); r == e.base {
		return "+0"
	}

	return e.normRev(h.GetRevision())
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
	Count int64    `json:"count,omitempty"`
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
	out := txnObs{Succeeded: r.GetSucceeded()}
	if r.GetHeader() != nil {
		out.Rev = e.headerRev(r.GetHeader())
	} else {
		out.Rev = "no header"
	}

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

// chunkObs is the shape of one RangeStream chunk: how many keys it carries
// and whether it carries the header, which etcd sends on the last chunk only.
type chunkObs struct {
	Kvs    int  `json:"kvs"`
	Header bool `json:"header,omitempty"`
}

// getStream runs a streaming Get and records two steps: "<step>" is the merge
// of every chunk, which must equal the RangeResponse a plain Get gives, and
// "<step>.chunks" is how the result was cut into chunks.
func (e *env) getStream(step, key string, opts ...clientv3.OpOption) {
	e.t.Helper()

	stream, err := e.cli.GetStream(e.ctx, key, opts...)
	if err != nil {
		e.record(step, rangeObs{Err: errObs(err)})

		return
	}

	merged := &pb.RangeResponse{}

	var chunks []chunkObs

	for chunk := range stream {
		if err := chunk.Err(); err != nil {
			e.record(step, rangeObs{Err: errObs(err)})

			return
		}

		chunks = append(chunks, chunkObs{Kvs: len(chunk.GetKvs()), Header: chunk.GetHeader() != nil})
		proto.Merge(merged, chunk.RangeResponse)
	}

	e.record(step, e.rangeResp(merged))
	e.record(step+".chunks", chunks)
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

func (e *env) mustDelete(key string, opts ...clientv3.OpOption) {
	e.t.Helper()

	_, err := e.cli.Delete(e.ctx, key, opts...)
	require.NoErrorf(e.t, err, "%s: setup delete %q", e.server, key)
}

// poll calls cond every pollInterval until it returns true or syncTimeout
// passes, and reports whether cond became true.
func (e *env) poll(cond func() bool) bool {
	deadline := time.Now().Add(syncTimeout)

	for {
		if cond() {
			return true
		}

		if time.Now().After(deadline) {
			return false
		}

		select {
		case <-e.ctx.Done():
			return false
		case <-time.After(pollInterval):
		}
	}
}
