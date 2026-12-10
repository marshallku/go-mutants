// Package cart sums up what a customer wants to buy.
package cart

import "example.com/pricing/money"

const (
	minQuantity = 1
	maxQuantity = 20
)

// Cart holds the subtotal of its items in cents.
type Cart struct {
	subtotal int
}

// Add puts qty units of an item into the cart. A quantity outside minQuantity and maxQuantity counts as the
// nearest one inside.
func (c *Cart) Add(cents, qty int) {
	c.subtotal += cents * money.Clamp(qty, minQuantity, maxQuantity)
}

// Total returns the subtotal less a discount of pct percent.
func (c *Cart) Total(pct int) int {
	return c.subtotal - money.Percent(c.subtotal, pct)
}
