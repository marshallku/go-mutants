package app

import (
	"context"
	"errors"
	"fmt"

	"github.com/marshallku/go-mutants/internal/config"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/mutator"
	"github.com/marshallku/go-mutants/internal/patch"
	"github.com/marshallku/go-mutants/internal/report"
	"github.com/marshallku/go-mutants/internal/source"
)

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

// execute judges the selected mutants and reports them. A rejected patch makes the exit code ExitUnmeasurable
// once every accepted mutant has been run and reported, and so does an interrupt, after which the mutants
// without a verdict are reported as PENDING. When tests ran in a git work tree, stderr lists the entries of its git
// status that changed meanwhile; that never changes the exit code.
func (p plan) execute(ctx context.Context, inv invocation) (int, error) {
	run := report.Run{
		Sources:        p.sel.sources,
		Discarded:      p.sel.discarded,
		FilterDisabled: p.sel.disabled,
		OutputIsGap:    p.cfg.Output == config.OutputGap,
	}
	tree := p.watchTree()
	results, err := verdicts(ctx, inv, p)
	// The report files come after: they may lie in the work tree and are no change a test made.
	tree.report(inv.stderr)
	if err != nil {
		return 0, err
	}
	run.Results = results
	if p.sel.filteredOut() {
		fmt.Fprintf(inv.stderr, "go-mutants: no mutant ID matches --filter %q\n", p.opts.filter)
	}
	if err := writeReports(inv, p.opts, run); err != nil {
		return 0, err
	}
	unjudged := 0
	for _, r := range run.Results {
		if r.Status == mutant.StatusPending {
			unjudged++
		}
	}
	switch {
	case p.opts.list && p.rejected:
		return report.ExitUnmeasurable, nil
	case p.opts.list:
		return report.ExitClean, nil
	case unjudged > 0:
		fmt.Fprintf(inv.stderr, "go-mutants: interrupted with %d of %d mutants not judged\n", unjudged, len(p.sel.mutants))
		return report.ExitUnmeasurable, nil
	case p.rejected:
		return report.ExitUnmeasurable, nil
	}
	return report.ExitCode(run), nil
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
	sel, err := selectMutants(module, criteria{kinds: kinds, targets: targets, cfg: cfg, filter: opts.filter}, patches)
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
func verdicts(ctx context.Context, inv invocation, p plan) (_ []mutant.Result, err error) {
	opts, sel := p.opts, p.sel
	if opts.list {
		return append(pending(sel.mutants), sel.skipped...), nil
	}
	if len(sel.mutants) == 0 {
		return sel.skipped, nil
	}
	t := trial{cfg: opts.runnerConfig(inv, sel.root), mutants: sel.mutants, cover: opts.coverage(sel.cover)}
	t.cfg.Dependents = p.dependents
	if t.cfg.Env, t.cache, err = opts.environment(ctx, inv, sel.root); err != nil {
		if ctx.Err() != nil {
			return append(pending(sel.mutants), sel.skipped...), nil
		}
		return nil, err
	}
	defer func() {
		err = errors.Join(err, t.cache.close())
	}()
	if shown := newProgress(inv.stderr, opts, len(sel.mutants)); shown != nil {
		t.cfg.Done = shown.step
		defer shown.finish()
	}
	results, err := runMutants(ctx, t)
	if err != nil {
		return nil, err
	}
	return append(results, sel.skipped...), nil
}
