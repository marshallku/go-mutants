package app

import (
	"context"
	"fmt"

	"github.com/marshallku/go-mutants/internal/config"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/mutator"
	"github.com/marshallku/go-mutants/internal/patch"
	"github.com/marshallku/go-mutants/internal/report"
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
	if run.Results, err = verdicts(ctx, inv, p); err != nil {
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
	// dependents holds, by mutated package, the packages whose tests judge its mutants too; nil unless asked for.
	dependents map[string][]string
	// rejected reports that the patch file had a line that is not a mutant.
	rejected bool
}

func prepare(inv invocation, opts options) (plan, error) {
	root, err := source.ModuleRoot(inv.dir)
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
	kinds, err := mutator.Select(opts.mutators)
	if err != nil {
		return plan{}, err
	}
	targets, err := newScope(root, opts, inv.stderr)
	if err != nil {
		return plan{}, err
	}
	module, err := targets.load(inv, root, opts.patterns)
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
	dependents, err := opts.dependentsOf(inv, root, sel.mutants)
	if err != nil {
		return plan{}, err
	}
	targets.warnUnstagedTests(inv.stderr, module.Path, judgesOf(sel.mutants, dependents))
	return plan{opts: opts, cfg: cfg, sel: sel, dependents: dependents, rejected: rejected}, nil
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
func verdicts(ctx context.Context, inv invocation, p plan) ([]mutant.Result, error) {
	opts, sel := p.opts, p.sel
	if opts.list {
		results := make([]mutant.Result, 0, len(sel.mutants)+len(sel.skipped))
		for _, m := range sel.mutants {
			results = append(results, mutant.Result{Mutant: m, Status: mutant.StatusPending})
		}
		return append(results, sel.skipped...), nil
	}
	cfg := opts.runnerConfig(inv, sel.root)
	cfg.Dependents = p.dependents
	if bar := newProgress(inv.stderr, opts, len(sel.mutants)); bar != nil {
		cfg.Done = bar.step
		defer bar.clear()
	}
	results, err := runMutants(ctx, cfg, sel.mutants, opts.coverage(sel.cover))
	if err != nil {
		return nil, err
	}
	return append(results, sel.skipped...), nil
}
