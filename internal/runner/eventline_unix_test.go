//go:build unix

package runner_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/runner"
)

// TestRunOversizedEventLine feeds Run a single event line that go test itself never prints, because it splits
// the output of a test into pieces of a few KiB: a script stands in for the go command.
func TestRunOversizedEventLine(t *testing.T) {
	const (
		// escaped is one character of output as a six-byte JSON escape.
		escaped   = `\u0078`
		escapeLen = 6
	)
	tests := []struct {
		name string
		// lead precedes the filler in the output text and shifts where the line is cut.
		lead   string
		filler string
		count  int
	}{
		{name: "32 MiB of plain text", filler: "x", count: 32 << 20},
	}
	// Whatever the length at which the line is cut, five of these six cut an escape sequence in two.
	for shift := range escapeLen {
		tests = append(tests, struct {
			name   string
			lead   string
			filler string
			count  int
		}{
			name:   fmt.Sprintf("escapes shifted by %d", shift),
			lead:   strings.Repeat("x", shift),
			filler: escaped,
			count:  1 << 20 / escapeLen,
		})
	}
	root := calcModule(t)
	m := sourceFile{root, "calc/calc.go", calcPkg, calcSrc}.replacing(t, "a + b", "a - b")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A reader that drops the line sees TestAdd fail; one that keeps its start sees the timeout first.
			script := "#!/bin/sh\n" +
				`printf '%s\n' '{"Action":"start","Package":"` + calcPkg + `"}'` + "\n" +
				`printf '%s\n' '{"Action":"run","Package":"` + calcPkg + `","Test":"TestAdd"}'` + "\n" +
				`printf '%s' '{"Action":"output","Package":"` + calcPkg + `","Test":"TestAdd","Output":"` +
				tt.lead + `panic: test timed out after 1s\n'` + "\n" +
				fmt.Sprintf("yes '%s' | head -n %d | tr -d '\\n'\n", tt.filler, tt.count) +
				`printf '%s\n' '"}'` + "\n" +
				`printf '%s\n' '{"Action":"fail","Package":"` + calcPkg + `","Test":"TestAdd"}'` + "\n" +
				`printf '%s\n' '{"Action":"fail","Package":"` + calcPkg + `","Elapsed":0.1}'` + "\n" +
				"exit 1\n"
			bin := t.TempDir()
			if err := os.WriteFile(filepath.Join(bin, "go"), []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

			var got mutant.Result
			grown := memoryGrowth(func() {
				got = runner.Run(t.Context(), runner.Config{
					Root:     root,
					TempDir:  t.TempDir(),
					Timeout:  mutantTimeout,
					Baseline: map[string]runner.Baseline{calcPkg: {HasTests: true}},
				}, []mutant.Mutant{m})[0]
			})

			if got.Status != mutant.StatusTimedOut {
				t.Errorf("status %s (%s), want TIMED_OUT from the start of the oversized line", got.Status, got.Detail)
			}
			if grown > maxMemoryGrowth {
				t.Errorf("memory grew by %d bytes while reading the line, want at most %d", grown, maxMemoryGrowth)
			}
		})
	}
}
