package storage

// PurgeBatch is the outcome of one bounded purge step over a bucket walked in
// key order.
type PurgeBatch struct {
	// Deleted is how many rows the step removed.
	Deleted int
	// Next is the last key the step examined, to resume after in the next
	// step. Empty once the walk has reached the end of the bucket.
	Next string
}
