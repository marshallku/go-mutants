package receipt_test

import (
	"testing"

	"example.com/pricing/money"
	"example.com/pricing/receipt"
)

func TestFormatDiscount(t *testing.T) {
	if got := receipt.Format(money.Percent(1000, 25)); got != "2.50" {
		t.Errorf("Format = %q, want 2.50", got)
	}
}
