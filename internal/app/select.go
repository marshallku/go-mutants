package app

import (
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/marshallku/go-mutants/internal/config"
	"github.com/marshallku/go-mutants/internal/gitdiff"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/mutator"
	"github.com/marshallku/go-mutants/internal/source"
	"github.com/marshallku/go-mutants/internal/viable"
)

const testFileSuffix = "_test.go"

// errAllDirty reports a staged diff whose target files were all skipped.
var errAllDirty = errors.New("every staged file of the selected packages has unstaged changes, so nothing was " +
	"measured: stage those changes or stash them first")

// scope holds the target lines by module-relative path; all means every line of every file.
type scope struct {
	all   bool
	lines map[string]map[int]bool
	// skipped holds the staged files left out of lines because the working tree changed them again.
	skipped map[string]bool
	// unstagedTests holds the test files whose working tree content a staged diff does not see.
	unstagedTests []string
}

func (s scope) coversFile(file string) bool {
	return s.all || len(s.lines[file]) > 0
}

func (s scope) covers(file string, line int) bool {
	return s.all || s.lines[file][line]
}

func newScope(root string, opts options, stderr io.Writer) (scope, error) {
	if opts.command == cmdAll {
		return scope{all: true}, nil
	}
	diff, err := loadDiff(root, opts)
	if err != nil {
		return scope{}, err
	}
	lines := map[string]map[int]bool{}
	for name, set := range diff.Lines {
		if rel, ok := strings.CutPrefix(name, diff.Prefix); ok {
			lines[rel] = set
		}
	}
	targets := scope{lines: lines, skipped: map[string]bool{}}
	for _, name := range diff.Dirty {
		rel, ok := strings.CutPrefix(name, diff.Prefix)
		if !ok {
			continue
		}
		delete(lines, rel)
		targets.skipped[rel] = true
		fmt.Fprintf(stderr, "go-mutants: warning: skipping %s: its unstaged changes shift the staged line numbers\n", rel)
	}
	for _, name := range diff.Unstaged {
		if rel, ok := strings.CutPrefix(name, diff.Prefix); ok && strings.HasSuffix(rel, testFileSuffix) {
			targets.unstagedTests = append(targets.unstagedTests, rel)
		}
	}
	return targets, nil
}

// load loads the packages the targets can lie in: for all, every package of the patterns; for a diff, only the
// ones among them that hold a changed file, so that a package the change does not touch need not even compile.
// A changed file that belongs to no package, as one under testdata or one the build constraints exclude, is
// left alone. A staged diff that skipped every changed file of these packages is errAllDirty, and a skipped file
// counts for the package it is staged in even when the working tree no longer has the file or its directory.
func (s scope) load(inv invocation, root string, patterns []string) (*source.Module, error) {
	if s.all {
		return inv.golang().Load(patterns)
	}
	removed, err := s.removed(root)
	if err != nil {
		return nil, err
	}
	listed, err := inv.golang().List(patterns, removed)
	if err != nil {
		return nil, err
	}
	targeted, skipped := absolute(root, s.lines), absolute(root, s.skipped)
	var changed []string
	dirty := false
	for _, pkg := range listed {
		if holdsAny(pkg, targeted) {
			changed = append(changed, pkg.ImportPath)
		}
		dirty = dirty || holdsAny(pkg, skipped)
	}
	switch {
	case len(changed) > 0:
		return inv.golang().Load(changed)
	case dirty:
		return nil, errAllDirty
	}
	return &source.Module{Root: root}, nil
}

// removed returns the staged content, by absolute path, of the skipped files the working tree no longer has.
func (s scope) removed(root string) (map[string][]byte, error) {
	removed := map[string][]byte{}
	for rel := range s.skipped {
		abs := filepath.Join(root, filepath.FromSlash(rel))
		if _, err := os.Lstat(abs); !errors.Is(err, fs.ErrNotExist) {
			continue
		}
		content, err := gitdiff.Indexed(root, rel)
		if err != nil {
			return nil, err
		}
		removed[abs] = content
	}
	return removed, nil
}

func holdsAny(pkg source.Listed, files map[string]bool) bool {
	return slices.ContainsFunc(pkg.GoFiles, func(file string) bool { return files[file] })
}

func absolute[V any](root string, files map[string]V) map[string]bool {
	paths := map[string]bool{}
	for rel := range files {
		paths[filepath.Join(root, filepath.FromSlash(rel))] = true
	}
	return paths
}

// warnUnstagedTests names on stderr the unstaged test files of the packages whose tests judge the mutants, given
// by import path: a mutant of the staged code is run against the tests of the working tree.
func (s scope) warnUnstagedTests(stderr io.Writer, modulePath string, judges []string) {
	dirs := map[string]bool{}
	for _, pkg := range judges {
		dirs[path.Join(".", strings.TrimPrefix(pkg, modulePath))] = true
	}
	for _, file := range s.unstagedTests {
		if dirs[path.Dir(file)] {
			fmt.Fprintf(stderr, "go-mutants: warning: %s is not staged as it is in the working tree, "+
				"and the tests run from the working tree\n", file)
		}
	}
}

