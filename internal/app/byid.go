package app

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"

	"github.com/marshallku/go-mutants/internal/config"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/mutator"
	"github.com/marshallku/go-mutants/internal/patch"
	"github.com/marshallku/go-mutants/internal/report"
	"github.com/marshallku/go-mutants/internal/source"
	"github.com/marshallku/go-mutants/internal/viable"
)

// named is a mutant ID given on the command line.
type named struct {
	text string
	id   mutant.ID
}

// lookUp finds the mutants of the run and show subcommands, in the order of their IDs and each once. Without a
// state file, it loads the packages of the IDs' files and generates the mutants again. An explicit ID wins over
// every suppression: skip, output = "skip" and exclude. An ID that names no mutant that compiles is an error.
func lookUp(inv invocation, opts options) (plan, error) {
	ids, err := parseIDs(opts.ids)
	if err != nil {
		return plan{}, err
	}
	root, err := source.ModuleRoot(inv.dir)
	if err != nil {
		return plan{}, err
	}
	module, err := inv.golang().Load(directoriesOf(root, ids))
	if err != nil {
		return plan{}, err
	}
	cfg, err := config.Load(root)
	if err != nil {
		return plan{}, err
	}
	if opts, err = opts.withConfig(cfg); err != nil {
		return plan{}, err
	}
	sel := newSelection(module)
	search := lookup{inv: inv, opts: opts, module: module, filters: map[*source.Package]*viable.Filter{}}
	for _, id := range ids {
		if err := search.add(&sel, id); err != nil {
			return plan{}, err
		}
	}
	found := plan{opts: opts, cfg: cfg, sel: sel}
	if opts.command == cmdShow {
		return found, nil
	}
	found.dependents, err = opts.dependentsOf(inv, root, sel.mutants)
	return found, err
}

func parseIDs(texts []string) ([]named, error) {
	var ids []named
	for _, text := range texts {
		id, ok := mutant.ParseID(text)
		if !ok {
			return nil, fmt.Errorf("malformed mutant ID %q, want <file>:<func>:<kind>:<ordinal>", text)
		}
		if !slices.ContainsFunc(ids, func(n named) bool { return n.text == text }) {
			ids = append(ids, named{text: text, id: id})
		}
	}
	return ids, nil
}

// directoriesOf returns the directory of every ID's file below root, each once.
func directoriesOf(root string, ids []named) []string {
	var dirs []string
	for _, n := range ids {
		dir := filepath.Join(root, filepath.FromSlash(path.Dir(n.id.File)))
		if !slices.Contains(dirs, dir) {
			dirs = append(dirs, dir)
		}
	}
	return dirs
}

// show prints the diff of every selected mutant.
func show(inv invocation, sel selection) (int, error) {
	for _, m := range sel.mutants {
		diff, err := mutant.Diff(sel.sources[m.Abs], m.Edits)
		if err != nil {
			return 0, err
		}
		fmt.Fprintf(inv.stdout, "--- a/%s\n+++ b/%s\n%s", m.File, m.File, diff)
	}
	return report.ExitClean, nil
}

func targetFile(module *source.Module, rel string) *source.File {
	for _, pkg := range module.Packages {
		for _, file := range pkg.Files {
			if file.Rel == rel {
				return file
			}
		}
	}
	return nil
}

type lookup struct {
	inv    invocation
	opts   options
	module *source.Module
	// filters holds the pre-filter of every package a mutant was looked up in.
	filters map[*source.Package]*viable.Filter
}

// add puts the mutant that n names into sel, after the pre-filter.
func (l lookup) add(sel *selection, n named) error {
	file := targetFile(l.module, n.id.File)
	if file == nil {
		return fmt.Errorf("no mutant %s: %s is not a mutation target", n.text, n.id.File)
	}
	m, err := l.candidate(file, n)
	if err != nil {
		return err
	}
	filter, seen := l.filters[file.Pkg]
	if !seen {
		filter = viable.New(file.Pkg)
		l.filters[file.Pkg] = filter
		if filter.Disabled() {
			sel.disabled = append(sel.disabled, file.Pkg.ImportPath)
		}
	}
	checked, ok, err := filter.Check(m)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("mutant %s does not compile: the pre-filter discards it", n.text)
	}
	sel.track(file)
	if m.Kind != mutant.KindPatch {
		sel.cover.changes[m.ID] = m.Edits
	}
	sel.mutants = append(sel.mutants, checked)
	return nil
}

// candidate returns the mutant of file that n names, before the pre-filter. When no patch has a patch ID, the
// rejected lines of the patch file that name file are reported on stderr.
func (l lookup) candidate(file *source.File, n named) (mutant.Mutant, error) {
	hasID := func(m mutant.Mutant) bool { return m.ID == n.text }
	if n.id.Kind != mutant.KindPatch {
		generated := mutator.Generate(file)
		if i := slices.IndexFunc(generated, hasID); i >= 0 {
			return generated[i], nil
		}
		return mutant.Mutant{}, fmt.Errorf("no mutant %s: %s generates no such ID", n.text, file.Rel)
	}
	if l.opts.patch == "" {
		return mutant.Mutant{}, fmt.Errorf("%s is a patch mutant: pass the --patch file that holds it", n.text)
	}
	patches, rejections, err := readPatches(l.inv, l.opts.patch, patch.Rules{Module: l.module})
	if err != nil {
		return mutant.Mutant{}, err
	}
	if i := slices.IndexFunc(patches, hasID); i >= 0 {
		return patches[i], nil
	}
	writeRejections(l.inv, l.opts.patch, slices.DeleteFunc(rejections, func(r patch.Rejection) bool {
		return r.File != file.Rel
	}))
	return mutant.Mutant{}, fmt.Errorf("no accepted patch in %s has the ID %s", l.opts.patch, n.text)
}
