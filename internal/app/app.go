// Package app wires the go-mutants subcommands: target lines, mutant generation, the compile pre-filter, the
// baseline, the mutant runs and the report.
package app

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"slices"
	"syscall"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/report"
	"github.com/marshallku/go-mutants/internal/runner"
	"github.com/marshallku/go-mutants/internal/source"
)

// Run executes the command line args on the Go module containing the current directory and returns the exit code.
// It also answers the hidden subcommand through which a mutant run starts its test binary under a memory limit.
func Run(args []string, stdout, stderr io.Writer) int {
	if len(args) > 0 && args[0] == runner.LimitCommand {
		return runner.ExecLimited(args[1:], stderr)
	}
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
	// dir stands for the current directory: it picks the module and anchors the package patterns and file paths.
	dir    string
	args   []string
	stdout io.Writer
	stderr io.Writer
	// temp is the directory that takes every temporary file of the invocation and of the go commands it starts.
	temp string
}

func (inv invocation) path(name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(inv.dir, name)
}

func (inv invocation) golang() source.Go {
	return source.Go{Dir: inv.dir, TempDir: inv.temp}
}

func run(ctx context.Context, inv invocation) int {
	opts, err := parseArgs(inv.args, inv.stderr)
	if errors.Is(err, flag.ErrHelp) {
		return report.ExitClean
	}
	if err != nil {
		return report.ExitUnmeasurable
	}
	code, err := runIn(ctx, inv, opts)
	if err != nil {
		fmt.Fprintf(inv.stderr, "go-mutants: %v\n", err)
		return report.ExitUnmeasurable
	}
	return code
}

// runIn executes the parsed command line with a temporary directory of its own, which is gone when it returns.
func runIn(ctx context.Context, inv invocation, opts options) (_ int, err error) {
	if inv.temp, err = os.MkdirTemp("", runDirPattern); err != nil {
		return 0, err
	}
	defer func() {
		err = errors.Join(err, os.RemoveAll(inv.temp))
	}()
	p, err := newPlan(inv, opts)
	if err != nil {
		return 0, err
	}
	if p.opts.command == cmdShow {
		return show(inv, p.sel)
	}
	return p.execute(ctx, inv)
}

// newPlan selects the mutants of the diff and all subcommands, and looks up the ones run and show name.
func newPlan(inv invocation, opts options) (plan, error) {
	if opts.mutates() {
		return prepare(inv, opts)
	}
	return lookUp(inv, opts)
}

// runMutants runs the baseline of the packages that judge the mutants, their own and cfg.Dependents, and then the
// mutants with cfg, whose Baseline it fills. With a probe the baseline also measures coverage, and cfg skips the
// mutants the probe finds unexecuted. Every mutant that has no verdict when ctx is cancelled is PENDING, all of
// them when that happens during the baseline.
func runMutants(
	ctx context.Context, cfg runner.Config, mutants []mutant.Mutant, cover *probe,
) (_ []mutant.Result, err error) {
	if len(mutants) == 0 {
		return nil, nil
	}
	suite := runner.Suite{Root: cfg.Root, TempDir: cfg.TempDir, Packages: judgesOf(mutants, cfg.Dependents)}
	if cover != nil {
		suite.CoverProfile = filepath.Join(cfg.TempDir, coverProfileName)
		// A dependent's tests count as executing the mutated code only when they measure the mutated packages.
		if len(cfg.Dependents) > 0 {
			suite.CoverPackages = packagesOf(mutants)
		}
	}
	if cfg.Baseline, err = runner.RunBaseline(ctx, suite); err != nil {
		if ctx.Err() != nil {
			return pending(mutants), nil
		}
		return nil, err
	}
	if cover != nil && anyTested(cfg.Baseline) {
		if cfg.Unexecuted, err = cover.unexecuted(suite.CoverProfile); err != nil {
			return nil, err
		}
	}
	return runner.Run(ctx, cfg, mutants), nil
}

func pending(mutants []mutant.Mutant) []mutant.Result {
	results := make([]mutant.Result, len(mutants))
	for i, m := range mutants {
		results[i] = mutant.Result{Mutant: m, Status: mutant.StatusPending}
	}
	return results
}

// anyTested reports whether the baseline ran a test, without which it writes no cover profile.
func anyTested(baseline map[string]runner.Baseline) bool {
	for _, b := range baseline {
		if b.HasTests {
			return true
		}
	}
	return false
}

// judgesOf returns the packages whose tests judge the mutants: their own, then the dependents of those.
func judgesOf(mutants []mutant.Mutant, dependents map[string][]string) []string {
	own := packagesOf(mutants)
	judges := slices.Clone(own)
	for _, pkg := range own {
		for _, dependent := range dependents[pkg] {
			if !slices.Contains(judges, dependent) {
				judges = append(judges, dependent)
			}
		}
	}
	return judges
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
