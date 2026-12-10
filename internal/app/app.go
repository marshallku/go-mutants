// Package app wires the go-mutants subcommands: target lines, mutant generation, the compile pre-filter, the
// baseline, the mutant runs and the report.
package app

import (
	"cmp"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"slices"
	"strings"
	"syscall"

	"github.com/marshallku/go-mutants/internal/gitdiff"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/mutator"
	"github.com/marshallku/go-mutants/internal/report"
	"github.com/marshallku/go-mutants/internal/runner"
	"github.com/marshallku/go-mutants/internal/source"
	"github.com/marshallku/go-mutants/internal/viable"
)

// Run executes the command line args on the Go module containing the current directory and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	dir, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(stderr, "go-mutants: %v\n", err)
		return report.ExitUnmeasurable
	}
	return run(ctx, invocation{dir: dir, args: args, stdout: stdout, stderr: stderr})
}

type invocation struct {
	// dir stands for the current directory: it picks the module and anchors the package patterns.
	dir    string
	args   []string
	stdout io.Writer
	stderr io.Writer
}

func run(ctx context.Context, inv invocation) int {
	opts, err := parseArgs(inv.args, inv.stderr)
	if errors.Is(err, flag.ErrHelp) {
		return report.ExitClean
	}
	if err != nil {
		return report.ExitUnmeasurable
	}
	code, err := execute(ctx, inv, opts)
	if err != nil {
		fmt.Fprintf(inv.stderr, "go-mutants: %v\n", err)
		return report.ExitUnmeasurable
	}
	return code
}

func execute(ctx context.Context, inv invocation, opts options) (int, error) {
	kinds, err := mutator.Select(opts.mutators)
	if err != nil {
		return 0, err
	}
	module, err := source.Load(inv.dir, opts.patterns)
	if err != nil {
		return 0, err
	}
	targets, err := newScope(module.Root, opts, inv.stderr)
	if err != nil {
		return 0, err
	}
	sel, err := selectMutants(module, kinds, targets)
	if err != nil {
		return 0, err
	}
	if len(sel.mutants) == 0 {
		info := inv.stdout
		if opts.json {
			info = inv.stderr
		}
		fmt.Fprintf(info, "go-mutants: nothing to mutate (%d candidates discarded by the pre-filter)\n", sel.discarded)
		return report.ExitClean, nil
	}

	baseline, err := runner.RunBaseline(ctx, module.Root, packagesOf(sel.mutants))
	if err != nil {
		return 0, err
	}
	results := runner.Run(ctx, runner.Config{
		Root:     module.Root,
		Workers:  opts.workers,
		Timeout:  opts.timeout,
		Baseline: baseline,
	}, sel.mutants)
	if err := ctx.Err(); err != nil {
		return 0, fmt.Errorf("interrupted: %w", err)
	}

	run := report.Run{Results: results, Sources: sel.sources, Discarded: sel.discarded, FilterDisabled: sel.disabled}
	if err := write(inv, opts, run); err != nil {
		return 0, err
	}
	return report.ExitCode(results), nil
}

func write(inv invocation, opts options, run report.Run) error {
	if !opts.json {
		return report.WriteText(inv.stdout, run)
	}
	for _, r := range run.Results {
		if r.Status == mutant.StatusError {
			fmt.Fprintf(inv.stderr, "go-mutants: %s: %s\n", r.Mutant.ID, r.Detail)
		}
	}
	return report.WriteJSON(inv.stdout, run)
}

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

type selection struct {
	mutants []mutant.Mutant
	// sources holds the original content of the files the mutants edit, by absolute path.
	sources   map[string][]byte
	discarded int
	disabled  []string
}

func selectMutants(module *source.Module, kinds map[mutant.Kind]bool, targets scope) (selection, error) {
	sel := selection{sources: map[string][]byte{}}
	for _, pkg := range module.Packages {
		var candidates []mutant.Mutant
		for _, file := range pkg.Files {
			if !targets.coversFile(file.Rel) {
				continue
			}
			for _, m := range mutator.Generate(file) {
				if kinds[m.Kind] && targets.covers(m.File, m.Line) {
					candidates = append(candidates, m)
				}
			}
			sel.sources[file.Abs] = file.Src
		}
		if err := sel.addViable(pkg, candidates); err != nil {
			return selection{}, err
		}
	}
	return sel, nil
}

func (sel *selection) addViable(pkg *source.Package, candidates []mutant.Mutant) error {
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
		sel.mutants = append(sel.mutants, checked)
	}
	return nil
}

func packagesOf(mutants []mutant.Mutant) []string {
	var pkgs []string
	for _, m := range mutants {
		if !slices.Contains(pkgs, m.Pkg) {
			pkgs = append(pkgs, m.Pkg)
		}
	}
	return pkgs
}
