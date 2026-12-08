package sliceutil

// Paginate returns the window of items starting at offset and holding at most
// limit entries. A negative offset counts as zero and a non-positive limit
// means "everything from offset". The result is never nil, so an empty page
// serialises as an empty list.
func Paginate[T any](items []T, offset, limit int) []T {
	offset = max(offset, 0)

	if offset >= len(items) {
		return []T{}
	}

	end := len(items)
	if limit > 0 && offset+limit < end {
		end = offset + limit
	}

	return items[offset:end]
}
