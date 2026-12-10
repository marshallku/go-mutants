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
// Without mutants it runs nothing: go test without a package argument would test the package in the module root.
func runMutants(ctx context.Context, cfg runner.Config, mutants []mutant.Mutant) ([]mutant.Result, error) {
	if len(mutants) == 0 {
		return nil, nil
	}
	baseline, err := runner.RunBaseline(ctx, cfg.Root, packagesOf(mutants))
	if err != nil {
		return nil, err
	}
	cfg.Baseline = baseline
	results := runner.Run(ctx, cfg, mutants)
	if err := ctx.Err(); err != nil {
		return nil, fmt.Errorf("interrupted: %w", err)
	}
	return results, nil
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
