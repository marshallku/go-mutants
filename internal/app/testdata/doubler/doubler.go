package doubler

func Twice(n int) int {
	return n * 2
}

// Countdown returns how many steps it takes to count n down to 0.
func Countdown(n int) int {
	steps := 0
	for n > 0 {
		n--
		steps++
	}
	return steps
}
