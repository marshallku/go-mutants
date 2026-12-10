package app

import (
	"bytes"
	"fmt"
	"os"
	"unicode"

	"github.com/marshallku/go-mutants/internal/coverage"
	"github.com/marshallku/go-mutants/internal/mutant"
)

const (
	coverDirPattern  = "go-mutants-cover-"
	coverProfileName = "cover.out"
)

// probe finds the mutants whose change the baseline tests never executed.
type probe struct {
	// module is the module path, which starts every file name of a cover profile.
	module string
	// sources holds the original content of the mutated files by absolute path.
	sources map[string][]byte
	// changes holds, by mutant ID, the edits a rule-based mutant makes itself, without the repairs of the
	// pre-filter: a repair only keeps the file compiling, wherever it lands. A patch has no entry and always
	// runs, because its text may close the block around it and so run where the replaced lines never did.
	changes map[string][]mutant.Edit
}

// unexecuted reads the cover profile the baseline wrote and returns the test for runner.Config.Unexecuted: a
// mutant is unexecuted when every edit it makes lies within a coverage block that never ran.
func (p *probe) unexecuted(profilePath string) (func(mutant.Mutant) bool, error) {
	file, err := os.Open(profilePath)
	if err != nil {
		return nil, fmt.Errorf("cover profile: %w", err)
	}
	defer file.Close()
	profile, err := coverage.Parse(file, p.module)
	if err != nil {
		return nil, err
	}
	return func(m mutant.Mutant) bool {
		changes := p.changes[m.ID]
		src := p.sources[m.Abs]
		for _, e := range changes {
			start, end := changedSpan(src, e)
			if !profile.Unexecuted(m.File, positionOf(src, start), positionOf(src, end)) {
				return false
			}
		}
		return len(changes) > 0
	}, nil
}

// changedSpan returns the bytes of src that e replaces, without the white space around them, which no coverage
// block spans. An insertion counts as the one byte it lands on: put at the very end of a block, as a break after
// the if statement that closes a loop body is, it runs although that block does not.
func changedSpan(src []byte, e mutant.Edit) (start, end int) {
	removed := src[e.Start:e.End]
	start = e.End - len(bytes.TrimLeftFunc(removed, unicode.IsSpace))
	end = e.Start + len(bytes.TrimRightFunc(removed, unicode.IsSpace))
	if start >= end {
		return e.Start, e.Start + 1
	}
	return start, end
}

// positionOf turns a byte offset of src, or the offset one past its end, into a line and a byte column.
func positionOf(src []byte, offset int) coverage.Pos {
	before := src[:min(offset, len(src))]
	lineStart := bytes.LastIndexByte(before, '\n') + 1
	return coverage.Pos{Line: bytes.Count(before, []byte("\n")) + 1, Col: offset - lineStart + 1}
}
