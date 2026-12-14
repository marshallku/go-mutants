// Package runner runs package tests through `go test -json`: once as a baseline, then once per mutant with the
// mutated file swapped in by -overlay, so the working tree is never written.
package runner

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const (
	timeoutFactor    = 3
	timeoutAllowance = 5 * time.Second
	// buildAllowance is added to the test timeouts to bound the whole go process, whose build -timeout does not cover.
	buildAllowance = 2 * time.Minute

	tempPattern = "go-mutants-"
	overlayName = "overlay.json"
	// testTempName is the directory, below the one of a mutant run, for the temporary files of its go test.
	testTempName = "tmp"
	rootPattern  = "."
	// killerSeparator stands between the package pattern and the test name in KilledBy when several packages ran.
	killerSeparator = ":"

	detailNoTests            = "the package has no test files"
	detailUnexecuted         = "no test of the package executes the mutated code"
	detailNoTestsAnywhere    = "neither the package nor the packages that import it have test files"
	detailUnexecutedAnywhere = "no test of the package or of the packages that import it executes the mutated code"
)

// decisiveness orders what the failed packages of one mutant run say: a failed test anywhere decides before a
// timeout, and a timeout before a run that says nothing about the mutant.
var decisiveness = map[mutant.Status]int{
	mutant.StatusError:    1,
	mutant.StatusTimedOut: 2,
	mutant.StatusKilled:   3,
}

type Config struct {
	// Root is the module root; go test runs there.
	Root string
	// TempDir is where the overlays and the work directories of the go command go; the caller removes it. ""
	// is the system's, where each mutant still removes its own overlay.
	TempDir string
	// Workers is the number of mutants tested at once; below 1 counts as 1.
	Workers int
	// Timeout is the -timeout of every test binary. Zero derives it from the baseline of the packages tested.
	Timeout time.Duration
	// MemoryLimit caps the address space of every mutant's test binary, in bytes. Zero, or a platform without
	// such a limit, leaves it uncapped.
	MemoryLimit int64
	// Dependents maps the import path of a mutated package to the packages of its module whose tests judge its
	// mutants too. Without an entry only the package's own tests do.
	Dependents map[string][]string
	// Baseline holds the outcome of RunBaseline for every package whose tests judge a mutant.
	Baseline map[string]Baseline
	// Unexecuted, when set, reports a mutant whose change no baseline test executed; it is not run.
	Unexecuted func(mutant.Mutant) bool
	// Done, when set, is called once after each mutant's verdict; calls never overlap.
	Done func()
}

