package runner

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"
)

// waitDelay bounds how long Wait keeps reading the pipes after the process group was told to stop.
const waitDelay = 5 * time.Second

type invocation struct {
	root string
	// temp is the GOTMPDIR of the go command; "" leaves it at the system's.
	temp string
	args []string
	// packages holds the import paths under test; the events of any other package are dropped.
	packages []string
	// deadline bounds the whole go process, build included.
	deadline time.Duration
	// stopDying stops the process group as soon as a test binary reports that it is dying, see packageRun.dying.
	stopDying bool
}

// outcome is what a finished `go test -json` process left behind. When err is set, nothing else is reliable.
type outcome struct {
	packages map[string]*packageRun
	// buildOutput is the end of what the builds printed.
	buildOutput string
	stderr      string
	exitCode    int
	// expired reports that the deadline stopped the process group.
	expired bool
	err     error
}

// dying reports that a test binary was dying. Under invocation.stopDying the process group was then stopped,
// which leaves the packages still running without a result and the exit code meaningless.
func (o outcome) dying() bool {
	for _, run := range o.packages {
		if run.dying() {
			return true
		}
	}
	return false
}

func goCommand(ctx context.Context, root, temp string, args ...string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, "go", args...)
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOTMPDIR="+temp)
	return cmd
}

func goTest(ctx context.Context, inv invocation) outcome {
	runCtx, cancel := context.WithTimeout(ctx, inv.deadline)
	defer cancel()
	cmd := goCommand(runCtx, inv.root, inv.temp, append([]string{"test", "-json", "-count=1"}, inv.args...)...)
	cmd.WaitDelay = waitDelay
	finished := stopGroupOnCancel(runCtx, cmd)
	events := newStream(inv.packages)
	if inv.stopDying {
		events.stop = cancel
	}
	stdout := lineWriter{handle: events.observe}
	var stderr tail
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	runErr := cmd.Run()
	finished()
	stdout.flush()
	if ctx.Err() != nil {
		return outcome{err: fmt.Errorf("go test: %w", ctx.Err())}
	}
	out := outcome{
		packages:    events.packages,
		buildOutput: events.build.String(),
		stderr:      strings.TrimSpace(stderr.String()),
	}
	if inv.stopDying && out.dying() {
		return out
	}
	if errors.Is(runCtx.Err(), context.DeadlineExceeded) {
		out.expired = true
		return out
	}
	var exitErr *exec.ExitError
	if runErr != nil && !errors.As(runErr, &exitErr) {
		return outcome{err: fmt.Errorf("run go test: %w", runErr)}
	}
	if events.err != nil {
		return outcome{err: events.err}
	}
	out.exitCode = cmd.ProcessState.ExitCode()
	return out
}

func elapsed(e event) time.Duration {
	return time.Duration(e.Elapsed * float64(time.Second))
}
