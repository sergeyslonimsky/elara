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

// RevisionRecord is the state of one key as one change left it: a live value,
// or a tombstone when the change deleted the key. Every change to a key appends
// exactly one record, so a key's records answer "what did it look like at
// revision R" — the last record at or before R.
//
// Version, CreateRev and Lease follow etcd: Version counts the modifications
// since the key's current generation was created (a create is 1), CreateRev is
// the main revision that created that generation, and Lease is the lease
// attached by this change, 0 when none. A tombstone carries none of them: it
// ends a generation, and a later put starts the next one at Version 1.
type RevisionRecord struct {
	Key       KeyRef
	Rev       Revision
	Deleted   bool
	Value     []byte
	Version   int64
	CreateRev int64
	Lease     int64
	// PrevRev is the revision of this key's previous record, live or
	// tombstone; zero when this is the key's first record.
	PrevRev Revision
}

// RevisionBounds is the range of main revisions the store can answer: from
// Compacted up to Current, both included. History below Compacted has been
// discarded; Compacted itself stays readable, and a watch may start there.
// Compacted is 0 while nothing has been discarded.
type RevisionBounds struct {
	Current   int64
	Compacted int64
}

// RevisionPage is one page of the store's history in commit order — by main
// revision, then by the order the transaction made its changes — together
// with the bounds the store had when the page was read. A page never splits a
// main revision.
//
// Prev, when requested, holds the state each change's key had before the
// change's main revision — what etcd sends as an event's PrevKv — keyed by the
// change's revision. A change has no entry when it created its key, when the
// key did not exist before its revision, or when that state lies below the
// compacted revision.
type RevisionPage struct {
	Bounds  RevisionBounds
	Records []*RevisionRecord
	Prev    map[Revision]*RevisionRecord
}
