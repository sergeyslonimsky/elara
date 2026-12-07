package domain

// Revision identifies one change in the store's history.
//
// Main is the revision a write transaction commits at: every write in one
// transaction shares it, and it is the only part the etcd-compatible API and
// ConnectRPC ever expose (ModRevision, CreateRevision, response headers).
// Sub orders the individual changes within that transaction, starting at 0;
// it is internal and exists so the changes of one revision keep their own
// records and their order.
type Revision struct {
	Main int64
	Sub  int64
}
