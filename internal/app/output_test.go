package app

import (
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/report"
)

// TestJSONKeepsPreFilterSummaryOffStdout calls writeStdout itself: only a package that needs cgo disables the
// pre-filter, and a fixture like that would make the suite depend on a C compiler.
func TestJSONKeepsPreFilterSummaryOffStdout(t *testing.T) {
	const abs = "/module/p.go"
	run := report.Run{
		Results: []mutant.Result{{
			Mutant: mutant.Mutant{ID: "p.go:F:NEGATION:1", File: "p.go", Abs: abs, Line: 1,
				Edits: []mutant.Edit{{Start: 0, End: 1}}},
			Status: mutant.StatusKilled,
		}},
		Sources:        map[string][]byte{abs: []byte("-x\n")},
		Discarded:      2,
		FilterDisabled: []string{"example.com/module/cgo", "example.com/module/sys"},
	}
	var stdout, stderr strings.Builder
	if err := writeStdout(invocation{stdout: &stdout, stderr: &stderr}, options{json: true}, run); err != nil {
		t.Fatal(err)
	}
	const wantStderr = "go-mutants: pre-filter discarded 2 candidates\n" +
		"go-mutants: pre-filter disabled for: example.com/module/cgo, example.com/module/sys\n"
	if stderr.String() != wantStderr {
		t.Errorf("stderr %q, want %q", stderr.String(), wantStderr)
	}
	if out := stdout.String(); strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, `{"id":"p.go:F:NEGATION:1",`) {
		t.Errorf("stdout %q, want the one JSON line of the mutant and nothing else", out)
	}
}
