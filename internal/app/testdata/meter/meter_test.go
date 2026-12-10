package meter

import (
	"slices"
	"testing"
)

func TestTier(t *testing.T) {
	if got := Tier(5000); got != "bulk" {
		t.Errorf("Tier(5000) = %q, want bulk", got)
	}
	if got := Tier(10); got != "standard" {
		t.Errorf("Tier(10) = %q, want standard", got)
	}
}

func TestExceeded(t *testing.T) {
	if Exceeded(10, 10) {
		t.Error("usage at the quota counts as exceeded")
	}
	if !Exceeded(11, 10) {
		t.Error("usage above the quota does not count as exceeded")
	}
}

func TestTotal(t *testing.T) {
	total, ignored := Total([]int{5, -1, 7})
	if total != 12 || ignored != 1 {
		t.Errorf("Total = %d, %d; want 12, 1", total, ignored)
	}
}

func TestActive(t *testing.T) {
	if !Active(true, false) {
		t.Error("a paid plan is not active")
	}
}

func TestThrottled(t *testing.T) {
	if !Throttled(true, false) {
		t.Error("over quota without burst is not throttled")
	}
	if Throttled(false, true) {
		t.Error("under quota with burst is throttled")
	}
}

func TestCredit(t *testing.T) {
	if got := Credit(5); got != -5 {
		t.Errorf("Credit(5) = %d, want -5", got)
	}
}

func TestCost(t *testing.T) {
	if got := Cost(40, 1); got != 40 {
		t.Errorf("Cost(40, 1) = %d, want 40", got)
	}
}

func TestPeaks(t *testing.T) {
	got := Peaks([]int{0, 5, 9, -1}, 5)
	if want := []int{4}; !slices.Equal(got, want) {
		t.Errorf("Peaks = %v, want %v", got, want)
	}
}

func TestFlags(t *testing.T) {
	flags := Grant(FlagTrial, FlagBurst)
	if flags != FlagTrial|FlagBurst {
		t.Errorf("Grant = %b, want both flags", flags)
	}
	if !Has(FlagTrial|FlagBurst, FlagBurst) {
		t.Error("Has misses a granted flag")
	}
}

func TestMeter(t *testing.T) {
	m := &Meter{}
	m.Add(30)
	if m.used != 30 {
		t.Errorf("used = %d after Add(30), want 30", m.used)
	}
	m.Settle()
	if m.used != 0 {
		t.Errorf("used = %d after Settle, want 0", m.used)
	}
}
