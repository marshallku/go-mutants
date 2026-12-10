package viable_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/source"
	"github.com/marshallku/go-mutants/internal/testmod"
	"github.com/marshallku/go-mutants/internal/viable"
)

var fixtures = map[string]string{
	"pass/p.go": `package pass

import "unsafe"

func Ready() bool {
	return true
}

func Size() uintptr { return unsafe.Sizeof(0) }
`,
	"imp/p.go": `package imp

import "fmt"

func Hello() {
	fmt.Println("hi")
}
`,
	"alias/p.go": `package alias

import (
	"os"
	str "strings"
)

func Up(s string) string {
	s = str.ToUpper(s)
	return s + os.DevNull
}
`,
	"uv/p.go": `package uv

func record(int) {}

func Total(xs []int) {
	n := len(xs)
	record(n)
}
`,
	"vd/p.go": `package vd

func pair() (int, int) { return 1, 2 }

func record(...int) {}

func Both() {
	var total = 3
	k, v := pair()
	record(total, k, v)
}
`,
	"sw/p.go": `package sw

func record(int) {}

func Pick(kind int, ch chan int) {
	switch kind {
	case 1:
		n := kind * 2
		record(n)
	}
	select {
	case got := <-ch:
		m := got + 1
		record(m)
	}
}
`,
	"ret/p.go": `package ret

func One() int {
	return 1
}
`,
	"hdr/p.go": `package hdr

func load() (int, bool) { return 1, true }

func record(int) {}

func Use() {
	if v, ok := load(); ok {
		record(v)
	}
}
`,
	"rng/p.go": `package rng

func record(int) {}

func Each(xs []int) {
	for _, x := range xs {
		record(x)
	}
	for _, y := range xs { record(y) }
}

func Count(xs []int) int {
	for n := len(xs); ; {
		return n
	}
}

func Kind(xs []int) int {
	switch m := len(xs); {
	case true:
		return m
	}
	return 0
}
`,
}

type change struct{ old, new string }

