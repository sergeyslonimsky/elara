package conformance_test

import (
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// scenario is one clientv3 script. run must be deterministic and must only
// record observations — it runs once per server and the two observation
// lists are compared step by step.
type scenario struct {
	name string
	run  func(e *env)
}

// allScenarios is the full table, grouped by API area in scenarios_*_test.go.
func allScenarios() []scenario {
	groups := [][]scenario{kvScenarios(), txnScenarios(), leaseScenarios(), watchScenarios(), miscScenarios()}

	var n int
	for _, g := range groups {
		n += len(g)
	}

	out := make([]scenario, 0, n)
	for _, g := range groups {
		out = append(out, g...)
	}

	return out
}

// TestConformance runs every scenario against a fresh embedded etcd and a
// fresh Elara and requires identical normalised observations, except where
// the allowlist says otherwise.
func TestConformance(t *testing.T) {
	t.Parallel()

	scenarios := allScenarios()

	names := map[string]bool{}
	for _, sc := range scenarios {
		require.Falsef(t, names[sc.name], "duplicate scenario %q", sc.name)
		names[sc.name] = true
	}

	var (
		mu   sync.Mutex
		seen = map[string]bool{}
		ran  = map[string]bool{}
	)

	// Parallel sub-tests finish before the parent's cleanup runs, so this is
	// where an allowlist entry that names a step no scenario produced is
	// caught (a renamed or deleted step must take its entry with it).
	t.Cleanup(func() {
		mu.Lock()
		defer mu.Unlock()

		for key := range allowlist {
			scenarioName, _, _ := strings.Cut(key, "/")
			if !ran[scenarioName] {
				// Filtered out with -run, or misspelt; a misspelt scenario
				// is caught by the names check below.
				assert.Truef(t, names[scenarioName], "allowlist entry %q names no scenario", key)

				continue
			}

			assert.Truef(t, seen[key], "allowlist entry %q matches no scenario step: remove or rename it", key)
		}
	})

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()

			elaraCli := startElara(t)
			etcdCli := startEtcd(t)
			mirrorFixture(t, elaraCli, etcdCli)

			etcdEnv := newEnv(t, serverEtcd, etcdCli)
			sc.run(etcdEnv)

			elaraEnv := newEnv(t, serverElara, elaraCli)
			sc.run(elaraEnv)

			steps := mergeSteps(etcdEnv.obs, elaraEnv.obs)

			mu.Lock()
			ran[sc.name] = true
			for _, s := range steps {
				seen[sc.name+"/"+s.step] = true
			}
			mu.Unlock()

			for _, s := range steps {
				t.Run(s.step, func(t *testing.T) {
					t.Parallel()

					compareStep(t, sc.name+"/"+s.step, s.etcd, s.elara)
				})
			}
		})
	}
}

type stepPair struct {
	step  string
	etcd  string
	elara string
}

// missing marks a step one side recorded and the other did not.
const missing = "<step not recorded>"

// mergeSteps pairs observations by step name in etcd's order, followed by any
// steps only Elara recorded.
func mergeSteps(etcdObs, elaraObs []observation) []stepPair {
	elaraByStep := make(map[string]string, len(elaraObs))
	for _, o := range elaraObs {
		elaraByStep[o.step] = o.value
	}

	out := make([]stepPair, 0, len(etcdObs))
	used := map[string]bool{}

	for _, o := range etcdObs {
		v, ok := elaraByStep[o.step]
		if !ok {
			v = missing
		}

		out = append(out, stepPair{step: o.step, etcd: o.value, elara: v})
		used[o.step] = true
	}

	for _, o := range elaraObs {
		if !used[o.step] {
			out = append(out, stepPair{step: o.step, etcd: missing, elara: o.value})
		}
	}

	return out
}

// compareStep applies the allowlist to one step:
//   - equal and not listed: pass;
//   - different and not listed: fail;
//   - different and listed: pass (deliberate) or skip with the gap reason;
//   - equal but listed: fail — the expected difference did not occur, so the
//     entry is stale (typically: a gap was fixed) and must be removed.
func compareStep(t *testing.T, key, etcd, elara string) {
	t.Helper()

	exp, listed := allowlist[key]

	if etcd == elara {
		if listed {
			t.Errorf("expected difference did not occur — allowlist entry %q (%s) is stale, remove it\n"+
				"both servers: %s", key, exp.kind, etcd)
		}

		return
	}

	if !listed {
		t.Errorf("Elara differs from etcd (not on the allowlist)\netcd:  %s\nelara: %s", etcd, elara)

		return
	}

	switch exp.kind {
	case deliberate:
		t.Logf("deliberate difference: %s\netcd:  %s\nelara: %s", exp.reason, etcd, elara)
	case gap:
		t.Skipf("GAP: %s\netcd:  %s\nelara: %s", exp.reason, etcd, elara)
	}
}
