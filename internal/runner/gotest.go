package runner

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"slices"
	"strings"
	"time"
)

// waitDelay bounds how long Wait keeps reading the pipes after the process group was killed.
const waitDelay = 5 * time.Second

const (
	actionStart = "start"
	actionRun   = "run"
	actionPass  = "pass"
	actionFail  = "fail"
	actionSkip  = "skip"

	timeoutPanic = "panic: test timed out after "
)

// event is one line of `go test -json` output. Build output lines carry ImportPath instead of Package, and for
// the test variant of a package that is "pkg [pkg.test]".
type event struct {
	Action      string
	Package     string
	ImportPath  string
	Test        string
	Output      string
	Elapsed     float64
	FailedBuild string
}

func (e event) about(pkg string) bool {
	return e.Package == pkg || e.ImportPath == pkg || strings.HasPrefix(e.ImportPath, pkg+" [")
}

type invocation struct {
	root string
	args []string
	// deadline bounds the whole go process, build included.
	deadline time.Duration
}

// outcome is what a finished `go test -json` process left behind. When err is set, nothing else is reliable.
type outcome struct {
	events   []event
	stderr   string
	exitCode int
	// expired reports that the deadline killed the process group.
	expired bool
	err     error
}

func goTest(ctx context.Context, inv invocation) outcome {
	runCtx, cancel := context.WithTimeout(ctx, inv.deadline)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "go", append([]string{"test", "-json", "-count=1"}, inv.args...)...)
	cmd.Dir = inv.root
	cmd.WaitDelay = waitDelay
	killGroupOnCancel(cmd)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	if ctx.Err() != nil {
		return outcome{err: fmt.Errorf("go test: %w", ctx.Err())}
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		events, _ := parseEvents(stdout.Bytes())
		return outcome{events: events, expired: true}
	}
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		return outcome{err: fmt.Errorf("run go test: %w", runErr)}
	}
	events, err := parseEvents(stdout.Bytes())
	if err != nil {
		return outcome{err: err}
	}
	return outcome{events: events, stderr: strings.TrimSpace(stderr.String()), exitCode: cmd.ProcessState.ExitCode()}
}

// parseEvents decodes the JSON lines of stdout. A process killed midway may leave a torn last line, so on error
// the events decoded so far are still returned.
func parseEvents(stdout []byte) ([]event, error) {
	var events []event
	scanner := bufio.NewScanner(bytes.NewReader(stdout))
	scanner.Buffer(nil, len(stdout)+1)
	for scanner.Scan() {
		var e event
		if err := json.Unmarshal(scanner.Bytes(), &e); err != nil {
			return events, fmt.Errorf("go test -json printed a line that is not an event: %q", scanner.Text())
		}
		events = append(events, e)
	}
	return events, scanner.Err()
}

// packageEnd returns the event that ends the package's run: its pass, fail or skip without a test name.
func packageEnd(events []event, pkg string) (event, bool) {
	for _, e := range events {
		if e.Package != pkg || e.Test != "" {
			continue
		}
		if e.Action == actionPass || e.Action == actionFail || e.Action == actionSkip {
			return e, true
		}
	}
	return event{}, false
}

func started(events []event, pkg string) bool {
	return slices.ContainsFunc(events, func(e event) bool {
		return e.Package == pkg && e.Action == actionStart
	})
}

func ranTest(events []event, pkg string) bool {
	return slices.ContainsFunc(events, func(e event) bool {
		return e.Package == pkg && e.Action == actionRun
	})
}

// failedTests returns the sorted names of the package's tests that failed, subtests included. The order of the
// events themselves changes from run to run when tests are parallel.
func failedTests(events []event, pkg string) []string {
	var names []string
	for _, e := range events {
		if e.Package == pkg && e.Action == actionFail && e.Test != "" {
			names = append(names, e.Test)
		}
	}
	slices.Sort(names)
	return names
}

func output(events []event, pkg string) string {
	var out strings.Builder
	for _, e := range events {
		if e.about(pkg) {
			out.WriteString(e.Output)
		}
	}
	return out.String()
}

func elapsed(e event) time.Duration {
	return time.Duration(e.Elapsed * float64(time.Second))
}
