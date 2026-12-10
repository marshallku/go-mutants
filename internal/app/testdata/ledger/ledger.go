// Package ledger sums account entries.
package ledger

func Balance(entries []int) int {
	total := 0
	for _, e := range entries {
		total += e
	}
	return total
}

func Overdrawn(entries []int) bool {
	if Balance(entries) < 0 {
		return true
	}
	return false
}