// Run tests every mutant against the tests of its own package and of the package's cfg.Dependents, in one go
// test process, and returns the results in the order of mutants. A mutant that none of these packages has tests
// for, or one that cfg.Unexecuted reports, is NOT_COVERED without running anything. A build failure in any
// package makes the mutant NOT_VIABLE, otherwise a failed test in any makes it KILLED. With several packages,
// KilledBy names each test as <package pattern>:<test> and holds the tests of the packages that failed before
// go test, which runs with -failfast, stopped starting the others. Once ctx is cancelled, every mutant without a
// verdict, the ones being tested included, is PENDING.
func Run(ctx context.Context, cfg Config, mutants []mutant.Mutant) []mutant.Result {
	results := make([]mutant.Result, len(mutants))
	jobs := make(chan int)
	var wg sync.WaitGroup
	var doneMu sync.Mutex
	for range max(cfg.Workers, 1) {
		wg.Go(func() {
			for i := range jobs {
				results[i] = cfg.judge(ctx, mutants[i])
				if cfg.Done != nil {
					doneMu.Lock()
					cfg.Done()
					doneMu.Unlock()
				}
			}
		})
	}
	for i := range mutants {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	return results
}

type verdict struct {
	status   mutant.Status
	detail   string
	killedBy []string
	failure  string
}

// testSet is the packages whose tests run against one mutant.
type testSet struct {
	// packages holds the import paths, the mutant's own package first if it has tests.
	packages []string
	// patterns holds the same packages relative to the module root.
	patterns []string
	// timeout is the -timeout of each test binary.
	timeout time.Duration
}

// judge runs m unless ctx is cancelled, and drops the verdict of a run that the cancellation cut short.
func (c Config) judge(ctx context.Context, m mutant.Mutant) mutant.Result {
	if ctx.Err() == nil {
		if result := c.run(ctx, m); ctx.Err() == nil {
			return result
		}
	}
	return mutant.Result{Mutant: m, Status: mutant.StatusPending}
}

func (c Config) run(ctx context.Context, m mutant.Mutant) mutant.Result {
	judges := append([]string{m.Pkg}, c.Dependents[m.Pkg]...)
	var tested []string
	var slowest time.Duration
	for _, pkg := range judges {
		base := c.Baseline[pkg]
		if base.HasTests {
			tested = append(tested, pkg)
			slowest = max(slowest, base.Elapsed)
		}
	}
	noTests, unexecuted := detailNoTests, detailUnexecuted
	if len(judges) > 1 {
		noTests, unexecuted = detailNoTestsAnywhere, detailUnexecutedAnywhere
	}
	if len(tested) == 0 {
		return mutant.Result{Mutant: m, Status: mutant.StatusNotCovered, Detail: noTests}
	}
	if c.Unexecuted != nil && c.Unexecuted(m) {
		return mutant.Result{Mutant: m, Status: mutant.StatusNotCovered, Detail: unexecuted}
	}
	set := testSet{packages: tested, patterns: patternsOf(m, tested), timeout: c.timeoutFor(slowest)}
	start := time.Now()
	v, err := c.execute(ctx, m, set)
	if err != nil {
		v = verdict{status: mutant.StatusError, detail: err.Error()}
	}
	return mutant.Result{
		Mutant:   m,
		Status:   v.status,
		Tests:    set.patterns,
		KilledBy: v.killedBy,
		Failure:  v.failure,
		Elapsed:  time.Since(start),
		Detail:   v.detail,
	}
}

// timeoutFor derives the timeout of every test binary of a set from the baseline of its slowest one.
func (c Config) timeoutFor(slowest time.Duration) time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return slowest*timeoutFactor + timeoutAllowance
}

func (c Config) limited() bool {
	return c.MemoryLimit > 0 && limitSupported
}

func (c Config) execute(ctx context.Context, m mutant.Mutant, set testSet) (v verdict, err error) {
	dir, err := os.MkdirTemp(c.TempDir, tempPattern)
	if err != nil {
		return verdict{}, err
	}
	defer func() {
		err = errors.Join(err, removeAll(dir))
	}()
	overlay, err := writeOverlay(dir, m)
	if err != nil {
		return verdict{}, err
	}
	testTemp := filepath.Join(dir, testTempName)
	if err := os.Mkdir(testTemp, ownerOnly); err != nil {
		return verdict{}, err
	}
	// Without -vet=off a mutant that only vet objects to fails the build and reads as NOT_VIABLE.
	args := []string{"-failfast", "-vet=off", "-timeout", set.timeout.String(), "-overlay", overlay}
	if c.limited() {
		wrapper, err := limitWrapper(c.MemoryLimit)
		if err != nil {
			return verdict{}, err
		}
		args = append(args, "-exec", wrapper)
	}
	out := goTest(ctx, invocation{
		root:     c.Root,
		temp:     testTemp,
		args:     append(args, set.packages...),
		packages: set.packages,
		// The test binaries may run one after another.
		deadline: set.timeout*time.Duration(len(set.packages)) + buildAllowance,
		timeout:  set.timeout,
	})
	return c.classify(out, set), nil
}

// overlayFile is the JSON document that go test -overlay reads.
type overlayFile struct {
	Replace map[string]string
}

func writeOverlay(dir string, m mutant.Mutant) (string, error) {
	src, err := os.ReadFile(m.Abs)
	if err != nil {
		return "", err
	}
	mutated, err := mutant.Apply(src, m.Edits)
	if err != nil {
		return "", fmt.Errorf("mutant %s: %w", m.ID, err)
	}
	replacement := filepath.Join(dir, filepath.Base(m.Abs))
	if err := os.WriteFile(replacement, mutated, 0o644); err != nil {
		return "", err
	}
	overlay, err := os.Create(filepath.Join(dir, overlayName))
	if err != nil {
		return "", err
	}
	err = json.NewEncoder(overlay).Encode(overlayFile{Replace: map[string]string{m.Abs: replacement}})
	return overlay.Name(), errors.Join(err, overlay.Close())
}

