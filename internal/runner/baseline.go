package runner

import (
	"bytes"
	"context"
	"errors"
	"fmt"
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
	// TempDir is where the go command keeps its work directories; the caller removes it. "" is the system's.
	TempDir string
	// Env is what the go test gets on top of the tool's own environment; the go list that finds the packages
	// with tests runs in the tool's own.
	Env Environment
	// Packages holds import paths of packages in the module.
	Packages []string
	// CoverProfile, when set, is the file that receives the cover profile of the packages that have tests.
	// Nothing is written when no package has tests.
	CoverProfile string
	// CoverPackages holds the import paths whose coverage every test binary measures. Empty measures each
	// package by its own tests only.
	CoverPackages []string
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
func RunBaseline(ctx context.Context, s Suite) (_ map[string]Baseline, err error) {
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
	work, err := newWorkDir(s.TempDir)
	if err != nil {
		return nil, fmt.Errorf("baseline: %w", err)
	}
	defer func() {
		err = errors.Join(err, work.remove())
	}()
	out := goTest(ctx, invocation{
		root:     s.Root,
		work:     work,
		env:      s.Env,
		args:     append(s.coverArgs(), tested...),
		packages: tested,
		deadline: baselineDeadline,
	})
	if out.err != nil {
		return nil, fmt.Errorf("baseline: %w", out.err)
	}
	if out.expired {
		return nil, fmt.Errorf("baseline: go test did not finish within %s", baselineDeadline)
	}
	var failures []error
	var unbuilt []string
	for _, pkg := range tested {
		run := out.packages[pkg]
		switch {
		case run.end == nil:
			failures = append(failures, fmt.Errorf("%s: go test reported no result: %s", pkg, out.stderr))
		case run.end.FailedBuild != "":
			unbuilt = append(unbuilt, pkg)
		case run.end.Action == actionFail:
			failures = append(failures, fmt.Errorf("%s fails without any mutant:\n%s", pkg, run.output.String()))
		default:
			baselines[pkg] = Baseline{HasTests: run.end.Action == actionPass, Elapsed: elapsed(*run.end)}
		}
	}
	if len(unbuilt) > 0 {
		failures = append(failures,
			fmt.Errorf("the tests of %s do not build:\n%s", strings.Join(unbuilt, ", "), out.buildOutput))
	}
	if len(failures) > 0 {
		return nil, fmt.Errorf("baseline: %w", errors.Join(failures...))
	}
	if out.exitCode != 0 {
		return nil, fmt.Errorf("baseline: go test exited with status %d: %s", out.exitCode, out.stderr)
	}
	return baselines, nil
}

func (s Suite) coverArgs() []string {
	if s.CoverProfile == "" {
		return nil
	}
	args := []string{"-coverprofile", s.CoverProfile}
	if len(s.CoverPackages) > 0 {
		args = append(args, "-coverpkg", strings.Join(s.CoverPackages, ","))
	}
	return args
}

// packagesWithTests returns the packages of the suite that have test files. With a cover profile go test reports
// a package without them as passed, so its events cannot tell the two apart.
func packagesWithTests(ctx context.Context, s Suite) ([]string, error) {
	cmd := goCommand(ctx, s.Root, s.TempDir, append([]string{"list", "-f", testedFormat}, s.Packages...)...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %w: %s", err, bytes.TrimSpace(stderr.Bytes()))
	}
	return strings.Fields(string(out)), nil
}
