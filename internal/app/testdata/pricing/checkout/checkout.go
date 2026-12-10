// Package checkout turns an order into the amount to charge.
package checkout

import "example.com/pricing/cart"

// Line is one position of an order.
type Line struct {
	Cents    int
	Quantity int
}

// Charge returns what the lines cost with a coupon worth pct percent.
func Charge(lines []Line, pct int) int {
	var c cart.Cart
	for _, line := range lines {
		c.Add(line.Cents, line.Quantity)
	}
	return c.Total(pct)
}
