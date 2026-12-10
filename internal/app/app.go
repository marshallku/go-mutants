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

	"github.com/marshallku/go-mutants/internal/config"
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
	cfg, err := config.Load(module.Root)
	if err != nil {
		return 0, err
	}
	targets, err := newScope(module.Root, opts, inv.stderr)
	if err != nil {
		return 0, err
	}
	sel, err := selectMutants(module, criteria{kinds: kinds, targets: targets, cfg: cfg})
	if err != nil {
		return 0, err
	}
	for _, id := range cfg.Stale(sel.generated) {
		fmt.Fprintf(inv.stderr, "go-mutants: warning: %s skips %s, which is no longer generated\n", config.FileName, id)
	}
	if len(sel.mutants)+len(sel.skipped) == 0 {
		info := inv.stdout
		if opts.json {
			info = inv.stderr
		}
		fmt.Fprintf(info, "go-mutants: nothing to mutate (%d candidates discarded by the pre-filter)\n", sel.discarded)
		return report.ExitClean, nil
	}

	results, err := runMutants(ctx, module.Root, opts, sel.mutants)
	if err != nil {
		return 0, err
	}
	for _, m := range sel.skipped {
		results = append(results, mutant.Result{Mutant: m, Status: mutant.StatusSkipped})
	}
	run := report.Run{
		Results:        results,
		Sources:        sel.sources,
		Discarded:      sel.discarded,
		FilterDisabled: sel.disabled,
		OutputIsGap:    cfg.Output == config.OutputGap,
	}
	if err := write(inv, opts, run); err != nil {
		return 0, err
	}
	return report.ExitCode(run), nil
}

// runMutants runs the baseline of the mutants' packages and then the mutants. Without mutants it runs nothing:
// go test without a package argument would test the package in the module root.
func runMutants(ctx context.Context, root string, opts options, mutants []mutant.Mutant) ([]mutant.Result, error) {
	if len(mutants) == 0 {
		return nil, nil
	}
	baseline, err := runner.RunBaseline(ctx, root, packagesOf(mutants))
	if err != nil {
		return nil, err
	}
	results := runner.Run(ctx, runner.Config{
		Root:     root,
		Workers:  opts.workers,
		Timeout:  opts.timeout,
		Baseline: baseline,
	}, mutants)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("interrupted: %w", err)
	}
	return results, nil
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
	mutants []mutant.Mutant
	// skipped holds the viable mutants the configuration suppresses; they are reported but not run.
	skipped []mutant.Mutant
	// sources holds the original content of the files the mutants edit, by absolute path.
	sources   map[string][]byte
	discarded int
	disabled  []string
	// generated maps every mutated file, by module-relative path, to the IDs of all its mutants before any
	// criteria apply.
	generated map[string][]string
}

func selectMutants(module *source.Module, c criteria) (selection, error) {
	sel := selection{sources: map[string][]byte{}, generated: map[string][]string{}}
	for _, pkg := range module.Packages {
		var candidates []mutant.Mutant
		for _, file := range pkg.Files {
			if !c.targets.coversFile(file.Rel) {
				continue
			}
			sel.generated[file.Rel] = nil
			for _, m := range mutator.Generate(file) {
				sel.generated[file.Rel] = append(sel.generated[file.Rel], m.ID)
				if c.admits(m) {
					candidates = append(candidates, m)
				}
			}
			sel.sources[file.Abs] = file.Src
		}
		if err := sel.addViable(pkg, candidates, c.cfg); err != nil {
			return selection{}, err
		}
	}
	return sel, nil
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
		switch {
		case !ok:
			sel.discarded++
		case cfg.Suppresses(checked.ID):
			sel.skipped = append(sel.skipped, checked)
		default:
			sel.mutants = append(sel.mutants, checked)
		}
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
