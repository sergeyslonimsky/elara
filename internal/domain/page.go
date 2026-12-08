package domain

// DefaultPageLimit is the page size a list query gets when the caller leaves
// the limit unset.
const DefaultPageLimit = 20

// PageParams is the offset/limit window and sort order of a list query.
type PageParams struct {
	Limit  int
	Offset int
	Sort   SortParams
}

// WithDefaults returns p with a non-positive Limit replaced by
// DefaultPageLimit.
func (p PageParams) WithDefaults() PageParams {
	if p.Limit <= 0 {
		p.Limit = DefaultPageLimit
	}

	return p
}

// Page is one window of a list. Items is never nil, so an empty page
// serialises as an empty list rather than null.
type Page[T any] struct {
	Items  []T
	Total  int
	Limit  int
	Offset int
}

// EmptyPage returns a page with no items that echoes the window of p.
func EmptyPage[T any](p PageParams) Page[T] {
	return Page[T]{
		Items:  []T{},
		Limit:  p.Limit,
		Offset: p.Offset,
	}
}
