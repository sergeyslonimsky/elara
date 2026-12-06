// Package conformance is a differential conformance suite for Elara's
// etcd-compatible gRPC port.
//
// The same clientv3 scenarios run against a real embedded etcd server and an
// in-process Elara instance, and the observable results are compared after
// normalisation (revisions relative to a per-scenario baseline, header IDs and
// raft terms dropped, errors compared by rpctypes identity). Deliberate and
// known differences are listed in an explicit allowlist (allowlist_test.go);
// any other difference fails the suite, and an allowlisted difference that no
// longer occurs fails it too, so the list can only shrink deliberately.
//
// The suite lives in its own Go module so the main module never depends on
// the etcd server.
package conformance