func (c Config) classify(out outcome, set testSet) verdict {
	if out.err != nil {
		return verdict{status: mutant.StatusError, detail: out.err.Error()}
	}
	if out.expired {
		if slices.ContainsFunc(set.packages, func(pkg string) bool { return out.packages[pkg].started }) {
			return verdict{status: mutant.StatusTimedOut}
		}
		return verdict{status: mutant.StatusError, detail: "the build did not finish before the deadline"}
	}
	stopped := out.timedOut()
	passed := 0
	var failed []int
	var silent []string
	for i, pkg := range set.packages {
		run := out.packages[pkg]
		switch {
		case run.end != nil && run.end.Action == actionPass:
			passed++
		case run.timedOut:
			failed = append(failed, i)
		case run.end == nil:
			silent = append(silent, pkg)
		case run.end.Action == actionSkip:
			return verdict{status: mutant.StatusError, detail: "go test found no test files in " + pkg}
		case run.end.FailedBuild != "":
			return verdict{status: mutant.StatusNotViable}
		default:
			failed = append(failed, i)
		}
	}
	// A package stays without a result when -failfast no longer started it after another one failed, or when
	// the stop at another one's timeout cut it short.
	if len(failed) == 0 && len(silent) > 0 {
		return verdict{status: mutant.StatusError, detail: "go test reported no result for " + silent[0] + ": " + out.stderr}
	}
	lived := passed == len(set.packages)
	if !stopped && lived != (out.exitCode == 0) {
		return verdict{
			status: mutant.StatusError,
			detail: fmt.Sprintf("go test exited with status %d, which the results it reported contradict: %s", out.exitCode, out.stderr),
		}
	}
	if lived {
		return verdict{status: mutant.StatusLived}
	}
	return c.caught(out, set, failed)
}

// caught merges what the failed packages of set, given by index, say about the mutant.
func (c Config) caught(out outcome, set testSet, failed []int) verdict {
	var merged verdict
	for _, i := range failed {
		v := c.failure(out.packages[set.packages[i]])
		if len(set.packages) > 1 {
			for k, test := range v.killedBy {
				v.killedBy[k] = set.patterns[i] + killerSeparator + test
			}
		}
		switch {
		case decisiveness[v.status] > decisiveness[merged.status]:
			merged = v
		case v.status == mutant.StatusKilled && merged.status == mutant.StatusKilled:
			merged.killedBy = append(merged.killedBy, v.killedBy...)
			merged.detail = cmp.Or(merged.detail, v.detail)
			merged.failure = cmp.Or(merged.failure, v.failure)
		}
	}
	slices.Sort(merged.killedBy)
	return merged
}

// failure classifies a test binary that was built and then failed.
func (c Config) failure(run *packageRun) verdict {
	if run.timedOut {
		return verdict{status: mutant.StatusTimedOut}
	}
	killed := verdict{
		status:   mutant.StatusKilled,
		killedBy: slices.Sorted(slices.Values(run.failed)),
		failure:  run.failureOutput(),
	}
	if !c.limited() {
		return killed
	}
	died := run.death
	switch {
	case run.ranTest && died.starved:
		killed.detail = fmt.Sprintf("the test binary ran out of memory under the memory limit of %d bytes", c.MemoryLimit)
	case run.ranTest:
	case died.limitFailure != "":
		return verdict{status: mutant.StatusError, detail: died.limitFailure}
	// A binary that cannot even reach its first test under the limit says nothing about the mutant.
	case died.starved || died.signalled:
		return verdict{status: mutant.StatusError, detail: fmt.Sprintf(
			"the test binary died before any test started: the memory limit of %d bytes is too low for it", c.MemoryLimit)}
	}
	return killed
}

// patternsOf returns pkgs, packages of m's module, as patterns relative to the module root.
func patternsOf(m mutant.Mutant, pkgs []string) []string {
	module := m.Pkg
	if dir := path.Dir(m.File); dir != rootPattern {
		module = strings.TrimSuffix(m.Pkg, "/"+dir)
	}
	patterns := make([]string, len(pkgs))
	for i, pkg := range pkgs {
		patterns[i] = rootPattern + strings.TrimPrefix(pkg, module)
	}
	return patterns
}
