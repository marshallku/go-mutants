package mutant

import (
	"bytes"
	"fmt"
	"strings"
)

const noNewlineMarker = "\\ No newline at end of file\n"

type hunk struct {
	oldStart int
	old, new [][]byte
}

// Diff renders edits to src as unified diff hunks without context lines: one "@@" header per run of changed
// lines, then its "-" and "+" lines. Line ranges follow git's notation.
func Diff(src []byte, edits []Edit) (string, error) {
	sorted, err := Sorted(edits, len(src))
	if err != nil {
		return "", err
	}
	var hunks []hunk
	for len(sorted) > 0 {
		region := lineRegion(src, sorted[0])
		n := 1
		for n < len(sorted) && lineStart(src, sorted[n].Start) < region.end {
			region.end = max(region.end, lineRegion(src, sorted[n]).end)
			n++
		}
		hunks = appendHunk(hunks, newHunk(src, region, sorted[:n]))
		sorted = sorted[n:]
	}
	return render(hunks), nil
}

func lineStart(src []byte, offset int) int {
	return bytes.LastIndexByte(src[:offset], '\n') + 1
}

// lineRegion returns the whole lines an edit touches, through the line that holds its end offset: an edit that
// removes a newline joins that line to its own.
func lineRegion(src []byte, e Edit) span {
	start := lineStart(src, e.Start)
	next := bytes.IndexByte(src[e.End:], '\n')
	if next < 0 {
		return span{start, len(src)}
	}
	return span{start, e.End + next + 1}
}

func newHunk(src []byte, region span, sorted []Edit) hunk {
	before := bytes.SplitAfter(src[region.start:region.end], []byte("\n"))
	after := bytes.SplitAfter(splice(src, region, sorted), []byte("\n"))
	before, after = dropEmptyTail(before), dropEmptyTail(after)

	prefix := 0
	for prefix < len(before) && prefix < len(after) && bytes.Equal(before[prefix], after[prefix]) {
		prefix++
	}
	before, after = before[prefix:], after[prefix:]
	for len(before) > 0 && len(after) > 0 && bytes.Equal(before[len(before)-1], after[len(after)-1]) {
		before, after = before[:len(before)-1], after[:len(after)-1]
	}
	return hunk{
		oldStart: bytes.Count(src[:region.start], []byte("\n")) + prefix,
		old:      before,
		new:      after,
	}
}

func dropEmptyTail(lines [][]byte) [][]byte {
	if len(lines[len(lines)-1]) == 0 {
		return lines[:len(lines)-1]
	}
	return lines
}

func appendHunk(hunks []hunk, h hunk) []hunk {
	if len(h.old) == 0 && len(h.new) == 0 {
		return hunks
	}
	if len(hunks) == 0 {
		return append(hunks, h)
	}
	last := &hunks[len(hunks)-1]
	if last.oldStart+len(last.old) != h.oldStart {
		return append(hunks, h)
	}
	last.old = append(last.old, h.old...)
	last.new = append(last.new, h.new...)
	return hunks
}

func render(hunks []hunk) string {
	var out strings.Builder
	shift := 0
	for _, h := range hunks {
		fmt.Fprintf(&out, "@@ -%s +%s @@\n", lineRange(h.oldStart, len(h.old)), lineRange(h.oldStart+shift, len(h.new)))
		writeLines(&out, '-', h.old)
		writeLines(&out, '+', h.new)
		shift += len(h.new) - len(h.old)
	}
	return out.String()
}

// lineRange formats a range whose first line has the 0-based index first. An empty range names the line before it.
func lineRange(first, count int) string {
	switch count {
	case 0:
		return fmt.Sprintf("%d,0", first)
	case 1:
		return fmt.Sprintf("%d", first+1)
	default:
		return fmt.Sprintf("%d,%d", first+1, count)
	}
}

func writeLines(out *strings.Builder, sign byte, lines [][]byte) {
	for _, line := range lines {
		out.WriteByte(sign)
		out.Write(line)
		if !bytes.HasSuffix(line, []byte("\n")) {
			out.WriteString("\n" + noNewlineMarker)
		}
	}
}
