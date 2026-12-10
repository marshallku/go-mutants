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
}

func (inv invocation) path(name string) string {
	if filepath.IsAbs(name) {
		return name
	}
	return filepath.Join(inv.dir, name)
}

func run(ctx context.Context, inv invocation) int {
	opts, err := parseArgs(inv.args, inv.stderr)
	if errors.Is(err, flag.ErrHelp) {
		return report.ExitClean
	}
	if err != nil {
		return report.ExitUnmeasurable
	}
	execute := executeByID
	if opts.mutates() {
		execute = executeMutants
	}
	code, err := execute(ctx, inv, opts)
	if err != nil {
		fmt.Fprintf(inv.stderr, "go-mutants: %v\n", err)
		return report.ExitUnmeasurable
	}
	return code
}

// runMutants runs the baseline of the mutants' packages and then the mutants with cfg, whose Baseline it fills.
// With a probe the baseline also measures coverage, and cfg skips the mutants the probe finds unexecuted.
func runMutants(
	ctx context.Context, cfg runner.Config, mutants []mutant.Mutant, cover *probe,
) (_ []mutant.Result, err error) {
	if len(mutants) == 0 {
		return nil, nil
	}
	suite := runner.Suite{Root: cfg.Root, Packages: packagesOf(mutants)}
	if cover != nil {
		dir, err := os.MkdirTemp("", coverDirPattern)
		if err != nil {
			return nil, err
		}
		defer func() {
			err = errors.Join(err, os.RemoveAll(dir))
		}()
		suite.CoverProfile = filepath.Join(dir, coverProfileName)
	}
	if cfg.Baseline, err = runner.RunBaseline(ctx, suite); err != nil {
		return nil, err
	}
	if cover != nil && anyTested(cfg.Baseline) {
		if cfg.Unexecuted, err = cover.unexecuted(suite.CoverProfile); err != nil {
			return nil, err
		}
	}
	results := runner.Run(ctx, cfg, mutants)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("interrupted: %w", err)
	}
	return results, nil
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

func packagesOf(mutants []mutant.Mutant) []string {
	var pkgs []string
	for _, m := range mutants {
		if !slices.Contains(pkgs, m.Pkg) {
			pkgs = append(pkgs, m.Pkg)
		}
	}
	return pkgs
}
