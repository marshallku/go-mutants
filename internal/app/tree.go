package app

import (
	"fmt"
	"io"
	"maps"
	"slices"

	"github.com/marshallku/go-mutants/internal/gitdiff"
)

const (
	treeChangedWarning = "go-mutants: warning: the working tree changed during the run " +
		"(a mutant can make a test write to its package directory):"
	// maxTreeChanges bounds the entries listed under treeChangedWarning; a test that writes in a loop can make
	// thousands.
	maxTreeChanges = 20
)

// treeWatch holds the git status of the module's work tree before any test ran, because a test runs in its
// package directory and a mutant can make it write there.
type treeWatch struct {
	root   string
	before map[string]string
}

// watchTree returns the watch of the work tree that the tests of p run in, or nil when p runs no test, root is
// not in a git work tree or git fails: the check never stops a run.
func (p plan) watchTree() *treeWatch {
	if p.opts.list || len(p.sel.mutants) == 0 {
		return nil
	}
	before, err := gitdiff.Status(p.sel.root)
	if err != nil {
		return nil
	}
	return &treeWatch{root: p.sel.root, before: before}
}

// report writes to w the entries of the git status that differ from the status before the run, if any. It
// writes nothing on a nil watch or when git fails.
func (tw *treeWatch) report(w io.Writer) {
	if tw == nil {
		return
	}
	after, err := gitdiff.Status(tw.root)
	if err != nil {
		return
	}
	changes := treeChanges(tw.before, after)
	if len(changes) == 0 {
		return
	}
	fmt.Fprintln(w, treeChangedWarning)
	for _, change := range changes[:min(len(changes), maxTreeChanges)] {
		fmt.Fprintf(w, "  %s\n", change)
	}
	if len(changes) > maxTreeChanges {
		fmt.Fprintf(w, "  … and %d more\n", len(changes)-maxTreeChanges)
	}
}

// treeChanges returns, sorted by path, every entry of after that is not in before as "XY path", and every path
// of before that after no longer lists as "XY path (gone)" with its status before.
func treeChanges(before, after map[string]string) []string {
	paths := maps.Clone(before)
	maps.Copy(paths, after)
	var changes []string
	for _, path := range slices.Sorted(maps.Keys(paths)) {
		was, listed := before[path]
		is, still := after[path]
		switch {
		case !still:
			changes = append(changes, fmt.Sprintf("%s %s (gone)", was, path))
		case !listed || is != was:
			changes = append(changes, fmt.Sprintf("%s %s", is, path))
		}
	}
	return changes
}
