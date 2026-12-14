package runner

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// waitDelay bounds how long Wait keeps reading the pipes after the process group was told to stop.
const waitDelay = 5 * time.Second

// ownerOnly lets the owner list, enter and change a directory.
const ownerOnly = 0o700

type invocation struct {
	root string
	// work holds the temporary directory and the home of the go command and of the test binaries it runs.
	work workDir
	env  Environment
	args []string
	// packages holds the import paths under test; the events of any other package are dropped.
	packages []string
	// deadline bounds the whole go process, build included.
	deadline time.Duration
	// timeout is the -timeout of the test binaries. When set, the process group is stopped as soon as one of
	// them reports that it ran into it.
	timeout time.Duration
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

// timedOut reports that a test binary ran into its timeout. The process group was then stopped, which leaves
// the packages still running without a result and the exit code meaningless.
func (o outcome) timedOut() bool {
	for _, run := range o.packages {
		if run.timedOut {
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

// tempEnv names dir as the temporary directory in the way every platform's os.TempDir reads it. The GOTMPDIR
// that the go command gets as well is where a test binary puts the directories of t.TempDir.
func tempEnv(dir string) []string {
	return []string{"TMPDIR=" + dir, "TMP=" + dir, "TEMP=" + dir}
}

func goTest(ctx context.Context, inv invocation) outcome {
	runCtx, cancel := context.WithTimeout(ctx, inv.deadline)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "go", append([]string{"test", "-json", "-count=1"}, inv.args...)...)
	cmd.Dir = inv.root
	cmd.Env = inv.env.environ(inv.work.temp(), inv.work.home())
	cmd.WaitDelay = waitDelay
	finished := stopGroupOnCancel(runCtx, cmd)
	events := newStream(inv.packages, inv.timeout, cancel)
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
	if out.timedOut() {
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

// workDir is the directory of one go test: its temporary directory and its home lie next to each other below it.
type workDir string

const (
	testTempName = "tmp"
	homeName     = "home"
)

// newWorkDir creates a work directory below parent, "" for the system's, with an empty temporary directory and
// an empty home in it.
func newWorkDir(parent string) (_ workDir, err error) {
	dir, err := os.MkdirTemp(parent, tempPattern)
	if err != nil {
		return "", err
	}
	w := workDir(dir)
	for _, sub := range []string{w.temp(), w.home()} {
		if err := os.Mkdir(sub, ownerOnly); err != nil {
			return "", errors.Join(err, w.remove())
		}
	}
	return w, nil
}

func (w workDir) temp() string {
	return filepath.Join(string(w), testTempName)
}

func (w workDir) home() string {
	return filepath.Join(string(w), homeName)
}

func (w workDir) remove() error {
	return removeAll(string(w))
}

func elapsed(e event) time.Duration {
	return time.Duration(e.Elapsed * float64(time.Second))
}

// removeAll removes dir with everything in it, also below the directories a stopped test left without the
// permissions that removing their entries takes.
func removeAll(dir string) error {
	if os.RemoveAll(dir) == nil {
		return nil
	}
	unlocked := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || !entry.IsDir() {
			return err
		}
		return os.Chmod(path, ownerOnly)
	})
	if err := os.RemoveAll(dir); err != nil {
		return errors.Join(err, unlocked)
	}
	return nil
}
