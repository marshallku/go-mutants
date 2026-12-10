package runner

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// baselineDeadline bounds the whole baseline run, every package and its build included.
const baselineDeadline = 30 * time.Minute

type Baseline struct {
	// HasTests is false for a package without test files.
	HasTests bool
	// Elapsed is how long the package's test binary ran, build excluded.
	Elapsed time.Duration
}

// RunBaseline runs the tests of pkgs, import paths of packages in the module at root, once without any mutant
// and returns the outcome per import path. A failing test, a build failure, a go command that cannot run and a
// run past the deadline are errors; a package without test files is not.
func RunBaseline(ctx context.Context, root string, pkgs []string) (map[string]Baseline, error) {
	out := goTest(ctx, invocation{root: root, args: pkgs, deadline: baselineDeadline})
	if out.err != nil {
		return nil, fmt.Errorf("baseline: %w", out.err)
	}
	if out.expired {
		return nil, fmt.Errorf("baseline: go test did not finish within %s", baselineDeadline)
	}
	baselines := map[string]Baseline{}
	var failures []error
	for _, pkg := range pkgs {
		end, ok := packageEnd(out.events, pkg)
		switch {
		case !ok:
			failures = append(failures, fmt.Errorf("%s: go test reported no result: %s", pkg, out.stderr))
		case end.Action == actionFail:
			failures = append(failures, fmt.Errorf("%s fails without any mutant:\n%s", pkg, output(out.events, pkg)))
		default:
			baselines[pkg] = Baseline{HasTests: end.Action == actionPass, Elapsed: elapsed(end)}
		}
	}
	if len(failures) > 0 {
		return nil, fmt.Errorf("baseline: %w", errors.Join(failures...))
	}
	if out.exitCode != 0 {
		return nil, fmt.Errorf("baseline: go test exited with status %d: %s", out.exitCode, out.stderr)
	}
	return baselines, nil
}
