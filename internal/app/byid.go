package app

import (
	"context"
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

// found is a mutant looked up by ID, after the pre-filter.
type found struct {
	mutant    mutant.Mutant
	file      *source.File
	root      string
	cfg       config.Config
	filterOff bool
	cover     probe
}

// executeByID runs the run and show subcommands. Without a state file, it loads the package of the ID's file and
// generates the mutants again. An explicit ID wins over every suppression: skip, output = "skip" and exclude.
func executeByID(ctx context.Context, inv invocation, opts options) (int, error) {
	f, err := findByID(inv, opts)
	if err != nil {
		return 0, err
	}
	if opts, err = opts.withConfig(f.cfg); err != nil {
		return 0, err
	}
	if opts.command == cmdShow {
		return show(inv, f)
	}
	mutants := []mutant.Mutant{f.mutant}
	cfg := opts.runnerConfig(inv, f.root)
	if cfg.Dependents, err = opts.dependentsOf(inv, f.root, mutants); err != nil {
		return 0, err
	}
	results, err := runMutants(ctx, cfg, mutants, opts.coverage(f.cover))
	if err != nil {
		return 0, err
	}
	run := report.Run{
		Results:     results,
		Sources:     map[string][]byte{f.file.Abs: f.file.Src},
		OutputIsGap: f.cfg.Output == config.OutputGap,
	}
	if f.filterOff {
		run.FilterDisabled = []string{f.file.Pkg.ImportPath}
	}
	if err := writeStdout(inv, opts, run); err != nil {
		return 0, err
	}
	return report.ExitCode(run), nil
}

func show(inv invocation, f found) (int, error) {
	diff, err := mutant.Diff(f.file.Src, f.mutant.Edits)
	if err != nil {
		return 0, err
	}
	fmt.Fprintf(inv.stdout, "--- a/%s\n+++ b/%s\n%s", f.mutant.File, f.mutant.File, diff)
	return report.ExitClean, nil
}

func findByID(inv invocation, opts options) (found, error) {
	id, ok := mutant.ParseID(opts.id)
	if !ok {
		return found{}, fmt.Errorf("malformed mutant ID %q, want <file>:<func>:<kind>:<ordinal>", opts.id)
	}
	root, err := source.ModuleRoot(inv.dir)
	if err != nil {
		return found{}, err
	}
	module, err := inv.golang().Load([]string{filepath.Join(root, filepath.FromSlash(path.Dir(id.File)))})
	if err != nil {
		return found{}, err
	}
	cfg, err := config.Load(root)
	if err != nil {
		return found{}, err
	}
	file := targetFile(module, id.File)
	if file == nil {
		return found{}, fmt.Errorf("no mutant %s: %s is not a mutation target", opts.id, id.File)
	}
	m, err := lookup{inv: inv, opts: opts, module: module}.candidate(file, id)
	if err != nil {
		return found{}, err
	}
	filter := viable.New(file.Pkg)
	checked, ok, err := filter.Check(m)
	if err != nil {
		return found{}, err
	}
	if !ok {
		return found{}, fmt.Errorf("mutant %s does not compile: the pre-filter discards it", opts.id)
	}
	cover := probe{module: module.Path, sources: map[string][]byte{file.Abs: file.Src}}
	if m.Kind != mutant.KindPatch {
		cover.changes = map[string][]mutant.Edit{m.ID: m.Edits}
	}
	return found{mutant: checked, file: file, root: root, cfg: cfg, filterOff: filter.Disabled(), cover: cover}, nil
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
}

// candidate returns the mutant of file with the ID opts.id, before the pre-filter. When no patch has a patch
// ID, the rejected lines of the patch file that name file are reported on stderr.
func (l lookup) candidate(file *source.File, id mutant.ID) (mutant.Mutant, error) {
	hasID := func(m mutant.Mutant) bool { return m.ID == l.opts.id }
	if id.Kind != mutant.KindPatch {
		generated := mutator.Generate(file)
		if i := slices.IndexFunc(generated, hasID); i >= 0 {
			return generated[i], nil
		}
		return mutant.Mutant{}, fmt.Errorf("no mutant %s: %s generates no such ID", l.opts.id, file.Rel)
	}
	if l.opts.patch == "" {
		return mutant.Mutant{}, fmt.Errorf("%s is a patch mutant: pass the --patch file that holds it", l.opts.id)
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
	return mutant.Mutant{}, fmt.Errorf("no accepted patch in %s has the ID %s", l.opts.patch, l.opts.id)
}
