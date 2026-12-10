package patch_test

import (
	"encoding/json"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/patch"
	"github.com/marshallku/go-mutants/internal/source"
	"github.com/marshallku/go-mutants/internal/testmod"
)

const (
	calcSrc = `package calc

func Sum(xs []int) int {
	total := 0
	for _, x := range xs {
		total += x
	}
	return total
}

var limit = 3
`
	tailSrc = "package calc\n\nfunc Tail() int { return 1 }"
	calcPkg = testmod.ModulePath + "/calc"
	// offTarget is the one line of calc.go the rules keep from changing.
	offTarget = 10
)

// edit replaces the only occurrence of old in src with new.
func edit(t *testing.T, src, old, new string) mutant.Edit {
	t.Helper()
	if strings.Count(src, old) != 1 {
		t.Fatalf("%q does not occur exactly once", old)
	}
	start := strings.Index(src, old)
	return mutant.Edit{Start: start, End: start + len(old), New: new}
}

func insertion(t *testing.T, src, before, text string) mutant.Edit {
	t.Helper()
	e := edit(t, src, before, "")
	return mutant.Edit{Start: e.Start, End: e.Start, New: text}
}

func TestLoad(t *testing.T) {
	root := testmod.Write(t, map[string]string{
		"calc/calc.go": calcSrc,
		"calc/tail.go": tailSrc,
		"calc/skip.go": "//go:build ignore\n\npackage calc\n\nvar ignored = 1\n",
		"util/util.go": "package util\n\nfunc One() int { return 1 }\n",
	})
	module, err := source.Go{Dir: root}.Load([]string{"./..."})
	if err != nil {
		t.Fatal(err)
	}
	calc, tail := filepath.Join(root, "calc", "calc.go"), filepath.Join(root, "calc", "tail.go")
	accepted := func(file, abs, fn, hash string, line int, edits ...mutant.Edit) *mutant.Mutant {
		return &mutant.Mutant{
			ID: file + ":" + fn + ":PATCH:" + hash, Kind: mutant.KindPatch, File: file, Abs: abs, Pkg: calcPkg,
			Func: fn, Line: line, Edits: edits, Why: "fixture",
		}
	}
	const calcFile, tailFile = "calc/calc.go", "calc/tail.go"
	tests := []struct {
		name string
		// line is the raw patch line; when empty, file and diff are marshalled with the why "fixture".
		line, file, diff string
		want             *mutant.Mutant
		// wantReason is a part of the rejection reason; "" means the line is accepted as want.
		wantReason string
	}{
		{
			name: "hunk only",
			file: calcFile,
			diff: "@@ -6 +6 @@\n-\t\ttotal += x\n+\t\ttotal -= x\n",
			want: accepted(calcFile, calc, "Sum", "7066e361", 6, edit(t, calcSrc, "\t\ttotal += x\n", "\t\ttotal -= x\n")),
		},
		{
			name: "prefixed headers with timestamps and two hunks",
			file: calcFile,
			diff: "--- a/calc/calc.go\t2026-12-11 10:00:00\n+++ b/calc/calc.go\t2026-12-11 10:00:00\n" +
				"@@ -4 +4 @@\n-\ttotal := 0\n+\ttotal := 1\n@@ -8 +8 @@\n-\treturn total\n+\treturn -total\n",
			want: accepted(calcFile, calc, "Sum", "854c13ab", 4,
				edit(t, calcSrc, "\ttotal := 0\n", "\ttotal := 1\n"),
				edit(t, calcSrc, "\treturn total\n", "\treturn -total\n")),
		},
		{
			name: "insertion between context lines",
			file: calcFile,
			diff: "@@ -5,3 +5,4 @@\n \tfor _, x := range xs {\n \t\ttotal += x\n+\t\ttotal++\n \t}\n",
			want: accepted(calcFile, calc, "Sum", "851986a5", 7, insertion(t, calcSrc, "\t}\n", "\t\ttotal++\n")),
		},
		{
			name: "unprefixed headers and an empty context line without its space",
			file: calcFile,
			diff: "--- calc/calc.go\n+++ calc/calc.go\n@@ -1,3 +1,3 @@\n package calc\n\n-func Sum(xs []int) int {\n+func Sum(ys []int) int {\n",
			want: accepted(calcFile, calc, "Sum", "6b759f68", 3,
				edit(t, calcSrc, "func Sum(xs []int) int {\n", "func Sum(ys []int) int {\n")),
		},
		{
			name: "last line without newline",
			file: tailFile,
			diff: "@@ -3 +3 @@\n-func Tail() int { return 1 }\n\\ No newline at end of file\n" +
				"+func Tail() int { return 2 }\n\\ No newline at end of file\n",
			want: accepted(tailFile, tail, "Tail", "1e84cb60", 3,
				edit(t, tailSrc, "func Tail() int { return 1 }", "func Tail() int { return 2 }")),
		},
		{
			name: "two added lines and no newline at the end of the diff",
			file: calcFile,
			diff: "@@ -6 +6,2 @@\n-\t\ttotal += x\n+\t\ttotal += x\n+\t\ttotal *= 2",
			want: accepted(calcFile, calc, "Sum", "90da5da6", 6,
				edit(t, calcSrc, "\t\ttotal += x\n", "\t\ttotal += x\n\t\ttotal *= 2\n")),
		},
		{
			name: "outside any function",
			file: calcFile,
			diff: "@@ -11 +11 @@\n-var limit = 3\n+var limit = 4\n",
			want: accepted(calcFile, calc, "_", "7a10bea4", 11, edit(t, calcSrc, "var limit = 3\n", "var limit = 4\n")),
		},
		{
			name:       "same diff again",
			file:       calcFile,
			diff:       "@@ -11 +11 @@\n-var limit = 3\n+var limit = 4\n",
			wantReason: "repeats the patch on line 13",
		},
		{name: "not JSON", line: `{"file": `, wantReason: "not a JSON object"},
		{
			name:       "text after the object",
			line:       `{"file":"calc/calc.go","diff":"@@ -11 +11 @@\n-var limit = 3\n+var limit = 5\n","why":"x"} {}`,
			wantReason: "text follows the object",
		},
		{
			name:       "unknown field",
			line:       `{"file":"calc/calc.go","diff":"@@ -11 +11 @@\n-var limit = 3\n+var limit = 5\n","why":"x","reason":"y"}`,
			wantReason: "not a JSON object",
		},
		{name: "no file", line: `{"diff":"@@ -11 +11 @@\n-var limit = 3\n+var limit = 5\n","why":"x"}`, wantReason: "file is missing"},
		{name: "no diff", line: `{"file":"calc/calc.go","why":"x"}`, wantReason: "diff is missing"},
		{name: "path leaves the module", file: "../calc.go", diff: "@@ -1 +1 @@\n-a\n+b\n", wantReason: "outside the module"},
		{name: "file left out by a build constraint", file: "calc/skip.go", diff: "@@ -5 +5 @@\n-var ignored = 1\n+var ignored = 2\n", wantReason: "not a mutation target"},
		{name: "stray line", file: calcFile, diff: "hello\n@@ -11 +11 @@\n-var limit = 3\n+var limit = 5\n", wantReason: "diff line 1 is neither"},
		{
			name:       "file in a second package",
			file:       "util/util.go",
			diff:       "@@ -3 +3 @@\n-func One() int { return 1 }\n+func One() int { return 1 }\n",
			wantReason: "changes nothing",
		},
		{name: "headers only", file: calcFile, diff: "--- a/calc/calc.go\n+++ b/calc/calc.go\n", wantReason: "no hunk"},
		{
			name:       "+++ header of another file",
			file:       calcFile,
			diff:       "--- a/calc/calc.go\n+++ b/calc/tail.go\n@@ -11 +11 @@\n-var limit = 3\n+var limit = 5\n",
			wantReason: `"+++ b/calc/tail.go" names another file`,
		},
		{
			name:       "--- header alone",
			file:       calcFile,
			diff:       "--- a/calc/calc.go\n@@ -11 +11 @@\n-var limit = 3\n+var limit = 5\n",
			wantReason: "without a +++ header",
		},
		{
			name:       "header after a hunk",
			file:       calcFile,
			diff:       "@@ -11 +11 @@\n-var limit = 3\n+var limit = 5\n--- a/calc/tail.go\n+++ b/calc/tail.go\n",
			wantReason: "more than one file",
		},
		{name: "body line without an operation", file: calcFile, diff: "@@ -11 +11 @@\n*var limit = 3\n", wantReason: "starts with '*'"},
		{name: "malformed hunk header", file: calcFile, diff: "@@ -x +1 @@\n-var limit = 3\n", wantReason: "malformed hunk header"},
		{name: "body shorter than its header", file: calcFile, diff: "@@ -10,3 +10,3 @@\n \n-var limit = 3\n+var limit = 5\n", wantReason: "ends before"},
		{name: "body longer than its header", file: calcFile, diff: "@@ -11 +11,2 @@\n-var limit = 3\n-var more = 1\n+var limit = 5\n", wantReason: "more lines than its header"},
		{
			name:       "hunks out of order",
			file:       calcFile,
			diff:       "@@ -8 +8 @@\n-\treturn total\n+\treturn 0\n@@ -4 +4 @@\n-\ttotal := 0\n+\ttotal := 1\n",
			wantReason: "out of order",
		},
		{name: "past the end of the file", file: calcFile, diff: "@@ -12 +12 @@\n-x\n+y\n", wantReason: "past the file's 11 lines"},
		{name: "changes nothing", file: calcFile, diff: "@@ -11 +11 @@\n-var limit = 3\n+var limit = 3\n", wantReason: "changes nothing"},
		{
			name:       "every removed line must be a target line",
			file:       calcFile,
			diff:       "@@ -8,3 +8 @@\n-\treturn total\n-}\n-\n+}\n",
			wantReason: "changes line 10, which is not a target line",
		},
	}

	var input strings.Builder
	for _, tt := range tests {
		line := tt.line
		if line == "" {
			data, err := json.Marshal(map[string]string{"file": tt.file, "diff": tt.diff, "why": "fixture"})
			if err != nil {
				t.Fatal(err)
			}
			line = string(data)
		}
		input.WriteString(line + "\n\n")
	}
	mutants, rejections, err := patch.Load(strings.NewReader(input.String()), patch.Rules{
		Module:  module,
		Targets: func(file string, line int) bool { return file != calcFile || line != offTarget },
	})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	byLine := map[int]patch.Rejection{}
	for _, r := range rejections {
		byLine[r.Line] = r
	}
	for i, tt := range tests {
		line := 2*i + 1
		r, rejected := byLine[line]
		if tt.wantReason != "" {
			if !rejected || !strings.Contains(r.Reason, tt.wantReason) || r.File != tt.file {
				t.Errorf("%s: line %d rejected %v as %+v, want a rejection of file %q naming %q",
					tt.name, line, rejected, r, tt.file, tt.wantReason)
			}
			continue
		}
		if rejected {
			t.Errorf("%s: line %d rejected: %s", tt.name, line, r.Reason)
			continue
		}
		if len(mutants) == 0 || !reflect.DeepEqual(mutants[0], *tt.want) {
			t.Errorf("%s: got %+v, want %+v", tt.name, mutants, *tt.want)
		}
		if len(mutants) > 0 {
			mutants = mutants[1:]
		}
	}
	if len(mutants) > 0 {
		t.Errorf("unexpected mutants %+v", mutants)
	}
}
