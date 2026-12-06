package conformance_test

import (
	"slices"
	"time"

	pb "go.etcd.io/etcd/api/v3/etcdserverpb"
	clientv3 "go.etcd.io/etcd/client/v3"
)

// missingLease is a lease ID neither server has granted.
const missingLease clientv3.LeaseID = 0x7eadbeef

// explicitLease is a client-chosen lease ID for the raw LeaseGrant scenario.
const explicitLease = 0x1234abcd

// leaseTTL is long enough that no lease in the non-expiry scenarios runs out,
// and above etcd's minimum lease TTL so it is not clamped.
const leaseTTL = 60

// expiryTTL is the shortest TTL both servers grant as asked (etcd's minimum
// with default election settings is 2s).
const expiryTTL = 2

type grantObs struct {
	Err string `json:"err,omitempty"`
	ID  string `json:"id,omitempty"`
	TTL int64  `json:"ttl"`
}

type ttlObs struct {
	Err        string `json:"err,omitempty"`
	ID         string `json:"id,omitempty"`
	GrantedTTL int64  `json:"grantedTtl"`
	// Remaining is the remaining TTL bucketed: "expired" (-1), "live"
	// (0 < ttl <= granted) or the raw value when neither, since the exact
	// remaining seconds depend on timing.
	Remaining string   `json:"remaining"`
	Keys      []string `json:"keys,omitempty"`
}

type keepAliveObs struct {
	Err string `json:"err,omitempty"`
	ID  string `json:"id,omitempty"`
	TTL int64  `json:"ttl"`
}

type revokeObs struct {
	Err string `json:"err,omitempty"`
}

func (e *env) grant(step string, ttl int64) clientv3.LeaseID {
	e.t.Helper()

	resp, err := e.cli.Grant(e.ctx, ttl)
	if err != nil {
		e.record(step, grantObs{Err: errObs(err)})

		return clientv3.NoLease
	}

	e.record(step, grantObs{ID: e.leaseName(resp.ID), TTL: resp.TTL, Err: resp.Error})

	return resp.ID
}

func (e *env) timeToLive(step string, id clientv3.LeaseID) {
	e.t.Helper()

	resp, err := e.cli.TimeToLive(e.ctx, id, clientv3.WithAttachedKeys())
	if err != nil {
		e.record(step, ttlObs{Err: errObs(err)})

		return
	}

	o := ttlObs{ID: e.leaseName(resp.ID), GrantedTTL: resp.GrantedTTL}

	switch {
	case resp.TTL == -1:
		o.Remaining = "expired"
	// 0 is live too: a server may round the remaining time down, and the
	// sub-second remainder of a just-renewed short lease is timing, not
	// semantics (-1 is the expired answer).
	case resp.TTL >= 0 && resp.TTL <= resp.GrantedTTL:
		o.Remaining = "live"
	default:
		o.Remaining = time.Duration(resp.TTL * int64(time.Second)).String()
	}

	for _, k := range resp.Keys {
		o.Keys = append(o.Keys, string(k))
	}

	// etcd returns attached keys in map order: the set is the contract.
	slices.Sort(o.Keys)

	e.record(step, o)
}

func (e *env) keepAliveOnce(step string, id clientv3.LeaseID) {
	e.t.Helper()

	resp, err := e.cli.KeepAliveOnce(e.ctx, id)
	if err != nil {
		e.record(step, keepAliveObs{Err: errObs(err)})

		return
	}

	e.record(step, keepAliveObs{ID: e.leaseName(resp.ID), TTL: resp.TTL})
}

func (e *env) revoke(step string, id clientv3.LeaseID) {
	e.t.Helper()

	_, err := e.cli.Revoke(e.ctx, id)
	e.record(step, revokeObs{Err: errObs(err)})
}

func (e *env) leaseList(step string) {
	e.t.Helper()

	resp, err := e.cli.Leases(e.ctx)
	if err != nil {
		e.record(step, map[string]string{"err": errObs(err)})

		return
	}

	ids := make([]string, 0, len(resp.Leases))
	for _, l := range resp.Leases {
		ids = append(ids, e.leaseName(l.ID))
	}

	e.record(step, map[string][]string{"leases": ids})
}

