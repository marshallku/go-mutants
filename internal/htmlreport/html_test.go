package htmlreport_test

import (
	"errors"
	"io"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/htmlreport"
	"github.com/marshallku/go-mutants/internal/mutant"
)

const srcH = `package h

func Log() {
	println("hi")
}

// {{.Evil}} </pre> «ünïcode» 한글
func Hello() string {
	return "<script>alert(1)</script>"
}
`

const srcI = "package i\n\nfunc Two() int { return 2 }\n"

const (
	hostile  = `"<script>alert(1)</script>"`
	renameID = "sub/i.go:_:PATCH:0a1b2c3d"
)

func htmlInput(t *testing.T) htmlreport.Input {
	outputDrop := result("h.go:Log:CALL_DROP:1", "CALL_DROP", "h.go", 4, mutant.StatusLived,
		replace(t, srcH, "\tprintln(\"hi\")\n", 1, ""))
	outputDrop.Mutant.Hint = mutant.HintOutput
	outputDrop.Tests = []string{"./h"}
	uncovered := result("h.go:Hello:STRING:2", "STRING", "h.go", 9, mutant.StatusNotCovered, replace(t, srcH, hostile, 1, `"</pre>"`))
	uncovered.Detail = "no test of the package executes the mutated code"
	emptied := result("h.go:Hello:STRING:1", "STRING", "h.go", 9, mutant.StatusLived, replace(t, srcH, hostile, 1, `""`))
	emptied.Tests = []string{"./h", "./cmd"}
	renamed := result(renameID, "PATCH", "sub/i.go", 1, mutant.StatusKilled, replace(t, srcI, "package i", 1, "package j"))
	renamed.Mutant.Why = "a renamed package breaks every importer"
	renamed.Failure = "--- FAIL: TestImport (0.00s)\n    i_test.go:7: got </pre><script>alert(1)</script>\n"
	return htmlreport.Input{
		Results: []mutant.Result{
			uncovered,
			result("sub/i.go:Two:LITERAL:2", "LITERAL", "sub/i.go", 3, mutant.StatusLived, replace(t, srcI, "2 }", 1, "3 }")),
			outputDrop,
			emptied,
			renamed,
			result("h.go:Log:STRING:1", "STRING", "h.go", 4, mutant.StatusKilled, replace(t, srcH, `"hi"`, 1, `""`)),
			result("sub/i.go:Two:LITERAL:1", "LITERAL", "sub/i.go", 3, mutant.StatusKilled, replace(t, srcI, "2 }", 1, "0 }")),
			result("sub/i.go:_:PATCH:1f2e3d4c", "PATCH", "sub/i.go", 1, mutant.StatusTimedOut, replace(t, srcI, "package i", 1, "package k")),
			result("sub/i.go:Two:LITERAL:3", "LITERAL", "sub/i.go", 3, mutant.StatusNotViable, replace(t, srcI, "2 }", 1, "x }")),
		},
		Sources: map[string][]byte{"h.go": []byte(srcH), "sub/i.go": []byte(srcI)},
	}
}

func writeHTML(t *testing.T, in htmlreport.Input) string {
	t.Helper()
	var b strings.Builder
	if err := htmlreport.WriteHTML(&b, in); err != nil {
		t.Fatalf("WriteHTML: %v", err)
	}
	return b.String()
}

var (
	idPattern        = regexp.MustCompile(`\sid="([^"]*)"`)
	referencePattern = regexp.MustCompile(`(?:href="#|aria-labelledby=")([^"]*)"`)
	countPattern     = regexp.MustCompile(`<dt>([A-Z_]+)</dt><dd>(\d+)</dd>`)
	lineLinkPattern  = regexp.MustCompile(`<dt>Line</dt><dd><a href="#([^"]+)">`)
	markPattern      = regexp.MustCompile(`<td class="mk"><a href="#([^"]+)">([^<]+)</a></td>`)
)

