package app

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/report"
)

// treeChangeLines returns the lines listed under the warning about a changed work tree, or nil without the warning.
func treeChangeLines(stderr string) []string {
	const header = "go-mutants: warning: the working tree changed during the run " +
		"(a mutant can make a test write to its package directory):"
	lines := strings.Split(stderr, "\n")
	at := slices.Index(lines, header)
	if at < 0 {
		return nil
	}
	listed := []string{}
	for _, line := range lines[at+1:] {
		entry, ok := strings.CutPrefix(line, "  ")
		if !ok {
			break
		}
		listed = append(listed, entry)
	}
	return listed
}

func TestWorkTreeChanges(t *testing.T) {
	var (
		// Under this mutant alone TestPlace writes out.txt and removes old.txt in the package directory.
		writing = []string{"all", "--filter", "COND_NEGATE"}
		clean   = []string{"all", "--filter", "RETURN_ZERO:1$"}
	)
	tests := []struct {
		name string
		repo bool
		// before makes changes to the committed fixture before the run.
		before func(t *testing.T, dir string)
		args   []string
		want   []string
	}{
		{name: "a mutant's test writes next to the sources", repo: true, args: writing, want: []string{"?? out.txt"}},
		{name: "tests that write elsewhere", repo: true, args: clean},
		{
			name: "changes made before the run that it leaves alone",
			repo: true,
			before: func(t *testing.T, dir string) {
				addFiles(t, dir, map[string]string{"notes.txt": "mine\n"})
				rewrite(t, filepath.Join(dir, "go.mod"), "go 1.24", "go 1.24\n\n// mine")
			},
			args: writing,
			want: []string{"?? out.txt"},
		},
		{
			name: "a file the mutant's test removes",
			repo: true,
			before: func(t *testing.T, dir string) {
				addFiles(t, dir, map[string]string{"old.txt": "mine\n"})
			},
			args: writing,
			want: []string{"?? old.txt (gone)", "?? out.txt"},
		},
		{name: "a report file in the work tree", repo: true, args: append(slices.Clone(clean), "--report-json", "out.json")},
		{name: "outside a git repository", args: writing},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "scribe", dir)
			if tt.repo {
				git(t, dir, "init", "--quiet")
				git(t, dir, "add", "--all")
				git(t, dir, "commit", "--quiet", "--message", "base")
			}
			if tt.before != nil {
				tt.before(t, dir)
			}
			got := runJSON(t, dir, tt.args...)
			if got.code != report.ExitClean {
				t.Errorf("exit code %d, want %d\nstderr:\n%s", got.code, report.ExitClean, got.stderr)
			}
			if listed := treeChangeLines(got.stderr); !slices.Equal(listed, tt.want) || (listed == nil) != (tt.want == nil) {
				t.Errorf("work tree changes %#v, want %#v (nil: no warning)\nstderr:\n%s", listed, tt.want, got.stderr)
			}
		})
	}
}
