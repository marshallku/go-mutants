// Package htmlreport writes mutant results as one self-contained HTML page and as a JSON document in the
// mutation-testing-report-schema format that Stryker's json reporter emits.
package htmlreport

import (
	"cmp"
	"fmt"
	"slices"

	"github.com/marshallku/go-mutants/internal/mutant"
)

// Input is everything both reports show.
type Input struct {
	Results []mutant.Result
	// Sources holds the original content of every mutated file by module-relative path, the key Mutant.File uses.
	Sources map[string][]byte
}

const statusPending mutant.Status = "PENDING"

func isGap(r mutant.Result) bool {
	return r.Status == mutant.StatusNotCovered || r.Status == mutant.StatusLived && r.Mutant.Hint == ""
}

func isOutputSurvivor(r mutant.Result) bool {
	return r.Status == mutant.StatusLived && r.Mutant.Hint == mutant.HintOutput
}

func sortedResults(results []mutant.Result) []mutant.Result {
	return slices.SortedStableFunc(slices.Values(results), func(a, b mutant.Result) int {
		return cmp.Or(
			cmp.Compare(a.Mutant.File, b.Mutant.File),
			cmp.Compare(a.Mutant.Line, b.Mutant.Line),
			cmp.Compare(a.Mutant.ID, b.Mutant.ID),
		)
	})
}

// byFile groups results that are already sorted by file, keeping their order.
func byFile(sorted []mutant.Result) [][]mutant.Result {
	var groups [][]mutant.Result
	for i, r := range sorted {
		if i == 0 || r.Mutant.File != sorted[i-1].Mutant.File {
			groups = append(groups, nil)
		}
		groups[len(groups)-1] = append(groups[len(groups)-1], r)
	}
	return groups
}

func sourceOf(sources map[string][]byte, file string) ([]byte, error) {
	src, ok := sources[file]
	if !ok {
		return nil, fmt.Errorf("htmlreport: no source for %s", file)
	}
	return src, nil
}
