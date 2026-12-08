package conformance_test

import (
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	clientv3 "go.etcd.io/etcd/client/v3"
)

// goldenEnv names a file; when set, every differing step appends a
// tab-separated line "server, scenario/step, Go string literal of Elara's
// observation" to it — the value an allowlist entry pins. Use it to (re)build
// entries after an intended change:
//
//	CONFORMANCE_GOLDEN=/tmp/golden.tsv go test -count=1 ./...
const goldenEnv = "CONFORMANCE_GOLDEN"

var goldenMu sync.Mutex

func writeGolden(t *testing.T, srv server, key, elara string) {
	t.Helper()

	path := os.Getenv(goldenEnv)
	if path == "" {
		return
	}

	goldenMu.Lock()
	defer goldenMu.Unlock()

	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	require.NoError(t, err)

	_, err = fmt.Fprintf(f, "%s\t%s\t%s\n", srv, key, strconv.Quote(elara))
	require.NoError(t, err)
	require.NoError(t, f.Close())
}

// scenario is one clientv3 script. run must be deterministic and must only
// record observations — it runs once per server and the observation lists
// are compared step by step.
type scenario struct {
	name string
	// noAuth skips the auth-enabled Elara variants, token and PAT (APIs whose
	// behaviour under the token interceptor is not a wire-conformance question).
	noAuth bool
	run    func(e *env)
}

// allScenarios is the full table, grouped by API area in scenarios_*_test.go.
func allScenarios() []scenario {
	groups := [][]scenario{
		kvScenarios(), kvOptionScenarios(), kvStreamScenarios(),
		namespaceScenarios(), namespaceNameScenarios(),
		txnScenarios(), leaseScenarios(), watchScenarios(),
		concurrencyScenarios(), miscScenarios(),
	}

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

// TestConformance runs every scenario against a fresh embedded etcd, a fresh
// Elara without client auth and (unless noAuth) two fresh Elaras with the
// production auth interceptor — one logged in with a wildcard writer token,
// one with an unscoped PAT of a user who writes every namespace — and requires each
// Elara variant's normalised observations to equal etcd's, except where the
// allowlist pins a known difference.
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
			_, plain, _ := strings.Cut(key, ":")
			if !strings.Contains(key, ":") {
				plain = key
			}

			scenarioName, _, _ := strings.Cut(plain, "/")
			if !ran[scenarioName] {
				// Filtered out with -run, or misspelt.
				assert.Truef(t, names[scenarioName], "allowlist entry %q names no scenario", key)

				continue
			}

			assert.Truef(t, seen[key], "allowlist entry %q matches no compared step: remove or rename it", key)
		}
	})

	for _, sc := range scenarios {
		t.Run(sc.name, func(t *testing.T) {
			t.Parallel()

			type side struct {
				srv server
				cli *clientv3.Client
			}

			elaraCli := startElara(t)
			etcdCli := startEtcd(t)
			mirrorFixture(t, elaraCli, etcdCli)

			sides := []side{{serverElara, elaraCli}}
			if !sc.noAuth {
				sides = append(sides,
					side{serverElaraAuth, startElaraAuth(t)},
					side{serverElaraPAT, startElaraPAT(t)},
				)
			}

			etcdEnv := newEnv(t, serverEtcd, etcdCli)
			sc.run(etcdEnv)

			for _, sd := range sides {
				elaraEnv := newEnv(t, sd.srv, sd.cli)
				sc.run(elaraEnv)

				steps := mergeSteps(etcdEnv.obs, elaraEnv.obs)

				mu.Lock()
				ran[sc.name] = true
				for _, s := range steps {
					key := sc.name + "/" + s.step
					seen[key] = true
					seen[string(sd.srv)+":"+key] = true
				}
				mu.Unlock()

				t.Run(string(sd.srv), func(t *testing.T) {
					t.Parallel()

					for _, s := range steps {
						t.Run(s.step, func(t *testing.T) {
							t.Parallel()

							compareStep(t, sd.srv, sc.name+"/"+s.step, s.etcd, s.elara)
						})
					}
				})
			}
		})
	}
}

// TestAllowlistPinned keeps the allowlist and testdata/pinned.json in step:
// every entry pins an answer and every pinned answer belongs to an entry.
func TestAllowlistPinned(t *testing.T) {
	t.Parallel()

	for key := range allowlist {
		_, ok := pinned[key]
		assert.Truef(t, ok, "allowlist entry %q has no pinned Elara answer in testdata/pinned.json", key)
	}

	for key := range pinned {
		_, ok := allowlist[key]
		assert.Truef(t, ok, "pinned answer %q has no allowlist entry", key)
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

// lookup finds the allowlist entry for a step on a server variant: a
// variant-specific entry ("elara_auth:scenario/step") wins over the shared one.
func lookup(srv server, key string) (expectedDiff, string, bool) {
	if exp, ok := allowlist[string(srv)+":"+key]; ok {
		return exp, string(srv) + ":" + key, true
	}

	exp, ok := allowlist[key]

	return exp, key, ok
}

// compareStep applies the allowlist to one step:
//   - equal and not listed: pass;
//   - different and not listed: fail;
//   - listed: Elara must answer exactly the pinned value — a different answer
//     fails ("difference changed"), so an entry never hides a new regression
//     at the same step; then pass (deliberate) or skip with the gap reason;
//   - equal but listed: fail — the expected difference did not occur, so the
//     entry is stale (typically: a gap was fixed) and must be removed.
func compareStep(t *testing.T, srv server, key, etcd, elara string) {
	t.Helper()

	exp, entry, listed := lookup(srv, key)

	if etcd != elara {
		writeGolden(t, srv, key, elara)
	}

	if etcd == elara {
		if listed {
			t.Errorf("expected difference did not occur — allowlist entry %q (%s) is stale, remove it\n"+
				"both servers: %s", entry, exp.kind, etcd)
		}

		return
	}

	if !listed {
		t.Errorf("%s differs from etcd (not on the allowlist)\netcd:  %s\nelara: %s", srv, etcd, elara)

		return
	}

	if want := pinned[entry]; elara != want {
		t.Errorf("difference changed — allowlist entry %q pins a different Elara answer\n"+
			"etcd:   %s\npinned: %s\nelara:  %s", entry, etcd, want, elara)

		return
	}

	switch exp.kind {
	case deliberate:
		t.Logf("deliberate difference: %s\netcd:  %s\nelara: %s", exp.reason, etcd, elara)
	case gap:
		t.Skipf("GAP: %s\netcd:  %s\nelara: %s", exp.reason, etcd, elara)
	}
}
