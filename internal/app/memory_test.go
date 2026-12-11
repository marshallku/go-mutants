package app

import (
	"runtime"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/report"
)

// TestMemoryLimit never runs the runaway mutant of testdata/batcher without a limit: it would allocate until
// the machine runs out of memory.
func TestMemoryLimit(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the memory limit is enforced on Linux only")
	}
	const (
		// runaway grows n instead of shrinking it, so Sizes appends until memory runs out.
		runaway = "batcher.go:Sizes:ARITH:1"
		// wrong never enters the loop, which TestSizes notices.
		wrong = "batcher.go:Sizes:COND_NEGATE:1"
		// endless keeps appending empty batches once n reaches 0.
		endless = "batcher.go:Sizes:COND_BOUNDARY:1"

		oneMinuteMs = 60_000
	)
	t.Run("a runaway mutant is killed by the limit long before the timeout", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyFixture(t, "batcher", dir)
		got := runJSON(t, dir, "all", "--mutators", "arith,cond-negate", "--memory-limit", "1GiB", "--timeout", "10m")
		got.check(t, report.ExitClean, map[string]verdict{runaway: killed, wrong: killed})
		const wantDetail = "the test binary ran out of memory under the memory limit of 1073741824 bytes"
		if detail := got.extras[runaway].Detail; detail != wantDetail {
			t.Errorf("%s: detail %q, want %q", runaway, detail, wantDetail)
		}
		if elapsed := got.extras[runaway].ElapsedMs; elapsed >= oneMinuteMs {
			t.Errorf("%s: took %d ms, want the limit to end it within a minute", runaway, elapsed)
		}
		if detail := got.extras[wrong].Detail; detail != "" {
			t.Errorf("%s: detail %q, want none for a mutant a test caught", wrong, detail)
		}
	})

	// 128MiB is less than the Go runtime reserves at start, so a test binary under that limit runs no test.
	const tooLow = `memory_limit = "128MiB"`
	t.Run("a limit too low for the test binary is an error of the mutants, not of the baseline", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyFixture(t, "batcher", dir)
		writeConfig(t, dir, tooLow)
		got := runJSON(t, dir, "all", "--mutators", "cond-negate,cond-boundary")
		got.check(t, report.ExitUnmeasurable, map[string]verdict{
			wrong:   {status: mutant.StatusError},
			endless: {status: mutant.StatusError},
		})
		const wantDetail = "the test binary died before any test started: " +
			"the memory limit of 134217728 bytes is too low for it"
		for _, id := range []string{wrong, endless} {
			if detail := got.extras[id].Detail; detail != wantDetail {
				t.Errorf("%s: detail %q, want %q", id, detail, wantDetail)
			}
			if !strings.Contains(got.stderr, id+": "+wantDetail) {
				t.Errorf("stderr %q does not name %s and why it could not be judged", got.stderr, id)
			}
		}
	})
	unstartable := []struct {
		name, limit string
		// wantDetail starts the detail of the ERROR.
		wantDetail string
	}{
		{
			// The kernel has no room for the arguments of the test binary.
			name:       "a limit under which the test binary cannot be started",
			limit:      "1",
			wantDetail: "cannot run the test binary under the memory limit: exec ",
		},
		{
			// The kernel kills the test binary before the Go runtime can say why.
			name:       "a limit under which the test binary is killed without a word",
			limit:      "16MiB",
			wantDetail: "the test binary died before any test started: the memory limit of 16777216 bytes is too low for it",
		},
	}
	for _, tt := range unstartable {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "batcher", dir)
			got := runJSON(t, dir, "all", "--mutators", "cond-negate", "--memory-limit", tt.limit)
			got.check(t, report.ExitUnmeasurable, map[string]verdict{wrong: {status: mutant.StatusError}})
			if detail := got.extras[wrong].Detail; !strings.HasPrefix(detail, tt.wantDetail) {
				t.Errorf("%s: detail %q, want it to start with %q", wrong, detail, tt.wantDetail)
			}
		})
	}
	t.Run("the flag overrides the configuration and 0 lifts the limit", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		copyFixture(t, "batcher", dir)
		writeConfig(t, dir, tooLow)
		runJSON(t, dir, "all", "--mutators", "cond-negate", "--memory-limit", "0").
			check(t, report.ExitClean, map[string]verdict{wrong: killed})
	})
}
