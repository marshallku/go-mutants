// Package paths holds functions whose tests execute only some of their statements.
package paths

import "fmt"

type pair struct{ a, b int }

func Wide(x int) pair {
	if x > 10 {
		return pair{
			a: x,
			b: x,
		}
	}
	return pair{a: 1}
}

// FirstNegative returns the first value below zero, or 0.
func FirstNegative(values []int) int {
	for _, v := range values {
		if v < 0 {
			return v
		}
	}
	return 0
}

// CountUpTo counts values, or returns -1 at the first one above limit.
func CountUpTo(values []int, limit int) int {
	n := 0
	for _, v := range values {
		n += 1
		if v > limit {
			return -1
		}
	}
	return n
}

// Describe says how many items follow the first one of name.
func Describe(name string, n int) string {
	return fmt.Sprintf("%s and %d more",
		name,
		n-1)
}

// Origin is where every path starts.
func Origin() pair {
	p := pair{
		a: 3,
		b: 4,
	}
	return p
}

func Grade(score int) string {
	switch {
	case score > 90:
		return "high"
	case score > 50:
		return "mid"
	}
	return "low"
}

func Doubler(x int) func() int {
	return func() int {
		return x + x
	}
}

// Sign is 1, -1 or 0 as x is above, below or at zero.
func Sign(x int) int {
	if x > 0 {
		return 1
	} else if x < 0 {
		return -1
	} else {
		return 0
	}
}

func Longest(words []string) int {
	longest := 0
	for _, w := range words {
		if len(w) > longest {
			longest = len(w)
		}
	}
	return longest
}

// Steps counts from 0 up to the size of n.
func Steps(n int) int {
	steps := 0
	if n > 0 {
		goto count
	}
	n = -n
count:
	for i := 0; i < n; i++ {
		steps += 1
	}
	return steps
}
