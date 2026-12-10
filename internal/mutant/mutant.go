// Package mutant holds the types shared by every stage and the byte-level edit operations on them.
package mutant

import (
	"fmt"
	"slices"
)

type Kind string

type Hint string

const HintOutput Hint = "output"

// Edit replaces the bytes [Start, End) of the original file with New.
type Edit struct {
	Start, End int
	New        string
}

type Mutant struct {
	ID    string
	Kind  Kind
	File  string
	Abs   string
	Pkg   string
	Func  string
	Line  int
	Edits []Edit
	Hint  Hint
	Why   string
}

// Sorted returns edits in application order for a file of size bytes. It fails when an edit lies outside the
// file or two edits overlap. Edits that only touch are allowed; insertions at one offset keep their given order.
func Sorted(edits []Edit, size int) ([]Edit, error) {
	sorted := slices.Clone(edits)
	slices.SortStableFunc(sorted, func(a, b Edit) int {
		if a.Start != b.Start {
			return a.Start - b.Start
		}
		return a.End - b.End
	})
	last := 0
	for _, e := range sorted {
		if e.Start < 0 || e.End < e.Start || e.End > size {
			return nil, fmt.Errorf("edit [%d, %d) is outside the file (%d bytes)", e.Start, e.End, size)
		}
		if e.Start < last {
			return nil, fmt.Errorf("edit [%d, %d) overlaps the edit ending at %d", e.Start, e.End, last)
		}
		last = e.End
	}
	return sorted, nil
}

// Apply returns src with edits applied. The edits are validated as by Sorted.
func Apply(src []byte, edits []Edit) ([]byte, error) {
	sorted, err := Sorted(edits, len(src))
	if err != nil {
		return nil, err
	}
	return splice(src, span{0, len(src)}, sorted), nil
}

type span struct{ start, end int }

// splice returns the bytes of src within s after applying sorted, which must all lie within s.
func splice(src []byte, s span, sorted []Edit) []byte {
	out := make([]byte, 0, s.end-s.start)
	last := s.start
	for _, e := range sorted {
		out = append(out, src[last:e.Start]...)
		out = append(out, e.New...)
		last = e.End
	}
	return append(out, src[last:s.end]...)
}
