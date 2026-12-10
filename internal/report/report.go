// Package report prints mutant results as text or JSON lines and turns them into the exit code.
package report

import (
	"cmp"
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const (
	ExitClean = 0
	// ExitGaps means a mutant survived that points at a real test gap.
	ExitGaps = 1
	// ExitUnmeasurable covers usage errors, a failing baseline and mutants that could not be judged.
	ExitUnmeasurable = 2
)

// Run is everything a report shows about one invocation.
type Run struct {
	Results []mutant.Result
	// Sources holds the original content of every mutated file by absolute path.
	Sources map[string][]byte
	// Discarded counts the candidates the compile pre-filter dropped.
	Discarded int
	// FilterDisabled lists the packages whose mutants skipped the pre-filter.
	FilterDisabled []string
	// OutputIsGap makes a survivor that only drops output count as a gap.
	OutputIsGap bool
}

// ExitCode returns ExitUnmeasurable if any result is an ERROR, otherwise ExitGaps if any result is a gap,
// otherwise ExitClean.
func ExitCode(run Run) int {
	code := ExitClean
	for _, r := range run.Results {
		if r.Status == mutant.StatusError {
			return ExitUnmeasurable
		}
		if run.isGap(r) {
			code = ExitGaps
		}
	}
	return code
}

// isGap reports a survivor that the tests should have caught. A survivor that only drops output is one only
// when the run says so.
func (run Run) isGap(r mutant.Result) bool {
	if r.Status == mutant.StatusNotCovered {
		return true
	}
	return r.Status == mutant.StatusLived && (r.Mutant.Hint == "" || run.OutputIsGap)
}

func (run Run) isOutputSurvivor(r mutant.Result) bool {
	return r.Status == mutant.StatusLived && r.Mutant.Hint == mutant.HintOutput && !run.OutputIsGap
}

type jsonResult struct {
	ID        string        `json:"id"`
	Status    mutant.Status `json:"status"`
	Kind      mutant.Kind   `json:"kind"`
	File      string        `json:"file"`
	Line      int           `json:"line"`
	Diff      string        `json:"diff"`
	Tests     []string      `json:"tests"`
	Hint      *mutant.Hint  `json:"hint"`
	ElapsedMs int64         `json:"elapsedMs"`
	KilledBy  []string      `json:"killedBy,omitempty"`
	Detail    string        `json:"detail,omitempty"`
	// Why is set for patch mutants only, which always carry one.
	Why string `json:"why,omitempty"`
}

// WriteJSON writes one JSON object per result, ordered by file, line and ID. killedBy, detail and why are left
// out when empty.
func WriteJSON(w io.Writer, run Run) error {
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, r := range sorted(run.Results) {
		diff, err := diffOf(run.Sources, r.Mutant)
		if err != nil {
			return err
		}
		line := jsonResult{
			ID:        r.Mutant.ID,
			Status:    r.Status,
			Kind:      r.Mutant.Kind,
			File:      r.Mutant.File,
			Line:      r.Mutant.Line,
			Diff:      diff,
			Tests:     r.Tests,
			ElapsedMs: r.Elapsed.Milliseconds(),
			KilledBy:  r.KilledBy,
			Detail:    r.Detail,
			Why:       r.Mutant.Why,
		}
		if line.Tests == nil {
			line.Tests = []string{}
		}
		if r.Mutant.Hint != "" {
			line.Hint = &r.Mutant.Hint
		}
		if err := enc.Encode(line); err != nil {
			return err
		}
	}
	return nil
}

const (
	resultIndent = "    "
	detailIndent = "      "
)

var statusOrder = []mutant.Status{
	mutant.StatusKilled,
	mutant.StatusLived,
	mutant.StatusNotCovered,
	mutant.StatusTimedOut,
	mutant.StatusNotViable,
	mutant.StatusError,
	mutant.StatusSkipped,
	mutant.StatusPending,
}

// WriteText writes the gaps first, then the survivors that only drop output, then the mutants that could not
// be judged, then the mutants only listed and not run, each section grouped by file and function and each
// mutant with its ID, position, detail and diff, and ends with the count per status and the pre-filter summary.
func WriteText(w io.Writer, run Run) error {
	results := sorted(run.Results)
	sections := []struct {
		title string
		keep  func(mutant.Result) bool
	}{
		{"Gaps", run.isGap},
		{"Output not verified", run.isOutputSurvivor},
		{"Errors", func(r mutant.Result) bool { return r.Status == mutant.StatusError }},
		{"Pending", func(r mutant.Result) bool { return r.Status == mutant.StatusPending }},
	}
	var out strings.Builder
	for _, s := range sections {
		if err := writeSection(&out, s.title, filter(results, s.keep), run.Sources); err != nil {
			return err
		}
	}
	writeCounts(&out, results)
	fmt.Fprintf(&out, "Pre-filter discarded %d candidates.\n", run.Discarded)
	if len(run.FilterDisabled) > 0 {
		fmt.Fprintf(&out, "Pre-filter disabled for: %s\n", strings.Join(run.FilterDisabled, ", "))
	}
	_, err := io.WriteString(w, out.String())
	return err
}

func writeSection(out *strings.Builder, title string, results []mutant.Result, sources map[string][]byte) error {
	if len(results) == 0 {
		return nil
	}
	fmt.Fprintf(out, "%s (%d):\n", title, len(results))
	for _, group := range byFunction(results) {
		fmt.Fprintf(out, "  %s: %s (%d)\n", group[0].Mutant.File, group[0].Mutant.Func, len(group))
		for _, r := range group {
			if err := writeResult(out, r, sources); err != nil {
				return err
			}
		}
	}
	out.WriteString("\n")
	return nil
}

// byFunction groups results that are sorted by file into one group per function of a file, in the order each
// function first appears; code outside every function may surround the functions of its file.
func byFunction(results []mutant.Result) [][]mutant.Result {
	type function struct{ file, name string }
	index := map[function]int{}
	var groups [][]mutant.Result
	for _, r := range results {
		key := function{r.Mutant.File, r.Mutant.Func}
		i, seen := index[key]
		if !seen {
			i = len(groups)
			index[key] = i
			groups = append(groups, nil)
		}
		groups[i] = append(groups[i], r)
	}
	return groups
}

func writeResult(out *strings.Builder, r mutant.Result, sources map[string][]byte) error {
	diff, err := diffOf(sources, r.Mutant)
	if err != nil {
		return err
	}
	fmt.Fprintf(out, "%s%s  %s\n", resultIndent, r.Mutant.ID, r.Status)
	fmt.Fprintf(out, "%s%s:%d\n", detailIndent, r.Mutant.File, r.Mutant.Line)
	if r.Detail != "" {
		fmt.Fprintf(out, "%s%s\n", detailIndent, strings.ReplaceAll(r.Detail, "\n", "\n"+detailIndent))
	}
	for line := range strings.Lines(diff) {
		out.WriteString(detailIndent + line)
	}
	return nil
}

func writeCounts(out *strings.Builder, results []mutant.Result) {
	counts := map[mutant.Status]int{}
	for _, r := range results {
		counts[r.Status]++
	}
	var parts []string
	for _, status := range statusOrder {
		if counts[status] > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", status, counts[status]))
		}
	}
	fmt.Fprintf(out, "%d mutants: %s\n", len(results), strings.Join(parts, ", "))
}

func diffOf(sources map[string][]byte, m mutant.Mutant) (string, error) {
	src, ok := sources[m.Abs]
	if !ok {
		return "", fmt.Errorf("report: no source for %s", m.Abs)
	}
	diff, err := mutant.Diff(src, m.Edits)
	if err != nil {
		return "", fmt.Errorf("report: mutant %s: %w", m.ID, err)
	}
	return diff, nil
}

func sorted(results []mutant.Result) []mutant.Result {
	return slices.SortedStableFunc(slices.Values(results), func(a, b mutant.Result) int {
		return cmp.Or(
			cmp.Compare(a.Mutant.File, b.Mutant.File),
			cmp.Compare(a.Mutant.Line, b.Mutant.Line),
			cmp.Compare(a.Mutant.ID, b.Mutant.ID),
		)
	})
}

func filter(results []mutant.Result, keep func(mutant.Result) bool) []mutant.Result {
	var kept []mutant.Result
	for _, r := range results {
		if keep(r) {
			kept = append(kept, r)
		}
	}
	return kept
}
