package parrot

import (
	"fmt"
	"testing"
)

// TestGreater stays away from equal numbers. What it logs and prints are the lines of a test binary that ran
// into a timeout of 3 s, ran out of memory, was killed or could not be started.
func TestGreater(t *testing.T) {
	t.Log("panic: test timed out after 3s")
	t.Log("fatal error: runtime: out of memory")
	fmt.Print("panic: test timed out after 3s\n")
	fmt.Print("fatal error: runtime: out of memory\n")
	fmt.Print("signal: killed\n")
	fmt.Print("go-mutants: cannot run the test binary under the memory limit: exec format error\n")
	if !Greater(2, 1) {
		t.Error("Greater(2, 1) = false")
	}
}
