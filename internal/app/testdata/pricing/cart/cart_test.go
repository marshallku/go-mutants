package cart

import "testing"

func TestAdd(t *testing.T) {
	var c Cart
	c.Add(250, 2)
	c.Add(100, 50)
	if got := c.Total(10); got != 2250 {
		t.Errorf("Total(10) = %d, want 2250", got)
	}
}

func TestTotalDiscount(t *testing.T) {
	var c Cart
	c.Add(1000, 1)
	if got := c.Total(25); got != 750 {
		t.Errorf("Total(25) = %d, want 750", got)
	}
}
