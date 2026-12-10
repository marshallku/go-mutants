package app

import (
	"cmp"
	"fmt"
	"io"
	"strings"

	"github.com/marshallku/go-mutants/internal/config"
	"github.com/marshallku/go-mutants/internal/gitdiff"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/mutator"
	"github.com/marshallku/go-mutants/internal/source"
	"github.com/marshallku/go-mutants/internal/viable"
)

// scope holds the target lines by module-relative path; all means every line of every file.
type scope struct {
	all   bool
	lines map[string]map[int]bool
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
	for path, set := range diff.Lines {
		if rel, ok := strings.CutPrefix(path, diff.Prefix); ok {
			lines[rel] = set
		}
	}
	for _, path := range diff.Dirty {
		rel, ok := strings.CutPrefix(path, diff.Prefix)
		if !ok {
			continue
		}
		delete(lines, rel)
		fmt.Fprintf(stderr, "go-mutants: warning: skipping %s: its unstaged changes shift the staged line numbers\n", rel)
	}
	return scope{lines: lines}, nil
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
}

func (c criteria) admits(m mutant.Mutant) bool {
	if m.Hint == mutant.HintOutput && c.cfg.Output == config.OutputSkip {
		return false
	}
	return c.kinds[m.Kind] && c.targets.covers(m.File, m.Line)
}

type selection struct {
	root    string
	mutants []mutant.Mutant
	// skipped holds the results of the viable mutants the configuration suppresses; they are not run.
	skipped []mutant.Result
	// sources holds the original content of every loaded target file by absolute path.
	sources map[string][]byte
	// cover shares sources and knows the own edits of every rule-based candidate.
	cover     probe
	discarded int
	disabled  []string
	// generated maps every mutated file, by module-relative path, to the IDs of all its rule-based mutants before
	// any criteria apply.
	generated map[string][]string
}

// selectMutants generates the rule-based mutants that meet c, adds patches, which carry their own validation,
// and passes both through the pre-filter of their package.
func selectMutants(module *source.Module, c criteria, patches []mutant.Mutant) (selection, error) {
	sel := selection{root: module.Root, sources: map[string][]byte{}, generated: map[string][]string{}}
	sel.cover = probe{module: module.Path, sources: sel.sources, changes: map[string][]mutant.Edit{}}
	for _, pkg := range module.Packages {
		candidates := sel.generate(pkg, c)
		for _, p := range patches {
			if p.Pkg == pkg.ImportPath {
				candidates = append(candidates, p)
			}
		}
		if err := sel.addViable(pkg, candidates, c.cfg); err != nil {
			return selection{}, err
		}
	}
	return sel, nil
}

func (sel *selection) generate(pkg *source.Package, c criteria) []mutant.Mutant {
	var candidates []mutant.Mutant
	for _, file := range pkg.Files {
		sel.sources[file.Abs] = file.Src
		if c.cfg.Excludes(file.Rel) || !c.targets.coversFile(file.Rel) {
			continue
		}
		sel.generated[file.Rel] = nil
		for _, m := range mutator.Generate(file) {
			sel.generated[file.Rel] = append(sel.generated[file.Rel], m.ID)
			if c.admits(m) {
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
