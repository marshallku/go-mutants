// Package receipt prints amounts for the customer.
package receipt

import "fmt"

// Format writes cents as a decimal amount.
func Format(cents int) string {
	return fmt.Sprintf("%d.%02d", cents/100, cents%100)
}