func TestCheck(t *testing.T) {
	tests := []struct {
		name    string
		file    string
		changes []change
		// wantDiff is the diff of the returned mutant; "" means the mutant is discarded.
		wantDiff string
	}{
		{
			name:     "viable mutant passes unchanged",
			file:     "pass/p.go",
			changes:  []change{{"return true", "return false"}},
			wantDiff: "@@ -6 +6 @@\n-\treturn true\n+\treturn false\n",
		},
		{
			name:     "unused import becomes a blank import",
			file:     "imp/p.go",
			changes:  []change{{"\tfmt.Println(\"hi\")\n", ""}},
			wantDiff: "@@ -3 +3 @@\n-import \"fmt\"\n+import _ \"fmt\"\n@@ -6 +5,0 @@\n-\tfmt.Println(\"hi\")\n",
		},
		{
			name:     "unused named import is renamed to blank",
			file:     "alias/p.go",
			changes:  []change{{"\ts = str.ToUpper(s)\n", ""}},
			wantDiff: "@@ -5 +5 @@\n-\tstr \"strings\"\n+\t_ \"strings\"\n@@ -9 +8,0 @@\n-\ts = str.ToUpper(s)\n",
		},
		{
			name:     "unused short variable declaration gets a blank use",
			file:     "uv/p.go",
			changes:  []change{{"\trecord(n)\n", ""}},
			wantDiff: "@@ -7 +7 @@\n-\trecord(n)\n+\t_ = n\n",
		},
		{
			name:    "unused var declaration and two variables of one statement",
			file:    "vd/p.go",
			changes: []change{{"\trecord(total, k, v)\n", ""}},
			wantDiff: "@@ -8,0 +9 @@\n+\t_ = total\n" +
				"@@ -10 +11,2 @@\n-\trecord(total, k, v)\n+\t_ = k\n+\t_ = v\n",
		},
		{
			name:     "unused variable in a switch case body",
			file:     "sw/p.go",
			changes:  []change{{"\t\trecord(n)\n", ""}},
			wantDiff: "@@ -9 +9 @@\n-\t\trecord(n)\n+\t\t_ = n\n",
		},
		{
			name:     "unused variable in a select case body",
			file:     "sw/p.go",
			changes:  []change{{"\t\trecord(m)\n", ""}},
			wantDiff: "@@ -14 +14 @@\n-\t\trecord(m)\n+\t\t_ = m\n",
		},
		{
			name:     "repair right before the mutated text",
			file:     "alias/p.go",
			changes:  []change{{"\"os\"", "\"strings\""}, {" + os.DevNull", ""}},
			wantDiff: "@@ -4 +4 @@\n-\t\"os\"\n+\t_ \"strings\"\n@@ -10 +10 @@\n-\treturn s + os.DevNull\n+\treturn s\n",
		},
		{
			name:    "import of a package that is not a loaded dependency",
			file:    "imp/p.go",
			changes: []change{{"\"fmt\"", "\"os\""}, {"\tfmt.Println(\"hi\")\n", ""}},
		},
		{
			name:     "repair right after the mutated text",
			file:     "uv/p.go",
			changes:  []change{{"record(n)", "m := n"}},
			wantDiff: "@@ -7 +7,2 @@\n-\trecord(n)\n+\tm := n\n+\t_ = m\n",
		},
		{
			name:    "unused variable declared by a select case is not repairable",
			file:    "sw/p.go",
			changes: []change{{"m := got + 1", "m := 1"}},
		},
		{
			name:     "unused variable declared in an if header gets a blank use in the body",
			file:     "hdr/p.go",
			changes:  []change{{"\t\trecord(v)\n", ""}},
			wantDiff: "@@ -9 +9 @@\n-\t\trecord(v)\n+\t\t_ = v\n",
		},
		{
			name:     "unused range variable gets a blank use in the body",
			file:     "rng/p.go",
			changes:  []change{{"\t\trecord(x)\n", ""}},
			wantDiff: "@@ -7 +7 @@\n-\t\trecord(x)\n+\t\t_ = x\n",
		},
		{
			name:     "unused range variable of a one-line body",
			file:     "rng/p.go",
			changes:  []change{{"record(y)", ""}},
			wantDiff: "@@ -9 +9 @@\n-\tfor _, y := range xs { record(y) }\n+\tfor _, y := range xs { _ = y;  }\n",
		},
		{
			name:     "unused variable declared in a for header gets a blank use in the body",
			file:     "rng/p.go",
			changes:  []change{{"return n", "return 0"}},
			wantDiff: "@@ -14 +14,2 @@\n-\t\treturn n\n+\t\t_ = n\n+\t\treturn 0\n",
		},
		{
			name:    "unused variable declared in a switch header is not repairable",
			file:    "rng/p.go",
			changes: []change{{"return m", "return 1"}},
		},
		{
			name:    "body repair that falls inside the mutated text",
			file:    "rng/p.go",
			changes: []change{{"xs {\n\t\trecord(x)\n", "xs { // gone\n"}},
		},
		{
			name:    "missing return is not repairable",
			file:    "ret/p.go",
			changes: []change{{"\treturn 1\n", ""}},
		},
		{
			name:    "repairable error next to an unrepairable one",
			file:    "imp/p.go",
			changes: []change{{"fmt.Println(\"hi\")", "return 1"}},
		},
		{
			name:    "repair that falls inside the mutated text",
			file:    "uv/p.go",
			changes: []change{{"record(n)", "m := n\n\tn++"}},
		},
		{
			name:    "type error away from any identifier",
			file:    "uv/p.go",
			changes: []change{{"len(xs)", "1 + \"s\""}},
		},
		{
			name:    "syntax error",
			file:    "ret/p.go",
			changes: []change{{"return 1", "return ("}},
		},
		{
			name:    "repair that does not remove the error",
			file:    "uv/p.go",
			changes: []change{{"len(xs)", "missing"}},
		},
	}

	module, err := source.Go{Dir: testmod.Write(t, fixtures)}.Load([]string{"./..."})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	files := map[string]*source.File{}
	filters := map[string]*viable.Filter{}
	for _, pkg := range module.Packages {
		filter := viable.New(pkg)
		if filter.Disabled() {
			t.Fatalf("filter for %s is disabled", pkg.ImportPath)
		}
		for _, f := range pkg.Files {
			files[f.Rel] = f
			filters[f.Rel] = filter
		}
	}

	parsedFiles := func() int {
		n := 0
		module.Packages[0].Fset.Iterate(func(*token.File) bool {
			n++
			return true
		})
		return n
	}
	before := parsedFiles()

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			file := files[tt.file]
			m := mutant.Mutant{ID: tt.name, Abs: file.Abs, Line: 1, Edits: edits(t, file.Src, tt.changes)}
			got, ok, err := filters[tt.file].Check(m)
			if err != nil {
				t.Fatalf("Check: %v", err)
			}
			if !ok {
				if tt.wantDiff != "" {
					t.Fatalf("Check discarded the mutant, want diff:\n%s", tt.wantDiff)
				}
				return
			}
			diff, err := mutant.Diff(file.Src, got.Edits)
			if err != nil {
				t.Fatalf("Diff of the returned edits: %v", err)
			}
			if diff != tt.wantDiff {
				t.Errorf("Check kept the mutant with diff:\n%s\nwant:\n%s", diff, tt.wantDiff)
			}
			if got.ID != m.ID || got.Abs != m.Abs || got.Line != m.Line {
				t.Errorf("Check changed the mutant's identity: %+v", got)
			}
		})
	}

	t.Run("malformed mutants are errors", func(t *testing.T) {
		file := files["ret/p.go"]
		malformed := []mutant.Mutant{
			{ID: "unknown file", Abs: file.Abs + ".missing"},
			{ID: "edit outside the file", Abs: file.Abs, Edits: []mutant.Edit{{Start: 0, End: len(file.Src) + 1}}},
		}
		for _, m := range malformed {
			if _, ok, err := filters["ret/p.go"].Check(m); err == nil {
				t.Errorf("%s: Check = %v without an error", m.ID, ok)
			}
		}
	})

	if after := parsedFiles(); after != before {
		t.Errorf("the package file set grew from %d to %d files; every check must release what it parsed", before, after)
	}
}

