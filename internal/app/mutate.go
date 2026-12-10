package app

import (
	"context"
	"fmt"

	"github.com/marshallku/go-mutants/internal/config"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/mutator"
	"github.com/marshallku/go-mutants/internal/patch"
	"github.com/marshallku/go-mutants/internal/report"
	"github.com/marshallku/go-mutants/internal/runner"
	"github.com/marshallku/go-mutants/internal/source"
)

// executeMutants runs the diff and all subcommands. A rejected patch makes the exit code ExitUnmeasurable once
// every accepted mutant has been run and reported.
func executeMutants(ctx context.Context, inv invocation, opts options) (int, error) {
	p, err := prepare(inv, opts)
	if err != nil {
		return 0, err
	}
	run := report.Run{
		Sources:        p.sel.sources,
		Discarded:      p.sel.discarded,
		FilterDisabled: p.sel.disabled,
		OutputIsGap:    p.cfg.Output == config.OutputGap,
	}
	if run.Results, err = verdicts(ctx, inv, p.opts, p.sel); err != nil {
		return 0, err
	}
	if err := writeReports(inv, p.opts, run); err != nil {
		return 0, err
	}
	if p.rejected {
		return report.ExitUnmeasurable, nil
	}
	return report.ExitCode(run), nil
}

// plan is everything decided before a test runs.
type plan struct {
	opts options
	cfg  config.Config
	sel  selection
	// rejected reports that the patch file had a line that is not a mutant.
	rejected bool
}

func prepare(inv invocation, opts options) (plan, error) {
	module, err := source.Load(inv.dir, opts.patterns)
	if err != nil {
		return plan{}, err
	}
	cfg, err := config.Load(module.Root)
	if err != nil {
		return plan{}, err
	}
	if opts, err = opts.withConfig(cfg); err != nil {
		return plan{}, err
	}
	kinds, err := mutator.Select(opts.mutators)
	if err != nil {
		return plan{}, err
	}
	targets, err := newScope(module.Root, opts, inv.stderr)
	if err != nil {
		return plan{}, err
	}
	patches, rejected, err := loadPatches(inv, opts.patch, patch.Rules{
		Module:   module,
		Excluded: cfg.Excludes,
		Targets:  targets.covers,
	})
	if err != nil {
		return plan{}, err
	}
	sel, err := selectMutants(module, criteria{kinds: kinds, targets: targets, cfg: cfg}, patches)
	if err != nil {
		return plan{}, err
	}
	for _, id := range cfg.Stale(sel.generated) {
		fmt.Fprintf(inv.stderr, "go-mutants: warning: %s skips %s, which is no longer generated\n", config.FileName, id)
	}
	return plan{opts: opts, cfg: cfg, sel: sel, rejected: rejected}, nil
}

// loadPatches reads the patch file, when there is one, and reports every rejected line on stderr.
func loadPatches(inv invocation, file string, rules patch.Rules) ([]mutant.Mutant, bool, error) {
	if file == "" {
		return nil, false, nil
	}
	patches, rejections, err := readPatches(inv, file, rules)
	if err != nil {
		return nil, false, err
	}
	writeRejections(inv, file, rejections)
	return patches, len(rejections) > 0, nil
}

// verdicts returns the results of the selected mutants: PENDING for a list, otherwise the verdict of a run,
// followed by the suppressed ones.
func verdicts(ctx context.Context, inv invocation, opts options, sel selection) ([]mutant.Result, error) {
	if opts.list {
		results := make([]mutant.Result, 0, len(sel.mutants)+len(sel.skipped))
		for _, m := range sel.mutants {
			results = append(results, mutant.Result{Mutant: m, Status: mutant.StatusPending})
		}
		return append(results, sel.skipped...), nil
	}
	cfg := runner.Config{Root: sel.root, Workers: opts.workers, Timeout: opts.timeout}
	if p := newProgress(inv.stderr, opts, len(sel.mutants)); p != nil {
		cfg.Done = p.step
		defer p.clear()
	}
	results, err := runMutants(ctx, cfg, sel.mutants)
	if err != nil {
		return nil, err
	}
	return append(results, sel.skipped...), nil
}
