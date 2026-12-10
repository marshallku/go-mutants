package app

import (
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/report"
)

// ledgerIDs is every mutant of testdata/ledger, whose baseline fails.
var ledgerIDs = []string{
	"ledger.go:Balance:ARITH:1",
	"ledger.go:Balance:ASSIGN_OP:1",
	"ledger.go:Balance:LOOP_BREAK:1",
	"ledger.go:Balance:RETURN_ZERO:1",
	"ledger.go:Overdrawn:COND_BOUNDARY:1",
	"ledger.go:Overdrawn:COND_NEGATE:1",
	"ledger.go:Overdrawn:RETURN_BOOL_FLIP:1",
	"ledger.go:Overdrawn:RETURN_BOOL_FLIP:2",
}

// listed turns the verdicts of a run, and IDs without a hint, into the verdicts of a list of the same mutants.
func listed(run map[string]verdict, ids ...string) map[string]verdict {
	want := map[string]verdict{}
	for id, v := range run {
		want[id] = verdict{status: mutant.StatusPending, hint: v.hint}
	}
	for _, id := range ids {
		want[id] = verdict{status: mutant.StatusPending}
	}
	return want
}

func TestList(t *testing.T) {
	const staleInExcluded = "stock/labels.go:Label:RETURN_ZERO:9"
	tests := []struct {
		name    string
		fixture string
		config  string
		want    map[string]verdict
		// silent are mutant IDs that stderr must not mention.
		silent []string
	}{
		{
			name:    "the mutants a run judges",
			fixture: "greeter",
			want:    listed(greeterVerdicts),
		},
		{
			name:    "no test runs",
			fixture: "ledger",
			want:    listed(nil, ledgerIDs...),
		},
		{
			name:    "excluded files are not mutated and their skips are not stale",
			fixture: "inventory",
			config:  `exclude = ["**/labels.go", "cmd/**"]` + "\n" + skipEntry(staleInExcluded),
			want: listed(pick(inventoryVerdicts, func(id string) bool {
				return strings.HasPrefix(id, "stock/stock.go:")
			})),
			silent: []string{staleInExcluded},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, tt.fixture, dir)
			writeConfig(t, dir, tt.config)
			got := runJSON(t, dir, "all", "--list")
			got.check(t, report.ExitClean, tt.want)
			got.checkWarnings(t, nil, tt.silent)
		})
	}
}
