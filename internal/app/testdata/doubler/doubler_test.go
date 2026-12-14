package doubler

import (
	"os"
	"os/exec"
	"testing"
)

// TestMain adds the build cache that the go command of this test binary uses to caches.log, one line per run.
func TestMain(m *testing.M) {
	cache, err := exec.Command("go", "env", "GOCACHE").Output()
	if err != nil {
		panic(err)
	}
	log, err := os.OpenFile("caches.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	if _, err := log.Write(cache); err != nil {
		panic(err)
	}
	log.Close()
	os.Exit(m.Run())
}

func TestTwice(t *testing.T) {
	if got := Twice(3); got != 6 {
		t.Errorf("Twice(3) = %d, want 6", got)
	}
}

func TestCountdown(t *testing.T) {
	if got := Countdown(3); got != 3 {
		t.Errorf("Countdown(3) = %d, want 3", got)
	}
}