func TestFilterDisabledWhenOriginalDoesNotTypeCheck(t *testing.T) {
	const (
		path = "/broken/p.go"
		src  = "package broken\n\nfunc One() int {\n\treturn undeclared\n}\n"
	)
	fset := token.NewFileSet()
	syntax, err := parser.ParseFile(fset, path, src, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	pkg := &source.Package{ImportPath: "example.com/broken", Fset: fset, Syntax: []*ast.File{syntax}}
	pkg.Files = []*source.File{{Abs: path, Rel: "p.go", Src: []byte(src), Syntax: syntax, Pkg: pkg}}

	filter := viable.New(pkg)
	if !filter.Disabled() {
		t.Fatal("filter is enabled for a package that does not type-check")
	}
	unviable := mutant.Mutant{ID: "x", Abs: path, Edits: edits(t, []byte(src), []change{{"\treturn undeclared\n", ""}})}
	got, ok, err := filter.Check(unviable)
	if err != nil || !ok || !reflect.DeepEqual(got, unviable) {
		t.Errorf("Check = %+v, %v, %v; want the mutant passed through unchanged", got, ok, err)
	}
}

func edits(t *testing.T, src []byte, changes []change) []mutant.Edit {
	t.Helper()
	var out []mutant.Edit
	for _, c := range changes {
		if strings.Count(string(src), c.old) != 1 {
			t.Fatalf("%q does not occur exactly once in the fixture", c.old)
		}
		start := strings.Index(string(src), c.old)
		out = append(out, mutant.Edit{Start: start, End: start + len(c.old), New: c.new})
	}
	return out
}
