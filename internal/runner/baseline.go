package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// baselineDeadline bounds the whole baseline run, every package and its build included.
const baselineDeadline = 30 * time.Minute

// testedFormat makes go list print the import path of a package that has test files and an empty line otherwise.
const testedFormat = "{{if or .TestGoFiles .XTestGoFiles}}{{.ImportPath}}{{end}}"

type Suite struct {
	// Root is the module root; go test runs there.
	Root string
	// Packages holds import paths of packages in the module.
	Packages []string
	// CoverProfile, when set, is the file that receives the cover profile of the packages that have tests, each
	// measured by its own tests. Nothing is written when no package has tests.
	CoverProfile string
}

type Baseline struct {
	// HasTests is false for a package without test files.
	HasTests bool
	// Elapsed is how long the package's test binary ran, build excluded.
	Elapsed time.Duration
}

// RunBaseline runs the tests of the suite once without any mutant and returns the outcome per import path. A
// failing test, a build failure, a go command that cannot run and a run past the deadline are errors; a package
// without test files is not, and no test runs for it.
func RunBaseline(ctx context.Context, s Suite) (map[string]Baseline, error) {
	tested, err := packagesWithTests(ctx, s)
	if err != nil {
		return nil, fmt.Errorf("baseline: %w", err)
	}
	baselines := map[string]Baseline{}
	for _, pkg := range s.Packages {
		if !slices.Contains(tested, pkg) {
			baselines[pkg] = Baseline{}
		}
	}
	// go test without a package argument would test the package in the module root.
	if len(tested) == 0 {
		return baselines, nil
	}
	args := tested
	if s.CoverProfile != "" {
		args = append([]string{"-coverprofile", s.CoverProfile}, tested...)
	}
	out := goTest(ctx, invocation{root: s.Root, args: args, deadline: baselineDeadline})
	if out.err != nil {
		return nil, fmt.Errorf("baseline: %w", out.err)
	}
	if out.expired {
		return nil, fmt.Errorf("baseline: go test did not finish within %s", baselineDeadline)
	}
	var failures []error
	for _, pkg := range tested {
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

// packagesWithTests returns the packages of the suite that have test files. With a cover profile go test reports
// a package without them as passed, so its events cannot tell the two apart.
func packagesWithTests(ctx context.Context, s Suite) ([]string, error) {
	cmd := exec.CommandContext(ctx, "go", append([]string{"list", "-f", testedFormat}, s.Packages...)...)
	cmd.Dir = s.Root
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	return strings.Fields(string(out)), nil
}
