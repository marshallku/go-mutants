// Package money does arithmetic on amounts in cents.
package money

func Clamp(n, lo, hi int) int {
	if n < lo {
		return lo
	}
	if n > hi {
		return hi
	}
	return n
}

// Percent returns pct percent of cents, rounded down.
func Percent(cents, pct int) int {
	return cents * pct / 100
}

// IsDebt reports whether an amount is owed.
func IsDebt(cents int) bool {
	return cents < 0
}
