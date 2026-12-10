package money

import "testing"

func TestPercent(t *testing.T) {
	if got := Percent(100, 1); got != 1 {
		t.Errorf("Percent(100, 1) = %d, want 1", got)
	}
}