func TestWriteHTML(t *testing.T) {
	out := writeHTML(t, htmlInput(t))

	t.Run("source text is escaped, not markup", func(t *testing.T) {
		for _, raw := range []string{"<script>alert", `"</pre>"`} {
			if strings.Contains(out, raw) {
				t.Errorf("output contains raw %q", raw)
			}
		}
		if opened, closed := strings.Count(out, "<pre"), strings.Count(out, "</pre>"); opened != closed {
			t.Errorf("<pre opened %d times, closed %d times", opened, closed)
		}
		for _, escaped := range []string{
			"&#34;&lt;script&gt;alert(1)&lt;/script&gt;&#34;",
			"{{.Evil}} &lt;/pre&gt; «ünïcode» 한글",
		} {
			if !strings.Contains(out, escaped) {
				t.Errorf("output lacks %q", escaped)
			}
		}
	})

	t.Run("loads nothing from outside the file", func(t *testing.T) {
		for _, ref := range []string{"http:", "https:", "src=", "url(", "@import", "<link"} {
			if strings.Contains(out, ref) {
				t.Errorf("output contains %q", ref)
			}
		}
	})

	t.Run("no score", func(t *testing.T) {
		if strings.Contains(out, "%") || strings.Contains(strings.ToLower(out), "score") {
			t.Error("output shows a percentage or score")
		}
	})

	t.Run("counts per status from the most severe", func(t *testing.T) {
		if !strings.Contains(out, "9 mutants in 2 files") {
			t.Error("output lacks the total of 9 mutants in 2 files")
		}
		var counts []string
		for _, m := range countPattern.FindAllStringSubmatch(out, -1) {
			counts = append(counts, m[1]+" "+m[2])
		}
		if want := []string{"LIVED 3", "NOT_COVERED 1", "TIMED_OUT 1", "KILLED 3", "NOT_VIABLE 1"}; !slices.Equal(counts, want) {
			t.Errorf("counts %q, want %q", counts, want)
		}
	})

	t.Run("every file with its mutants and survivors", func(t *testing.T) {
		order := []string{
			"<code>h.go</code>", "4 mutants, 3 survived", "<code>sub/i.go</code>", "5 mutants, 1 survived",
		}
		assertOrder(t, out[strings.Index(out, ">Files<"):], order)
	})

	t.Run("every link and label points at one element", func(t *testing.T) {
		assertReferencesResolve(t, out)
	})

	t.Run("each mutant links to its source line, marked by the line's most severe mutant", func(t *testing.T) {
		tests := []struct {
			id      string
			line    string
			mark    string
			marksTo string
		}{
			{"h.go:Log:STRING:1", "4", "LIVED ×2", "h.go:Log:CALL_DROP:1"},
			{"h.go:Hello:STRING:2", "9", "LIVED ×2", "h.go:Hello:STRING:1"},
			{renameID, "1", "TIMED_OUT ×2", "sub/i.go:_:PATCH:1f2e3d4c"},
			{"sub/i.go:Two:LITERAL:1", "3", "LIVED ×3", "sub/i.go:Two:LITERAL:2"},
		}
		for _, tt := range tests {
			link := lineLinkPattern.FindStringSubmatch(detailsOf(out, tt.id))
			if link == nil {
				t.Errorf("%s: no link to its line", tt.id)
				continue
			}
			row := rowOf(out, link[1])
			if !strings.Contains(row, `<td class="ln">`+tt.line+`</td>`) {
				t.Errorf("%s links to a row that is not line %s: %s", tt.id, tt.line, row)
			}
			mark := markPattern.FindStringSubmatch(row)
			if mark == nil || mark[2] != tt.mark || mark[1] != anchorOf(out, tt.marksTo) {
				t.Errorf("%s: line %s marked %q, want %q linking to %s", tt.id, tt.line, mark, tt.mark, tt.marksTo)
			}
		}
	})

	t.Run("gaps come before survivors that only drop output", func(t *testing.T) {
		assertOrder(t, out, []string{
			">Gaps (3)<", "h.go:Hello:STRING:1", "h.go:Hello:STRING:2", "sub/i.go:Two:LITERAL:2",
			">Output not verified (1)<", "h.go:Log:CALL_DROP:1",
			">Files<", "h.go:Log:STRING:1",
		})
	})

	t.Run("survivors that only drop output are gaps when the run says so", func(t *testing.T) {
		in := htmlInput(t)
		in.OutputIsGap = true
		strict := writeHTML(t, in)
		assertOrder(t, strict, []string{">Gaps (4)<", "h.go:Log:CALL_DROP:1", "h.go:Hello:STRING:1", ">Files<"})
		if strings.Contains(strict, ">Output not verified (") {
			t.Error("output keeps a section of unverified output")
		}
	})

	t.Run("every mutant is listed with its facts and diff", func(t *testing.T) {
		entries := map[string][]string{
			"h.go:Log:CALL_DROP:1": {
				">LIVED<", "<code>CALL_DROP</code>", ">h.go:4<", "<code>output</code>", "<code>./h</code>",
				"@@ -4 &#43;3,0 @@\n", "-\tprintln(&#34;hi&#34;)\n",
			},
			"h.go:Log:STRING:1": {
				">KILLED<", "<code>STRING</code>", ">h.go:4<", ">none<",
				"@@ -4 &#43;4 @@\n", "-\tprintln(&#34;hi&#34;)\n", "&#43;\tprintln(&#34;&#34;)\n",
			},
			"h.go:Hello:STRING:1": {
				">LIVED<", ">h.go:9<", "<code>./h</code>, <code>./cmd</code>",
				"@@ -9 &#43;9 @@\n", "-\treturn &#34;&lt;script&gt;alert(1)&lt;/script&gt;&#34;\n",
				"&#43;\treturn &#34;&#34;\n",
			},
			"h.go:Hello:STRING:2": {
				">NOT_COVERED<", ">no test of the package executes the mutated code<",
				"@@ -9 &#43;9 @@\n", "-\treturn &#34;&lt;script&gt;alert(1)&lt;/script&gt;&#34;\n",
				"&#43;\treturn &#34;&lt;/pre&gt;&#34;\n",
			},
			renameID: {
				">KILLED<", "<code>PATCH</code>", ">sub/i.go:1<", ">a renamed package breaks every importer<",
				"<dt>Failure</dt><dd><pre>--- FAIL: TestImport (0.00s)\n" +
					"    i_test.go:7: got &lt;/pre&gt;&lt;script&gt;alert(1)&lt;/script&gt;\n</pre></dd>",
				"@@ -1 &#43;1 @@\n", "-package i\n", "&#43;package j\n",
			},
		}
		for id, want := range entries {
			entry := detailsOf(out, id)
			if entry == "" {
				t.Errorf("no expandable entry for %s", id)
				continue
			}
			for _, s := range want {
				if !strings.Contains(entry, s) {
					t.Errorf("entry for %s lacks %q:\n%s", id, s, entry)
				}
			}
		}
	})

	t.Run("only sections that hold a mutant", func(t *testing.T) {
		failed := result("sub/i.go:Two:LITERAL:1", "LITERAL", "sub/i.go", 3, mutant.StatusError, replace(t, srcI, "2 }", 1, "0 }"))
		only := writeHTML(t, htmlreport.Input{
			Results: []mutant.Result{failed},
			Sources: map[string][]byte{"sub/i.go": []byte(srcI)},
		})
		if !strings.Contains(only, ">Could not be judged (1)<") {
			t.Error("output lacks the section of mutants that could not be judged")
		}
		for _, empty := range []string{">Gaps (", ">Output not verified ("} {
			if strings.Contains(only, empty) {
				t.Errorf("output shows the empty section %q", empty)
			}
		}
		assertReferencesResolve(t, only)
	})
}