func loadDiff(root string, opts options) (*gitdiff.Diff, error) {
	if opts.staged {
		return gitdiff.Staged(root)
	}
	return gitdiff.Base(root, cmp.Or(opts.base, defaultBase))
}

// criteria narrow the generated mutants of a file down to the ones this run reports.
type criteria struct {
	kinds   map[mutant.Kind]bool
	targets scope
	cfg     config.Config
	// filter, when set, keeps only the mutants whose ID it matches.
	filter *regexp.Regexp
}

func (c criteria) admits(m mutant.Mutant) bool {
	if m.Hint == mutant.HintOutput && c.cfg.Output == config.OutputSkip {
		return false
	}
	return c.kinds[m.Kind] && c.targets.covers(m.File, m.Line)
}

func (c criteria) names(id string) bool {
	return c.filter == nil || c.filter.MatchString(id)
}

type selection struct {
	root    string
	mutants []mutant.Mutant
	// skipped holds the results of the viable mutants the configuration suppresses; they are not run.
	skipped []mutant.Result
	// sources holds the original content of every loaded target file by absolute path.
	sources map[string][]byte
	// cover is fed the same files as sources, plus each rule-based candidate's own edits.
	cover     probe
	discarded int
	unmatched int
	disabled  []string
	// generated maps every mutated file, by module-relative path, to the IDs of all its rule-based mutants before
	// any criteria apply.
	generated map[string][]string
}

// selectMutants generates the rule-based mutants that meet c, adds patches, which carry their own validation,
// and passes both through the pre-filter of their package.
func selectMutants(module *source.Module, c criteria, patches []mutant.Mutant) (selection, error) {
	sel := newSelection(module)
	for _, pkg := range module.Packages {
		candidates := sel.generate(pkg, c)
		for _, p := range patches {
			if p.Pkg == pkg.ImportPath && sel.named(p, c) {
				candidates = append(candidates, p)
			}
		}
		if err := sel.addViable(pkg, candidates, c.cfg); err != nil {
			return selection{}, err
		}
	}
	return sel, nil
}

// named reports whether the filter of c matches the ID of m, and counts m as unmatched when it does not.
func (sel *selection) named(m mutant.Mutant, c criteria) bool {
	if c.names(m.ID) {
		return true
	}
	sel.unmatched++
	return false
}

// filteredOut reports whether the filter left out every candidate there was, and there was at least one.
func (sel selection) filteredOut() bool {
	return sel.unmatched > 0 && sel.discarded == 0 && len(sel.mutants) == 0 && len(sel.skipped) == 0
}

func newSelection(module *source.Module) selection {
	return selection{
		root:      module.Root,
		sources:   map[string][]byte{},
		cover:     probe{module: module.Path, files: map[string]*source.File{}, changes: map[string][]mutant.Edit{}},
		generated: map[string][]string{},
	}
}

// track makes file known to the reports and to the coverage probe.
func (sel *selection) track(file *source.File) {
	sel.sources[file.Abs] = file.Src
	sel.cover.files[file.Abs] = file
}

func (sel *selection) generate(pkg *source.Package, c criteria) []mutant.Mutant {
	var candidates []mutant.Mutant
	for _, file := range pkg.Files {
		sel.track(file)
		if c.cfg.Excludes(file.Rel) || !c.targets.coversFile(file.Rel) {
			continue
		}
		sel.generated[file.Rel] = nil
		for _, m := range mutator.Generate(file) {
			sel.generated[file.Rel] = append(sel.generated[file.Rel], m.ID)
			if c.admits(m) && sel.named(m, c) {
				candidates = append(candidates, m)
				sel.cover.changes[m.ID] = m.Edits
			}
		}
	}
	return candidates
}

func (sel *selection) addViable(pkg *source.Package, candidates []mutant.Mutant, cfg config.Config) error {
	if len(candidates) == 0 {
		return nil
	}
	filter := viable.New(pkg)
	if filter.Disabled() {
		sel.disabled = append(sel.disabled, pkg.ImportPath)
	}
	for _, m := range candidates {
		checked, ok, err := filter.Check(m)
		if err != nil {
			return err
		}
		if !ok {
			sel.discarded++
			continue
		}
		if why, suppressed := cfg.Suppression(checked.ID); suppressed {
			sel.skipped = append(sel.skipped, mutant.Result{Mutant: checked, Status: mutant.StatusSkipped, Detail: why})
			continue
		}
		sel.mutants = append(sel.mutants, checked)
	}
	return nil
}
