package quota

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestCharge(t *testing.T) {
	tests := []struct {
		name       string
		used, cost int
		want       int
		wantFits   bool
	}{
		{"fits exactly", 90, 10, 100, true},
		{"over the limit", 95, 10, 100, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, fits := Charge(tt.used, tt.cost, Free())
			if got != tt.want || fits != tt.wantFits {
				t.Errorf("Charge(%d, %d) = %d, %v; want %d, %v", tt.used, tt.cost, got, fits, tt.want, tt.wantFits)
			}
		})
	}
}

func TestRemaining(t *testing.T) {
	if got := Remaining(30, Free()); got != 70 {
		t.Errorf("Remaining(30) = %d, want 70", got)
	}
	if got := Remaining(250, Free()); got != 0 {
		t.Errorf("Remaining(250) = %d, want 0", got)
	}
}

func TestLargest(t *testing.T) {
	if got := Largest(3, 9, 4); got != 9 {
		t.Errorf("Largest(3, 9, 4) = %d, want 9", got)
	}
}

// TestRefresh leaves a temporary file behind and, when it is stopped before its cleanup, a directory that
// nothing can be removed from.
func TestRefresh(t *testing.T) {
	scratch, err := os.CreateTemp("", "usage-*")
	if err != nil {
		t.Fatal(err)
	}
	scratch.Close()
	locked := t.TempDir()
	if err := os.WriteFile(filepath.Join(locked, "usage"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(locked, 0o700) })
	var tracker Tracker
	tracker.Refresh(context.Background(), func(context.Context) (int, error) { return 40, nil })
	if got := tracker.Used(); got != 40 {
		t.Fatalf("Used = %d after a refresh to 40", got)
	}
	tracker.Refresh(context.Background(), func(context.Context) (int, error) { return 0, errors.New("down") })
	if got := tracker.Used(); got != 40 {
		t.Errorf("Used = %d after a failed refresh, want 40", got)
	}
}

func TestAwait(t *testing.T) {
	calls := 0
	fetch := func() (int, error) {
		calls++
		if calls == 1 {
			return 0, errors.New("down")
		}
		return 7, nil
	}
	if got := Await(fetch); got != 7 {
		t.Errorf("Await = %d, want 7", got)
	}
}
