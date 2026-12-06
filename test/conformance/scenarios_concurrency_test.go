package conformance_test

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"time"

	clientv3 "go.etcd.io/etcd/client/v3"
	"go.etcd.io/etcd/client/v3/concurrency"
)

// sessionTTL is the shortest TTL both servers honour as asked; sessions keep
// their lease alive with clientv3's streaming KeepAlive.
const sessionTTL = 2

// newSession opens a concurrency session and records its lease name, so the
// lease IDs embedded in lock/election keys map to stable names.
func (e *env) newSession(step string) *concurrency.Session {
	e.t.Helper()

	s, err := concurrency.NewSession(e.cli, concurrency.WithTTL(sessionTTL), concurrency.WithContext(e.ctx))
	if err != nil {
		e.record(step, map[string]string{"err": errObs(err)})

		return nil
	}

	e.record(step, map[string]string{"lease": e.leaseName(s.Lease())})

	return s
}

// countKeys reports the number of keys under prefix (-1 on error).
func (e *env) countKeys(prefix string) int64 {
	resp, err := e.cli.Get(e.ctx, prefix, clientv3.WithPrefix(), clientv3.WithCountOnly())
	if err != nil {
		return -1
	}

	return resp.Count
}

// ownerKey renders a lock/election key by the session lease that owns it
// ("<prefix>/L1") instead of its hex lease ID.
func (e *env) ownerKey(key string) string {
	i := strings.LastIndex(key, "/")
	if i < 0 {
		return key
	}

	for id, name := range e.leases {
		if key[i+1:] == strconv.FormatInt(int64(id), 16) {
			return key[:i+1] + name
		}
	}

	return key
}

func concurrencyScenarios() []scenario {
	return []scenario{
		{name: "conc_session_keepalive", run: func(e *env) {
			s := e.newSession("session")
			if s == nil {
				return
			}
			defer func() { _ = s.Close() }()

			e.put("put_with_session_lease", "/conf/sess/k", "v", clientv3.WithLease(s.Lease()))

			// Wait past the TTL: only the streaming KeepAlive keeps the key.
			select {
			case <-time.After(2 * sessionTTL * time.Second):
			case <-e.ctx.Done():
			}

			e.get("after_ttl", "/conf/sess/k")
			e.timeToLive("ttl", s.Lease())
		}},
		{name: "conc_mutex", run: concMutex},
		{name: "conc_election", run: concElection},
		{name: "conc_stm", run: func(e *env) {
			incr := func(stm concurrency.STM) error {
				stm.Put("/conf/stm/n", stm.Get("/conf/stm/n")+"+")

				return nil
			}

			var wg sync.WaitGroup

			errs := make([]error, 4)
			for i := range errs {
				wg.Go(func() {
					_, errs[i] = concurrency.NewSTM(e.cli, incr, concurrency.WithAbortContext(e.ctx))
				})
			}

			wg.Wait()

			errStrs := make([]string, 0, len(errs))
			for _, err := range errs {
				errStrs = append(errStrs, errObs(err))
			}

			e.record("stm_errors", errStrs)

			resp, err := e.cli.Get(e.ctx, "/conf/stm/n")
			if err != nil || len(resp.Kvs) != 1 {
				e.record("stm_result", map[string]string{"err": errObs(err)})

				return
			}

			e.record("stm_result", map[string]any{
				"value": string(resp.Kvs[0].GetValue()), "version": resp.Kvs[0].GetVersion(),
			})
		}},
	}
}