var errFull = errors.New("disk full")

type fullWriter struct{}

func (fullWriter) Write([]byte) (int, error) { return 0, errFull }

func TestWriteFails(t *testing.T) {
	writers := []struct {
		name  string
		write func(io.Writer, htmlreport.Input) error
	}{
		{"WriteHTML", htmlreport.WriteHTML},
		{"WriteSchemaJSON", htmlreport.WriteSchemaJSON},
	}
	inserting := result("x.go:F:LITERAL:1", "LITERAL", "x.go", 1, mutant.StatusKilled, mutant.Edit{Start: 0, End: 0, New: "y"})
	overrunning := result("x.go:F:LITERAL:1", "LITERAL", "x.go", 1, mutant.StatusKilled, mutant.Edit{Start: 0, End: 99, New: "y"})
	tests := []struct {
		name string
		in   htmlreport.Input
		w    io.Writer
		// want is the error the writer must pass on; nil accepts any error.
		want error
	}{
		{"source missing", htmlreport.Input{Results: []mutant.Result{inserting}}, &strings.Builder{}, nil},
		{
			"edit past the end of the source",
			htmlreport.Input{Results: []mutant.Result{overrunning}, Sources: map[string][]byte{"x.go": []byte("package x\n")}},
			&strings.Builder{}, nil,
		},
		{"writer fails", htmlInput(t), fullWriter{}, errFull},
	}
	for _, w := range writers {
		for _, tt := range tests {
			t.Run(w.name+"/"+tt.name, func(t *testing.T) {
				err := w.write(tt.w, tt.in)
				if err == nil || tt.want != nil && !errors.Is(err, tt.want) {
					t.Errorf("%s = %v, want an error (%v)", w.name, err, tt.want)
				}
			})
		}
	}
}

// assertReferencesResolve fails unless every element id of out is set and unique and every in-page link and
// aria-labelledby names one of them.
func assertReferencesResolve(t *testing.T, out string) {
	t.Helper()
	ids := map[string]bool{}
	for _, m := range idPattern.FindAllStringSubmatch(out, -1) {
		if m[1] == "" || ids[m[1]] {
			t.Errorf("id %q is empty or repeated", m[1])
		}
		ids[m[1]] = true
	}
	for _, m := range referencePattern.FindAllStringSubmatch(out, -1) {
		if !ids[m[1]] {
			t.Errorf("%s points at no element", m[0])
		}
	}
}

// assertOrder fails unless each of order first appears in out after the one before it.
func assertOrder(t *testing.T, out string, order []string) {
	t.Helper()
	last := -1
	for _, s := range order {
		i := strings.Index(out, s)
		if i <= last {
			t.Fatalf("%q first appears at %d, want after %d (order %q)", s, i, last, order)
		}
		last = i
	}
}

// detailsOf returns the <details> element that names id, or "" if there is none.
func detailsOf(out, id string) string {
	for _, chunk := range strings.Split(out, "<details")[1:] {
		entry, _, _ := strings.Cut(chunk, "</details>")
		if strings.Contains(entry, ">"+id+"<") {
			return entry
		}
	}
	return ""
}

// anchorOf returns the element id of the <details> element that names id.
func anchorOf(out, id string) string {
	m := idPattern.FindStringSubmatch(detailsOf(out, id))
	if m == nil {
		return ""
	}
	return m[1]
}

// rowOf returns the source table row whose id is anchor, or "" if there is none.
func rowOf(out, anchor string) string {
	_, row, found := strings.Cut(out, `<tr id="`+anchor+`"`)
	if !found {
		return ""
	}
	row, _, _ = strings.Cut(row, "</tr>")
	return row
}
