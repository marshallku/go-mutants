package patch

import (
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const (
	oldHeader = "--- "
	newHeader = "+++ "
	oldPrefix = "a/"
	newPrefix = "b/"

	opContext   = ' '
	opRemove    = '-'
	opAdd       = '+'
	opNoNewline = '\\'
)

var hunkHeader = regexp.MustCompile(`^@@ -(\d+)(?:,(\d+))? \+\d+(?:,(\d+))? @@`)

type hunk struct {
	// oldStart is the 1-based first original line, or for a hunk without original lines the line it follows.
	oldStart int
	oldCount int
	body     []bodyLine
}

type bodyLine struct {
	op   byte
	text string
}

// parseDiff reads a unified diff of file: hunks, optionally after one "---"/"+++" header pair whose paths name
// file with or without the a/ and b/ prefixes.
func parseDiff(diff, file string) ([]hunk, error) {
	lines := strings.SplitAfter(diff, "\n")
	if lines[len(lines)-1] == "" {
		lines = lines[:len(lines)-1]
	}
	var hunks []hunk
	headers := false
	for i := 0; i < len(lines); {
		switch line := lines[i]; {
		case strings.HasPrefix(line, oldHeader):
			if headers || len(hunks) > 0 {
				return nil, errors.New("diff covers more than one file")
			}
			if err := checkHeaders(lines[i:], file); err != nil {
				return nil, err
			}
			headers = true
			i += 2
		case strings.HasPrefix(line, "@@"):
			h, next, err := parseHunk(lines, i)
			if err != nil {
				return nil, err
			}
			hunks = append(hunks, h)
			i = next
		default:
			return nil, fmt.Errorf("diff line %d is neither a ---/+++ header nor part of a hunk", i+1)
		}
	}
	if len(hunks) == 0 {
		return nil, errors.New("diff holds no hunk")
	}
	return hunks, nil
}

func checkHeaders(lines []string, file string) error {
	if len(lines) < 2 || !strings.HasPrefix(lines[1], newHeader) {
		return errors.New("diff has a --- header without a +++ header")
	}
	for _, h := range []struct{ line, header, prefix string }{
		{lines[0], oldHeader, oldPrefix},
		{lines[1], newHeader, newPrefix},
	} {
		name, _, _ := strings.Cut(strings.TrimSuffix(strings.TrimPrefix(h.line, h.header), "\n"), "\t")
		if name != file && name != h.prefix+file {
			return fmt.Errorf("diff header %q names another file than %s", strings.TrimSpace(h.line), file)
		}
	}
	return nil
}

// parseHunk reads the hunk whose header is lines[at] and returns it with the index of the line after it.
func parseHunk(lines []string, at int) (hunk, int, error) {
	h, newCount, err := parseHunkHeader(lines[at])
	if err != nil {
		return hunk{}, 0, fmt.Errorf("diff line %d is a malformed hunk header", at+1)
	}
	oldLeft, newLeft := h.oldCount, newCount
	i := at + 1
	for ; oldLeft > 0 || newLeft > 0; i++ {
		if i == len(lines) {
			return hunk{}, 0, fmt.Errorf("hunk at diff line %d ends before the lines its header counts", at+1)
		}
		line := lines[i]
		if line == "\n" {
			// Editors and models often strip the single space of an empty context line.
			line = " \n"
		}
		if !strings.HasSuffix(line, "\n") {
			line += "\n"
		}
		switch op := line[0]; op {
		case opContext:
			oldLeft--
			newLeft--
		case opRemove:
			oldLeft--
		case opAdd:
			newLeft--
		case opNoNewline:
			if err := h.dropNewline(i); err != nil {
				return hunk{}, 0, err
			}
			continue
		default:
			return hunk{}, 0, fmt.Errorf("diff line %d starts with %q, not with a space, -, + or \\", i+1, op)
		}
		if oldLeft < 0 || newLeft < 0 {
			return hunk{}, 0, fmt.Errorf("hunk at diff line %d holds more lines than its header counts", at+1)
		}
		h.body = append(h.body, bodyLine{op: line[0], text: line[1:]})
	}
	if i < len(lines) && lines[i][0] == opNoNewline {
		if err := h.dropNewline(i); err != nil {
			return hunk{}, 0, err
		}
		i++
	}
	return h, i, nil
}

// dropNewline applies the "\ No newline at end of file" marker on diff line i to the body line before it.
func (h *hunk) dropNewline(i int) error {
	if len(h.body) == 0 {
		return fmt.Errorf("diff line %d marks a missing newline before any line", i+1)
	}
	last := &h.body[len(h.body)-1]
	last.text = strings.TrimSuffix(last.text, "\n")
	return nil
}

// parseHunkHeader returns the hunk of an "@@" line, without body, and the line count of its new side.
func parseHunkHeader(line string) (hunk, int, error) {
	m := hunkHeader.FindStringSubmatch(line)
	if m == nil {
		return hunk{}, 0, errors.New("malformed hunk header")
	}
	oldStart, err := strconv.Atoi(m[1])
	if err != nil {
		return hunk{}, 0, err
	}
	oldCount, err := count(m[2])
	if err != nil {
		return hunk{}, 0, err
	}
	newCount, err := count(m[3])
	if err != nil {
		return hunk{}, 0, err
	}
	return hunk{oldStart: oldStart, oldCount: oldCount}, newCount, nil
}

// count reads an optional line count of a hunk range, which is 1 when omitted.
func count(digits string) (int, error) {
	if digits == "" {
		return 1, nil
	}
	return strconv.Atoi(digits)
}

// lines holds a file split after each newline, with the byte offset at which each line starts.
type lines struct {
	text    []string
	offsets []int
	size    int
}

func newLines(src []byte) lines {
	l := lines{size: len(src)}
	offset := 0
	for line := range strings.Lines(string(src)) {
		l.text = append(l.text, line)
		l.offsets = append(l.offsets, offset)
		offset += len(line)
	}
	return l
}

func (l lines) offset(index int) int {
	if index == len(l.text) {
		return l.size
	}
	return l.offsets[index]
}

// change replaces removed original lines starting at the 0-based index first with added; with nothing removed
// it inserts added before line index first.
type change struct {
	first, removed int
	added          string
}

// apply matches every context and removed line of hunks against the file at the stated position, without any
// fuzz, and returns the changes in file order.
func (l lines) apply(hunks []hunk) ([]change, error) {
	var changes []change
	next := 0
	for _, h := range hunks {
		at := h.oldStart - 1
		if h.oldCount == 0 {
			at = h.oldStart
		}
		if at < next || at > len(l.text) {
			return nil, fmt.Errorf("hunk at line %d is out of order or outside the file's %d lines", h.oldStart, len(l.text))
		}
		var pending *change
		for _, b := range h.body {
			if b.op != opAdd {
				if err := l.match(at, b.text); err != nil {
					return nil, err
				}
			}
			if b.op == opContext {
				if pending != nil {
					changes = append(changes, *pending)
					pending = nil
				}
				at++
				continue
			}
			if pending == nil {
				pending = &change{first: at}
			}
			if b.op == opRemove {
				pending.removed++
				at++
				continue
			}
			pending.added += b.text
		}
		if pending != nil {
			changes = append(changes, *pending)
		}
		next = at
	}
	return changes, nil
}

func (l lines) match(index int, want string) error {
	if index >= len(l.text) {
		return fmt.Errorf("the diff expects line %d, past the file's %d lines", index+1, len(l.text))
	}
	if l.text[index] != want {
		return fmt.Errorf("line %d is %q, the diff expects %q", index+1, l.text[index], want)
	}
	return nil
}

func (l lines) edits(changes []change) []mutant.Edit {
	edits := make([]mutant.Edit, 0, len(changes))
	for _, c := range changes {
		edits = append(edits, mutant.Edit{Start: l.offset(c.first), End: l.offset(c.first + c.removed), New: c.added})
	}
	return edits
}
