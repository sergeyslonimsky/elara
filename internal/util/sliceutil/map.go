package sliceutil

// Map returns f applied to every element of s, in order. The result has the
// same length as s and is never nil.
func Map[S ~[]E, E, R any](s S, f func(E) R) []R {
	out := make([]R, len(s))
	for i, v := range s {
		out[i] = f(v)
	}

	return out
}
