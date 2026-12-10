// Package batcher splits work into batches of a bounded size.
package batcher

// Sizes returns the sizes of the batches that n items fill when no batch holds more than limit of them.
func Sizes(n, limit int) []int {
	var sizes []int
	for n > 0 {
		take := min(n, limit)
		sizes = append(sizes, take)
		n -= take
	}
	return sizes
}
