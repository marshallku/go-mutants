package app

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/report"
)

// TestRepeatedDeathLines runs testdata/parrot, whose test logs and prints what a test binary writes when it
// runs into the timeout of 3 s, runs out of memory, is killed or cannot be started, and then goes on.
func TestRepeatedDeathLines(t *testing.T) {
	t.Parallel()
	const (
		// TestGreater stays away from equal numbers.
		boundary = "parrot.go:Greater:COND_BOUNDARY:1"
		negated  = "parrot.go:Greater:COND_NEGATE:1"
	)
	dir := t.TempDir()
	copyFixture(t, "parrot", dir)
	got := runJSON(t, dir, "all", "--mutators", "cond-boundary,cond-negate", "--timeout", shortTimeout)
	got.check(t, report.ExitGaps, map[string]verdict{boundary: lived, negated: killed})
	if line := got.extras[negated]; line.Detail != "" || !slices.Equal(line.KilledBy, []string{"TestGreater"}) {
		t.Errorf("%s: detail %q, killed by %q; want no detail and TestGreater", negated, line.Detail, line.KilledBy)
	}
	if failure := got.extras[negated].Failure; !strings.Contains(failure, "Greater(2, 1) = false") {
		t.Errorf("%s: failure %q, want the error that TestGreater reported", negated, failure)
	}
}

// pathsKinds selects the kinds that pathsVerdicts lists.
const pathsKinds = "field-drop,loop-break,return-zero,arith,cond-boundary"

// pathsVerdicts is every mutant of testdata/paths of the kinds in pathsKinds. Each test calls its function
// once, so NOT_COVERED belongs to exactly the statements that this one call does not reach.
var pathsVerdicts = map[string]verdict{
	// TestWide passes 1: the return of several lines in the branch for x above 10 never runs.
	"paths.go:Wide:COND_BOUNDARY:1": lived,
	"paths.go:Wide:RETURN_ZERO:1":   uncovered,
	"paths.go:Wide:FIELD_DROP:1":    uncovered,
	"paths.go:Wide:FIELD_DROP:2":    uncovered,
	"paths.go:Wide:FIELD_DROP:3":    killed,
	"paths.go:Wide:RETURN_ZERO:2":   killed,
	// No test calls FirstNegative. The break goes after the if that ends the loop body.
	"paths.go:FirstNegative:LOOP_BREAK:1":    uncovered,
	"paths.go:FirstNegative:COND_BOUNDARY:1": uncovered,
	"paths.go:FirstNegative:RETURN_ZERO:1":   uncovered,
	// TestCountUpTo counts 1 and 2 below the limit 5: the if that ends the loop body runs, its return does not.
	"paths.go:CountUpTo:LOOP_BREAK:1":    killed,
	"paths.go:CountUpTo:ARITH:1":         killed,
	"paths.go:CountUpTo:COND_BOUNDARY:1": lived,
	"paths.go:CountUpTo:RETURN_ZERO:1":   uncovered,
	"paths.go:CountUpTo:RETURN_ZERO:2":   killed,
	// The subtraction is on the third line of the call.
	"paths.go:Describe:RETURN_ZERO:1": killed,
	"paths.go:Describe:ARITH:1":       killed,
	// TestOrigin reads a, on the second line of the literal, and never b, on the third.
	"paths.go:Origin:FIELD_DROP:1":  killed,
	"paths.go:Origin:FIELD_DROP:2":  lived,
	"paths.go:Origin:RETURN_ZERO:1": killed,
	// TestGrade passes 95, which the first case takes. Whether the second case was compared is not measured,
	// so its comparison runs; its body and the return after the switch do not.
	"paths.go:Grade:COND_BOUNDARY:1": lived,
	"paths.go:Grade:RETURN_ZERO:1":   killed,
	"paths.go:Grade:COND_BOUNDARY:2": lived,
	"paths.go:Grade:RETURN_ZERO:2":   uncovered,
	"paths.go:Grade:RETURN_ZERO:3":   uncovered,
	// TestDoubler wants a function and never calls it.
	"paths.go:Doubler:RETURN_ZERO:1": killed,
	"paths.go:Doubler:ARITH:1":       uncovered,
	"paths.go:Doubler:RETURN_ZERO:2": uncovered,
	// TestSign passes 5: neither the else-if, its condition included, nor the else runs.
	"paths.go:Sign:COND_BOUNDARY:1": lived,
	"paths.go:Sign:RETURN_ZERO:1":   killed,
	"paths.go:Sign:COND_BOUNDARY:2": uncovered,
	"paths.go:Sign:RETURN_ZERO:2":   uncovered,
	// TestLongest passes no word: the loop is entered and its body never is, which the break after the if in
	// that body belongs to. Without a word the result is 0 either way. Taking the maximum at >= is the same.
	"paths.go:Longest:LOOP_BREAK:1":  uncovered,
	"paths.go:Longest:RETURN_ZERO:1": lived,
	// TestSteps passes 3 and jumps over `n = -n` to the labelled loop, which the cover profile counts together
	// with the statement before the label: its condition runs 4 times although the profile says never.
	"paths.go:Steps:COND_BOUNDARY:1": lived,
	"paths.go:Steps:COND_BOUNDARY:2": killed,
	"paths.go:Steps:LOOP_BREAK:1":    killed,
	"paths.go:Steps:ARITH:1":         killed,
	"paths.go:Steps:RETURN_ZERO:1":   killed,
}

func TestCoverageSkipsOnlyWhatNoTestReaches(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFixture(t, "paths", dir)
	runJSON(t, dir, "all", "-j", "4", "--timeout", shortTimeout, "--mutators", pathsKinds).
		check(t, report.ExitGaps, pathsVerdicts)
}

// slowOnce is a test of testdata/greeter that hangs in the second run of the package's tests, the first after
// the baseline, as a test can on a loaded machine. Each run adds a line to runs.log in the package directory.
const slowOnce = `package greet

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestSlowOnce(t *testing.T) {
	runs, err := os.ReadFile("runs.log")
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if err := os.WriteFile("runs.log", append(runs, "run\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(runs), "\n") == 1 {
		time.Sleep(time.Hour)
	}
}
`

func TestRecheck(t *testing.T) {
	// The greeting that Welcome prints is not checked, so the mutant survives every run that does not hang.
	const unprinted = "greet.go:Welcome:CALL_DROP:1"
	tests := []struct {
		name string
		args []string
		want verdict
		runs int
	}{
		{name: "by default", want: livedOut, runs: 3},
		{
			name: "turned off",
			args: []string{"--no-recheck"},
			want: verdict{status: mutant.StatusTimedOut, hint: mutant.HintOutput},
			runs: 2,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "greeter", dir)
			addFiles(t, dir, map[string]string{"slow_test.go": slowOnce})

			got := runJSON(t, dir, append([]string{"run", "--id", unprinted, "--timeout", "1s"}, tt.args...)...)

			got.check(t, report.ExitClean, map[string]verdict{unprinted: tt.want})
			runs, err := os.ReadFile(filepath.Join(dir, "runs.log"))
			if err != nil {
				t.Fatal(err)
			}
			if got := strings.Count(string(runs), "\n"); got != tt.runs {
				t.Errorf("the tests ran %d times, want %d", got, tt.runs)
			}
		})
	}
}