func concMutex(e *env) {
	s1, s2 := e.newSession("session_1"), e.newSession("session_2")
	if s1 == nil || s2 == nil {
		return
	}
	defer func() { _ = s1.Close(); _ = s2.Close() }()

	m1 := concurrency.NewMutex(s1, "/conf/lock/m")
	m2 := concurrency.NewMutex(s2, "/conf/lock/m")

	e.record("m1_lock", map[string]string{"err": errObs(m1.Lock(e.ctx))})
	e.record("m1_key", map[string]string{"key": e.ownerKey(m1.Key())})
	e.record("m2_trylock", map[string]string{"err": errObs(m2.TryLock(e.ctx))})

	acquired := make(chan error, 1)
	go func() { acquired <- m2.Lock(e.ctx) }()

	// m2 queues by writing its own key; wait for it, so the unlock below
	// really hands the lock over.
	e.record("m2_queued", map[string]bool{"queued": e.poll(func() bool { return e.countKeys("/conf/lock/m/") == 2 })})

	select {
	case err := <-acquired:
		e.record("m2_acquired_early", map[string]string{"err": errObs(err)})
	default:
		e.record("m2_acquired_early", map[string]bool{"blocked": true})
	}

	e.record("m1_unlock", map[string]string{"err": errObs(m1.Unlock(e.ctx))})

	select {
	case err := <-acquired:
		e.record("m2_acquired", map[string]string{"err": errObs(err)})
	case <-time.After(syncTimeout):
		e.record("m2_acquired", map[string]bool{"timedOut": true})
	}

	resp, err := e.cli.Txn(e.ctx).If(m2.IsOwner()).Commit()
	if err != nil {
		e.record("m2_is_owner", map[string]string{"err": errObs(err)})
	} else {
		e.record("m2_is_owner", map[string]bool{"owner": resp.Succeeded})
	}

	e.record("m2_unlock", map[string]string{"err": errObs(m2.Unlock(e.ctx))})
	e.get("lock_keys_after", "/conf/lock/", clientv3.WithPrefix(), clientv3.WithCountOnly())
}

func concElection(e *env) {
	s1, s2, s3 := e.newSession("session_1"), e.newSession("session_2"), e.newSession("session_observer")
	if s1 == nil || s2 == nil || s3 == nil {
		return
	}
	// s2 is orphaned below and expires on its own.
	defer func() { _ = s1.Close(); _ = s3.Close() }()

	const pfx = "/conf/elect"

	e1 := concurrency.NewElection(s1, pfx)
	e2 := concurrency.NewElection(s2, pfx)
	observer := concurrency.NewElection(s3, pfx)

	leader := func(step string) {
		resp, err := observer.Leader(e.ctx)
		if err != nil {
			e.record(step, map[string]string{"err": errObs(err)})

			return
		}

		e.record(step, map[string]string{"value": string(resp.Kvs[0].GetValue())})
	}

	observed := observer.Observe(e.ctx)
	nextObserved := func(step string) {
		select {
		case resp, ok := <-observed:
			if !ok {
				e.record(step, map[string]bool{"closed": true})

				return
			}

			e.record(step, map[string]string{
				"value": string(resp.Kvs[0].GetValue()),
				"key":   e.ownerKey(string(resp.Kvs[0].GetKey())),
			})
		case <-time.After(syncTimeout):
			e.record(step, map[string]bool{"timedOut": true})
		}
	}

	e.record("e1_campaign", map[string]string{"err": errObs(e1.Campaign(e.ctx, "v1"))})
	nextObserved("observe_1")

	campaigned := make(chan error, 1)
	go func() { campaigned <- e2.Campaign(e.ctx, "v2") }()

	e.record("e2_queued", map[string]bool{"queued": e.poll(func() bool { return e.countKeys(pfx+"/") == 2 })})
	leader("leader_while_queued")

	e.record("e1_proclaim", map[string]string{"err": errObs(e1.Proclaim(e.ctx, "v1b"))})
	nextObserved("observe_proclaim")

	e.record("e1_resign", map[string]string{"err": errObs(e1.Resign(e.ctx))})

	select {
	case err := <-campaigned:
		e.record("e2_campaign", map[string]string{"err": errObs(err)})
	case <-time.After(syncTimeout):
		e.record("e2_campaign", map[string]bool{"timedOut": true})
	}

	nextObserved("observe_2")
	leader("leader_after_resign")

	// Leader loss: stop s2's keepalive; its lease (and leader key) must expire.
	s2.Orphan()

	lost := e.poll(func() bool {
		_, err := observer.Leader(e.ctx)

		return errors.Is(err, concurrency.ErrElectionNoLeader)
	})
	e.record("leader_lost_on_expiry", map[string]bool{"lost": lost})
	leader("leader_after_expiry")
}
