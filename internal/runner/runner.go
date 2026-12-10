// Package runner runs package tests through `go test -json`: once as a baseline, then once per mutant with the
// mutated file swapped in by -overlay, so the working tree is never written.
package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const (
	timeoutFactor    = 3
	timeoutAllowance = 5 * time.Second
	// buildAllowance is added to the test timeout to bound the whole go process, whose build -timeout does not cover.
	buildAllowance = 2 * time.Minute

	tempPattern = "go-mutants-"
	overlayName = "overlay.json"
	rootPattern = "."

	detailNoTests    = "the package has no test files"
	detailUnexecuted = "no test of the package executes the mutated code"
)

// outOfMemory matches the fatal errors of a Go runtime that the operating system refused memory.
var outOfMemory = regexp.MustCompile(
	`(?m)^fatal error: .*(out of memory|cannot allocate memory|cannot map pages|failed to reserve page summary memory)`)

// killedBySignal matches go test's report of a test binary that a signal ended before it could print anything.
var killedBySignal = regexp.MustCompile(`(?m)^signal: `)

type Config struct {
	// Root is the module root; go test runs there.
	Root string
	// Workers is the number of mutants tested at once; below 1 counts as 1.
	Workers int
	// Timeout is the -timeout of every test binary. Zero derives it per package from the baseline.
	Timeout time.Duration
	// MemoryLimit caps the address space of every mutant's test binary, in bytes. Zero, or a platform without
	// such a limit, leaves it uncapped.
	MemoryLimit int64
	// Baseline holds the outcome of RunBaseline for every package a mutant belongs to.
	Baseline map[string]Baseline
	// Unexecuted, when set, reports a mutant whose change no baseline test executed; it is not run.
	Unexecuted func(mutant.Mutant) bool
	// Done, when set, is called once after each mutant's verdict; calls never overlap.
	Done func()
}

// Run tests every mutant against the tests of its own package and returns the results in the order of mutants.
// A mutant of a package without tests, or one that cfg.Unexecuted reports, is NOT_COVERED without running
// anything.
func Run(ctx context.Context, cfg Config, mutants []mutant.Mutant) []mutant.Result {
	results := make([]mutant.Result, len(mutants))
	jobs := make(chan int)
	var wg sync.WaitGroup
	var doneMu sync.Mutex
	for range max(cfg.Workers, 1) {
		wg.Go(func() {
			for i := range jobs {
				results[i] = cfg.run(ctx, mutants[i])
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
}

func (c Config) run(ctx context.Context, m mutant.Mutant) mutant.Result {
	base, ok := c.Baseline[m.Pkg]
	if !ok {
		return mutant.Result{Mutant: m, Status: mutant.StatusError, Detail: "no baseline for package " + m.Pkg}
	}
	if !base.HasTests {
		return mutant.Result{Mutant: m, Status: mutant.StatusNotCovered, Detail: detailNoTests}
	}
	if c.Unexecuted != nil && c.Unexecuted(m) {
		return mutant.Result{Mutant: m, Status: mutant.StatusNotCovered, Detail: detailUnexecuted}
	}
	start := time.Now()
	v, err := c.execute(ctx, m, c.timeoutFor(base))
	if err != nil {
		v = verdict{status: mutant.StatusError, detail: err.Error()}
	}
	return mutant.Result{
		Mutant:   m,
		Status:   v.status,
		Tests:    []string{packagePattern(m.File)},
		KilledBy: v.killedBy,
		Elapsed:  time.Since(start),
		Detail:   v.detail,
	}
}

func (c Config) timeoutFor(base Baseline) time.Duration {
	if c.Timeout > 0 {
		return c.Timeout
	}
	return base.Elapsed*timeoutFactor + timeoutAllowance
}

func (c Config) limited() bool {
	return c.MemoryLimit > 0 && limitSupported
}

func (c Config) execute(ctx context.Context, m mutant.Mutant, timeout time.Duration) (v verdict, err error) {
	dir, err := os.MkdirTemp("", tempPattern)
	if err != nil {
		return verdict{}, err
	}
	defer func() {
		err = errors.Join(err, os.RemoveAll(dir))
	}()
	overlay, err := writeOverlay(dir, m)
	if err != nil {
		return verdict{}, err
	}
	// Without -vet=off a mutant that only vet objects to fails the build and reads as NOT_VIABLE.
	args := []string{"-failfast", "-vet=off", "-timeout", timeout.String(), "-overlay", overlay}
	if c.limited() {
		wrapper, err := limitWrapper(c.MemoryLimit)
		if err != nil {
			return verdict{}, err
		}
		args = append(args, "-exec", wrapper)
	}
	out := goTest(ctx, invocation{root: c.Root, args: append(args, m.Pkg), deadline: timeout + buildAllowance})
	return c.classify(out, m.Pkg), nil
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
	data, err := json.Marshal(struct{ Replace map[string]string }{map[string]string{m.Abs: replacement}})
	if err != nil {
		return "", err
	}
	overlay := filepath.Join(dir, overlayName)
	return overlay, os.WriteFile(overlay, data, 0o644)
}

func (c Config) classify(out outcome, pkg string) verdict {
	if out.err != nil {
		return verdict{status: mutant.StatusError, detail: out.err.Error()}
	}
	if out.expired {
		if started(out.events, pkg) {
			return verdict{status: mutant.StatusTimedOut}
		}
		return verdict{status: mutant.StatusError, detail: "the build did not finish before the deadline"}
	}
	end, ok := packageEnd(out.events, pkg)
	if !ok {
		return verdict{status: mutant.StatusError, detail: "go test reported no result: " + out.stderr}
	}
	if end.Action == actionSkip {
		return verdict{status: mutant.StatusError, detail: "go test found no test files in " + pkg}
	}
	if (end.Action == actionPass) != (out.exitCode == 0) {
		return verdict{
			status: mutant.StatusError,
			detail: fmt.Sprintf("go test reported %s but exited with status %d: %s", end.Action, out.exitCode, out.stderr),
		}
	}
	switch {
	case end.Action == actionPass:
		return verdict{status: mutant.StatusLived}
	case end.FailedBuild != "":
		return verdict{status: mutant.StatusNotViable}
	}
	return c.failure(out.events, pkg)
}

// failure classifies a test binary that was built and then failed.
func (c Config) failure(events []event, pkg string) verdict {
	text := output(events, pkg)
	if strings.Contains(text, timeoutPanic) {
		return verdict{status: mutant.StatusTimedOut}
	}
	killed := verdict{status: mutant.StatusKilled, killedBy: failedTests(events, pkg)}
	if !c.limited() {
		return killed
	}
	if reason, ok := limitFailureIn(text); ok {
		return verdict{status: mutant.StatusError, detail: reason}
	}
	starved := outOfMemory.MatchString(text)
	// A binary that cannot even reach its first test under the limit says nothing about the mutant.
	if !ranTest(events, pkg) && (starved || killedBySignal.MatchString(text)) {
		return verdict{status: mutant.StatusError, detail: fmt.Sprintf(
			"the test binary died before any test started: the memory limit of %d bytes is too low for it", c.MemoryLimit)}
	}
	if starved {
		killed.detail = fmt.Sprintf("the test binary ran out of memory under the memory limit of %d bytes", c.MemoryLimit)
	}
	return killed
}

func packagePattern(file string) string {
	dir := path.Dir(file)
	if dir == rootPattern {
		return rootPattern
	}
	return "./" + dir
}