// rawGrant sends LeaseGrant with a client-chosen ID, which clientv3.Grant
// cannot express.
func (e *env) rawGrant(step string, id, ttl int64) {
	e.t.Helper()

	resp, err := pb.NewLeaseClient(e.cli.ActiveConnection()).LeaseGrant(e.ctx, &pb.LeaseGrantRequest{TTL: ttl, ID: id})
	if err != nil {
		e.record(step, grantObs{Err: errObs(err)})

		return
	}

	e.record(step, grantObs{ID: e.leaseName(clientv3.LeaseID(resp.GetID())), TTL: resp.GetTTL(), Err: resp.GetError()})
}

func leaseScenarios() []scenario {
	return []scenario{
		{name: "lease_lifecycle", run: func(e *env) {
			id := e.grant("grant", leaseTTL)
			e.put("put_with_lease", "/conf/lease/a", "a", clientv3.WithLease(id))
			e.put("put_with_lease_second_key", "/conf/lease/b", "b", clientv3.WithLease(id))
			e.get("get_leased", "/conf/lease/", clientv3.WithPrefix())
			e.keepAliveOnce("keepalive_once", id)
			e.timeToLive("ttl_with_keys", id)
			e.leaseList("leases")
			e.put("put_detach_lease", "/conf/lease/b", "b2")
			e.timeToLive("ttl_after_detach", id)
			e.revoke("revoke", id)
			e.get("after_revoke", "/conf/lease/", clientv3.WithPrefix())
			e.timeToLive("ttl_after_revoke", id)
			e.keepAliveOnce("keepalive_after_revoke", id)
			e.revoke("revoke_again", id)
			e.leaseList("leases_after_revoke")
		}},
		{name: "lease_revoke_watch", run: func(e *env) {
			id := e.grant("grant", leaseTTL)
			e.mustPut("/conf/lease/a", "a", clientv3.WithLease(id))
			e.mustPut("/conf/lease/b", "b", clientv3.WithLease(id))
			wch := e.watch(e.ctx, "create", "/conf/lease/", clientv3.WithPrefix(), clientv3.WithPrevKV())
			e.revoke("revoke", id)
			e.sync("events", wch, "/conf/lease/~sentinel", "DELETE")
		}},
		{name: "lease_expiry", run: func(e *env) {
			id := e.grant("grant", expiryTTL)
			granted := time.Now()

			e.put("put_with_lease", "/conf/lease/exp", "x", clientv3.WithLease(id))
			wch := e.watch(e.ctx, "create", "/conf/lease/", clientv3.WithPrefix(), clientv3.WithPrevKV())
			e.get("before_expiry", "/conf/lease/exp")

			// Poll until the key is gone. "early" catches a lease that expires
			// before its TTL (measured from the grant response, which is after
			// the server's own grant time, so the margin only covers clock
			// granularity).
			expired := e.poll(func() bool {
				resp, err := e.cli.Get(e.ctx, "/conf/lease/exp", clientv3.WithCountOnly())

				return err == nil && resp.Count == 0
			})
			early := time.Since(granted) < time.Duration(expiryTTL)*time.Second-200*time.Millisecond
			e.record("expiry", map[string]bool{"expired": expired, "early": early})

			e.timeToLive("ttl_after_expiry", id)
			e.sync("events", wch, "/conf/lease/~sentinel", "DELETE")
		}},
		{name: "lease_errors", run: func(e *env) {
			e.revoke("revoke_missing", missingLease)
			e.keepAliveOnce("keepalive_missing", missingLease)
			e.timeToLive("ttl_missing", missingLease)
			e.put("put_missing_lease", "/conf/lease/x", "x", clientv3.WithLease(missingLease))
			e.rawGrant("grant_explicit_id", explicitLease, leaseTTL)
			e.rawGrant("grant_existing_id", explicitLease, leaseTTL)
			e.grant("grant_zero_ttl", 0)
			e.grant("grant_negative_ttl", -5)
			e.grant("grant_below_min_ttl", 1)
		}},
	}
}
