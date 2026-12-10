package app

import (
	"slices"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/report"
)

// quotaKinds selects the kinds that quotaVerdicts lists.
const quotaKinds = "field-drop,defer-drop,cond-boundary,cond-negate,error-branch,loop-break,arith,bitwise"

// quotaVerdicts is every mutant of testdata/quota of the kinds in quotaKinds. The ordinals it leaves out belong
// to equivalent mutants, the kinds it leaves out per function to code that is no candidate.
var quotaVerdicts = map[string]verdict{
	// No test reads the plan's name; FIELD_DROP:2 is Burst set to a constant that is 0.
	"quota.go:Free:FIELD_DROP:1": lived,
	"quota.go:Free:FIELD_DROP:3": killed,
	// COND_BOUNDARY:1 is the clamp `if total > p.Limit { total = p.Limit }`.
	"quota.go:Charge:ARITH:1":         killed,
	"quota.go:Charge:COND_NEGATE:1":   killed,
	"quota.go:Charge:ARITH:2":         killed,
	"quota.go:Charge:COND_BOUNDARY:2": killed,
	"quota.go:Charge:COND_NEGATE:2":   killed,
	// The condition only decides whether the exhausted plan is logged.
	"quota.go:Remaining:ARITH:1":         killed,
	"quota.go:Remaining:COND_BOUNDARY:1": livedOut,
	"quota.go:Remaining:COND_NEGATE:1":   livedOut,
	// The | of the constraint is no BITWISE candidate. The clamp on a type parameter stays: a float may be -0.
	"quota.go:Largest:LOOP_BREAK:1":    killed,
	"quota.go:Largest:COND_BOUNDARY:1": lived,
	"quota.go:Largest:COND_NEGATE:1":   killed,
	// DEFER_DROP:1 is `defer cancel()`. Without the unlock, the next Used blocks.
	"quota.go:Tracker.Refresh:ERROR_BRANCH_SKIP:1": killed,
	"quota.go:Tracker.Refresh:COND_NEGATE:1":       killed,
	"quota.go:Tracker.Refresh:DEFER_DROP:2":        timedOut,
	"quota.go:Tracker.Used:DEFER_DROP:1":           timedOut,
	// LOOP_BREAK:1 leaves Await without a return, so the pre-filter discards it.
	"quota.go:Await:COND_NEGATE:1": killed,
}

// quotaKillers names the tests that fail on each killed mutant of quotaVerdicts. A mutant run stops at the
// first failure, so of the two subtests of TestCharge, which run in order, at most one is a killer.
var quotaKillers = map[string][]string{
	// A limit of 0 clamps the first charge to 0.
	"quota.go:Free:FIELD_DROP:3": {"TestCharge", "TestCharge/fits_exactly"},
	// 90-10 is not 100.
	"quota.go:Charge:ARITH:1": {"TestCharge", "TestCharge/fits_exactly"},
	// 100 <= 100 clamps to the same 100; 105 is no longer clamped.
	"quota.go:Charge:COND_NEGATE:1": {"TestCharge", "TestCharge/over_the_limit"},
	// 90-10 still fits, as it should; 95-10 fits although it should not.
	"quota.go:Charge:ARITH:2": {"TestCharge", "TestCharge/over_the_limit"},
	// Neither 100 < 100 nor 100 > 100 fits.
	"quota.go:Charge:COND_BOUNDARY:2":              {"TestCharge", "TestCharge/fits_exactly"},
	"quota.go:Charge:COND_NEGATE:2":                {"TestCharge", "TestCharge/fits_exactly"},
	"quota.go:Remaining:ARITH:1":                   {"TestRemaining"},
	"quota.go:Largest:LOOP_BREAK:1":                {"TestLargest"},
	"quota.go:Largest:COND_NEGATE:1":               {"TestLargest"},
	"quota.go:Tracker.Refresh:ERROR_BRANCH_SKIP:1": {"TestRefresh"},
	"quota.go:Tracker.Refresh:COND_NEGATE:1":       {"TestRefresh"},
	"quota.go:Await:COND_NEGATE:1":                 {"TestAwait"},
}

func TestKilledByAndPreFilterSummary(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFixture(t, "quota", dir)
	got := runJSON(t, dir, "all", "-j", "4", "--timeout", shortTimeout, "--mutators", quotaKinds)
	got.check(t, report.ExitGaps, quotaVerdicts)
	for id := range quotaVerdicts {
		if killers := got.extras[id].KilledBy; !slices.Equal(killers, quotaKillers[id]) {
			t.Errorf("%s: killedBy %q, want %q", id, killers, quotaKillers[id])
		}
	}
	if summary := "go-mutants: pre-filter discarded 1 candidates\n"; !strings.Contains(got.stderr, summary) {
		t.Errorf("stderr %q, want it to hold %q", got.stderr, summary)
	}
}
