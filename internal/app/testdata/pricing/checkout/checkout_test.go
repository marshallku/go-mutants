package checkout

import "testing"

func TestChargeCountsAtLeastOne(t *testing.T) {
	if got := Charge([]Line{{Cents: 300, Quantity: 0}}, 50); got != 150 {
		t.Errorf("Charge = %d, want 150", got)
	}
}
