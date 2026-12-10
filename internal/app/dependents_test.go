package app

import (
	"slices"
	"testing"

	"github.com/marshallku/go-mutants/internal/report"
)

const (
	// clampLow returns 0 instead of the lower bound, which only checkout, through cart, ever asks for.
	clampLow = "money/money.go:Clamp:RETURN_ZERO:1"
	// clampInverted sends every quantity below the upper bound to it, which only cart's TestAdd sees.
	clampInverted = "money/money.go:Clamp:COND_NEGATE:2"
	percentTimes  = "money/money.go:Percent:ARITH:2"
	debtZero      = "money/money.go:IsDebt:RETURN_ZERO:1"
)

// moneyAlone is every mutant of testdata/pricing/money judged by the package's own test, which only asks for
// Percent(100, 1).
var moneyAlone = map[string]verdict{
	"money/money.go:Clamp:COND_BOUNDARY:1": uncovered,
	"money/money.go:Clamp:COND_NEGATE:1":   uncovered,
	clampLow:                               uncovered,
	"money/money.go:Clamp:COND_BOUNDARY:2": uncovered,
	clampInverted:                          uncovered,
	"money/money.go:Clamp:RETURN_ZERO:2":   uncovered,
	"money/money.go:Clamp:RETURN_ZERO:3":   uncovered,
	// 100 / 1 / 100 is 1 as well.
	"money/money.go:Percent:ARITH:1":        lived,
	percentTimes:                            killed,
	"money/money.go:Percent:RETURN_ZERO:1":  killed,
	"money/money.go:IsDebt:COND_BOUNDARY:1": uncovered,
	"money/money.go:IsDebt:COND_NEGATE:1":   uncovered,
	debtZero:                                uncovered,
}

// moneyWithDependents is the same mutants judged also by cart, which imports money, by checkout, which imports
// cart, and by receipt, whose test imports money. cart clamps the quantities 2, 50 and 1 to [1, 20] and takes
// 10 and 25 percent; checkout clamps the quantity 0 and takes 50 percent; receipt takes 25 percent of 1000.
var moneyWithDependents = map[string]verdict{
	// Where n equals a bound, the bound is what Clamp returns either way.
	"money/money.go:Clamp:COND_BOUNDARY:1": lived,
	"money/money.go:Clamp:COND_BOUNDARY:2": lived,
	// The quantities 2 and 50 both become 1.
	"money/money.go:Clamp:COND_NEGATE:1": killed,
	clampLow:                             killed,
	clampInverted:                        killed,
	// The quantity 50 becomes 0, and so does the quantity 2.
	"money/money.go:Clamp:RETURN_ZERO:2": killed,
	"money/money.go:Clamp:RETURN_ZERO:3": killed,
	// 2500 / 10 / 100 is 2, not 250.
	"money/money.go:Percent:ARITH:1":       killed,
	percentTimes:                           killed,
	"money/money.go:Percent:RETURN_ZERO:1": killed,
	// Nobody calls IsDebt.
	"money/money.go:IsDebt:COND_BOUNDARY:1": uncovered,
	"money/money.go:IsDebt:COND_NEGATE:1":   uncovered,
	debtZero:                                uncovered,
}

func TestDependents(t *testing.T) {
	everyJudge := []string{"./money", "./cart", "./checkout", "./receipt"}
	tests := []struct {
		name   string
		config string
		args   []string
		want   map[string]verdict
		// tests and killedBy are what the JSON line of a mutant must hold, by mutant ID.
		tests    map[string][]string
		killedBy map[string][]string
		details  map[string]string
	}{
		{
			name:     "off by default",
			args:     []string{"all", "./money"},
			want:     moneyAlone,
			tests:    map[string][]string{percentTimes: {"./money"}, clampLow: nil},
			killedBy: map[string][]string{percentTimes: {"TestPercent"}},
			details:  map[string]string{clampLow: "no test of the package executes the mutated code"},
		},
		{
			name:  "the flag",
			args:  []string{"all", "--dependents", "./money"},
			want:  moneyWithDependents,
			tests: map[string][]string{clampLow: everyJudge, clampInverted: everyJudge, debtZero: nil},
			killedBy: map[string][]string{
				clampLow:      {"./checkout:TestChargeCountsAtLeastOne"},
				clampInverted: {"./cart:TestAdd"},
			},
			details: map[string]string{
				debtZero: "no test of the package or of the packages that import it executes the mutated code",
			},
		},
		{
			name:   "the configuration",
			config: "dependents = true\n",
			args:   []string{"all", "./money"},
			want:   moneyWithDependents,
		},
		{
			name:   "the flag overrides the configuration",
			config: "dependents = true\n",
			args:   []string{"all", "--dependents=false", "./money"},
			want:   moneyAlone,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "pricing", dir)
			writeConfig(t, dir, tt.config)
			got := runJSON(t, dir, tt.args...)
			got.check(t, report.ExitGaps, tt.want)
			for id, want := range tt.tests {
				if tests := got.extras[id].Tests; !slices.Equal(tests, want) {
					t.Errorf("%s: tests %q, want %q", id, tests, want)
				}
			}
			for id, want := range tt.killedBy {
				if killedBy := got.extras[id].KilledBy; !slices.Equal(killedBy, want) {
					t.Errorf("%s: killedBy %q, want %q", id, killedBy, want)
				}
			}
			for id, want := range tt.details {
				if detail := got.extras[id].Detail; detail != want {
					t.Errorf("%s: detail %q, want %q", id, detail, want)
				}
			}
		})
	}
}

func TestRunByIDWithDependents(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFixture(t, "pricing", dir)
	got := runJSON(t, dir, "run", "--id", clampLow, "--dependents")
	got.check(t, report.ExitClean, map[string]verdict{clampLow: killed})
	if killedBy, want := got.extras[clampLow].KilledBy, []string{"./checkout:TestChargeCountsAtLeastOne"}; !slices.Equal(killedBy, want) {
		t.Errorf("killedBy %q, want %q", killedBy, want)
	}
}
