package etcdv3

import (
	"go.etcd.io/etcd/api/v3/version"
)

// Fixed cluster/member identifiers for etcd client compatibility.
// We are a single-instance non-raft implementation, so these are stable stubs.
const (
	clusterID uint64 = 0xe1_61_72_61_0001 // "elara" magic
	memberID  uint64 = 0xe1_61_72_61_0002
	raftTerm  uint64 = 1
)

// etcdVersion is the etcd version Elara claims to speak, reported by
// Maintenance.Status for clients that gate features on it. It is the version
// of the etcd API module Elara is built against, so it moves with that
// dependency; the conformance suite compares Elara with the etcd server of the
// same version.
func etcdVersion() string {
	return version.Version
}

// storageVersion is reported as Maintenance.Status's storage_version. etcd
// reports the major.minor version whose data format its backend holds, with a
// zero patch; Elara's data is in its own format, so it reports the version it
// speaks in the same shape.
func storageVersion() string {
	return version.Cluster(etcdVersion()) + ".0"
}
