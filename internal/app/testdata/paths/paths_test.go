package paths

import "testing"

func TestWide(t *testing.T) {
	if got := Wide(1); got.a != 1 {
		t.Errorf("Wide(1).a = %d, want 1", got.a)
	}
}

func TestCountUpTo(t *testing.T) {
	if got := CountUpTo([]int{1, 2}, 5); got != 2 {
		t.Errorf("CountUpTo = %d, want 2", got)
	}
}

func TestDescribe(t *testing.T) {
	if got := Describe("ash", 3); got != "ash and 2 more" {
		t.Errorf("Describe = %q", got)
	}
}

func TestOrigin(t *testing.T) {
	if got := Origin(); got.a != 3 {
		t.Errorf("Origin().a = %d, want 3", got.a)
	}
}

func TestGrade(t *testing.T) {
	if got := Grade(95); got != "high" {
		t.Errorf("Grade(95) = %q, want high", got)
	}
}

func TestDoubler(t *testing.T) {
	if Doubler(2) == nil {
		t.Error("Doubler(2) = nil")
	}
}

func TestSign(t *testing.T) {
	if got := Sign(5); got != 1 {
		t.Errorf("Sign(5) = %d, want 1", got)
	}
}

func TestLongest(t *testing.T) {
	if got := Longest(nil); got != 0 {
		t.Errorf("Longest(nil) = %d, want 0", got)
	}
}

func TestSteps(t *testing.T) {
	if got := Steps(3); got != 3 {
		t.Errorf("Steps(3) = %d, want 3", got)
	}
}
