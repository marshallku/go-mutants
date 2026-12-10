package ledger

import "testing"

func TestBalance(t *testing.T) {
	if got := Balance([]int{100, -30}); got != 60 {
		t.Errorf("Balance = %d, want 60", got)
	}
}
