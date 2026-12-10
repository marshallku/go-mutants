package htmlreport_test

import (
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

const hostile = `"<script>alert(1)</script>"`

func htmlInput(t *testing.T) htmlreport.Input {
	outputDrop := result("h.go:Log:CALL_DROP:1", "CALL_DROP", "h.go", 4, mutant.StatusLived,
		replace(t, srcH, "\tprintln(\"hi\")\n", 1, ""))
	outputDrop.Mutant.Hint = mutant.HintOutput
	return htmlreport.Input{
		Results: []mutant.Result{
			result("h.go:Hello:STRING:2", "STRING", "h.go", 9, mutant.StatusNotCovered, replace(t, srcH, hostile, 1, `"</pre>"`)),
			outputDrop,
			result("h.go:Hello:STRING:1", "STRING", "h.go", 9, mutant.StatusLived, replace(t, srcH, hostile, 1, `""`)),
			result("h.go:Log:STRING:1", "STRING", "h.go", 4, mutant.StatusKilled, replace(t, srcH, `"hi"`, 1, `""`)),
		},
		Sources: map[string][]byte{"h.go": []byte(srcH)},
	}
}

func TestWriteHTML(t *testing.T) {
	var b strings.Builder
	if err := htmlreport.WriteHTML(&b, htmlInput(t)); err != nil {
		t.Fatalf("WriteHTML: %v", err)
	}
	out := b.String()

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

	t.Run("counts per status", func(t *testing.T) {
		for _, count := range []string{
			"<dt>LIVED</dt><dd>2</dd>", "<dt>NOT_COVERED</dt><dd>1</dd>", "<dt>KILLED</dt><dd>1</dd>",
		} {
			if !strings.Contains(out, count) {
				t.Errorf("output lacks %q", count)
			}
		}
	})

	t.Run("source lines are marked by their most severe status", func(t *testing.T) {
		if n := strings.Count(out, ">LIVED ×2<"); n != 2 {
			t.Errorf("found %d lines marked LIVED with two mutants, want 2 (lines 4 and 9)", n)
		}
	})

	t.Run("gaps come before survivors that only drop output", func(t *testing.T) {
		order := []string{
			">Gaps (2)<", "h.go:Hello:STRING:1", "h.go:Hello:STRING:2",
			">Output not verified (1)<", "h.go:Log:CALL_DROP:1",
			">Files<", "h.go:Log:STRING:1",
		}
		last := -1
		for _, s := range order {
			i := strings.Index(out, s)
			if i <= last {
				t.Fatalf("%q first appears at %d, want after %d (order %q)", s, i, last, order)
			}
			last = i
		}
	})

	t.Run("every mutant is listed with its diff", func(t *testing.T) {
		diffs := map[string][]string{
			"h.go:Log:CALL_DROP:1": {"@@ -4 &#43;3,0 @@\n", "-\tprintln(&#34;hi&#34;)\n"},
			"h.go:Log:STRING:1": {
				"@@ -4 &#43;4 @@\n", "-\tprintln(&#34;hi&#34;)\n", "&#43;\tprintln(&#34;&#34;)\n",
			},
			"h.go:Hello:STRING:1": {
				"@@ -9 &#43;9 @@\n", "-\treturn &#34;&lt;script&gt;alert(1)&lt;/script&gt;&#34;\n",
				"&#43;\treturn &#34;&#34;\n",
			},
			"h.go:Hello:STRING:2": {
				"@@ -9 &#43;9 @@\n", "-\treturn &#34;&lt;script&gt;alert(1)&lt;/script&gt;&#34;\n",
				"&#43;\treturn &#34;&lt;/pre&gt;&#34;\n",
			},
		}
		for id, lines := range diffs {
			entry := detailsOf(out, id)
			if entry == "" {
				t.Errorf("no expandable entry for %s", id)
				continue
			}
			for _, line := range lines {
				if !strings.Contains(entry, line) {
					t.Errorf("entry for %s lacks diff line %q:\n%s", id, line, entry)
				}
			}
		}
	})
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
