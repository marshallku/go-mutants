package app

import (
	"bytes"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/marshallku/go-mutants/internal/report"
)

const (
	pollInterval = 10 * time.Millisecond
	// startDeadline bounds the wait for the tool to build and start a mutant's test binary on a loaded machine.
	startDeadline = 2 * time.Minute
	// promptly is far below the timeout that would end the mutant's test binary without the interrupt.
	promptly = 15 * time.Second
	// longTimeout marks the test binaries of the mutant runs: the baseline's run with go test's own default.
	longTimeout     = "9m"
	longTimeoutFlag = "-test.timeout=9m0s"
)

// keepWork makes every go command leave its work directory behind, as one that is killed does.
const keepWork = "GOFLAGS=-work"

// tool is the go-mutants executable running as a process of its own, with a TMPDIR that nothing else uses.
type tool struct {
	cmd    *exec.Cmd
	temp   string
	stdout bytes.Buffer
	stderr bytes.Buffer
	exited chan error
}

func startTool(t *testing.T, dir string, args ...string) *tool {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := &tool{cmd: exec.Command(exe, args...), temp: t.TempDir(), exited: make(chan error, 1)}
	p.cmd.Dir = dir
	p.cmd.Env = append(os.Environ(), toolEnv+"=1", "TMPDIR="+p.temp, keepWork)
	p.cmd.Stdout, p.cmd.Stderr = &p.stdout, &p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.exited <- p.cmd.Wait() }()
	return p
}

// descendants returns the command lines of the live processes that inherited the tool's TMPDIR.
func (p *tool) descendants(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	var found []string
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		// A process of another user, and one that is gone by now, cannot be read.
		environ, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "environ"))
		if err != nil || !bytes.Contains(environ, []byte("TMPDIR="+p.temp+"\x00")) {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err == nil && entry.Name() != strconv.Itoa(p.cmd.Process.Pid) {
			found = append(found, strings.ReplaceAll(string(cmdline), "\x00", " "))
		}
	}
	return found
}

// awaitMutantRuns returns once the test binaries of n mutant runs are alive at the same time.
func (p *tool) awaitMutantRuns(t *testing.T, n int) {
	t.Helper()
	deadline := time.After(startDeadline)
	for {
		alive := 0
		for _, cmdline := range p.descendants(t) {
			if strings.Contains(cmdline, longTimeoutFlag) {
				alive++
			}
		}
		if alive >= n {
			return
		}
		select {
		case err := <-p.exited:
			t.Fatalf("the tool exited before a mutant ran: %v\n%s", err, p.stderr.String())
		case <-deadline:
			t.Fatalf("%d mutants did not run at once within %s", n, startDeadline)
		case <-time.After(pollInterval):
		}
	}
}

// checkLeftNothing fails if the finished tool left a process or anything in its TMPDIR, or if the tree of the
// module in dir is not the one from before the run.
func (p *tool) checkLeftNothing(t *testing.T, dir string, before map[string]string) {
	t.Helper()
	if alive := p.descendants(t); len(alive) > 0 {
		t.Errorf("processes left behind: %q", alive)
	}
	left, err := os.ReadDir(p.temp)
	if err != nil || len(left) > 0 {
		t.Errorf("left in TMPDIR: %v (%v)", left, err)
	}
	if got := tree(t, dir); !reflect.DeepEqual(got, before) {
		t.Errorf("the module tree changed: %v, want %v", got, before)
	}
}

// tree returns the content of every file below dir by relative path; a directory maps to "".
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || path == dir {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil || entry.IsDir() {
			files[rel] = ""
			return err
		}
		content, err := os.ReadFile(path)
		files[rel] = string(content)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func exitCode(err error) int {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return exit.ExitCode()
	}
	if err != nil {
		return -1
	}
	return 0
}

func TestInterrupt(t *testing.T) {
	// Without the deferred unlock the next call blocks, so the test binary of either mutant runs into its timeout.
	tests := []struct {
		name string
		args []string
		// runs is how many mutant runs are alive at once when the interrupt comes.
		runs int
	}{
		{"every mutant", []string{"all", "--mutators", "defer-drop", "-j", "2", "--timeout", longTimeout}, 2},
		{"one mutant by ID", []string{"run", "--id", "quota.go:Tracker.Used:DEFER_DROP:1", "--timeout", longTimeout}, 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "quota", dir)
			before := tree(t, dir)
			p := startTool(t, dir, tt.args...)
			p.awaitMutantRuns(t, tt.runs)

			if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-p.exited:
				if code := exitCode(err); code != report.ExitUnmeasurable || p.stdout.Len() > 0 {
					t.Errorf("exit %d (%v), stdout %q; want 2 and no results\nstderr: %s",
						code, err, p.stdout.String(), p.stderr.String())
				}
			case <-time.After(promptly):
				t.Fatalf("the tool still runs %s after the interrupt", promptly)
			}
			p.checkLeftNothing(t, dir, before)
		})
	}
}

// terminal returns a new pseudo-terminal to write to and a function that closes it and returns what was written.
func terminal(t *testing.T) (*os.File, func() string) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { master.Close() })
	var unlock int32
	var number uint32
	for _, req := range []struct {
		op  uintptr
		arg unsafe.Pointer
	}{{syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)}, {syscall.TIOCGPTN, unsafe.Pointer(&number)}} {
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), req.op, uintptr(req.arg)); errno != 0 {
			t.Fatal(errno)
		}
	}
	tty, err := os.OpenFile("/dev/pts/"+strconv.Itoa(int(number)), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	// The terminal holds only a few kilobytes, so it is read while the tool writes.
	written := make(chan []byte, 1)
	go func() {
		data, _ := io.ReadAll(master)
		written <- data
	}()
	return tty, func() string {
		tty.Close()
		return string(<-written)
	}
}

// file returns a new regular file to write to and a function that closes it and returns what was written.
func file(t *testing.T) (*os.File, func() string) {
	t.Helper()
	f, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	return f, func() string {
		f.Close()
		data, err := os.ReadFile(f.Name())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
}

func TestProgress(t *testing.T) {
	tests := []struct {
		name   string
		stderr func(*testing.T) (*os.File, func() string)
		args   []string
		want   string
	}{
		{
			name:   "on a terminal",
			stderr: terminal,
			args:   []string{"all", "--mutators", "return-flip"},
			want:   "\r[1/2]\r[2/2]" + clearLine,
		},
		{name: "turned off", stderr: terminal, args: []string{"all", "--mutators", "none", "--no-progress"}},
		{name: "not on a file", stderr: file, args: []string{"all", "--mutators", "none"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "greeter", dir)
			stderr, written := tt.stderr(t)
			var stdout strings.Builder
			code := run(t.Context(), invocation{dir: dir, args: tt.args, stdout: &stdout, stderr: stderr})
			if got := written(); code != report.ExitClean || got != tt.want {
				t.Errorf("exit %d, stderr %q; want 0 and %q", code, got, tt.want)
			}
		})
	}
}

func TestFinishedRunLeavesNothing(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		args []string
		// added goes into the module before the run.
		added map[string]string
		want  int
		// named is what stderr must name.
		named string
	}{
		{name: "every mutant run", args: []string{"all"}, want: report.ExitClean},
		{name: "mutants only listed", args: []string{"all", "--list"}, want: report.ExitClean},
		{name: "one mutant shown", args: []string{"show", "--id", "greet.go:IsBlank:COND_NEGATE:1"}, want: report.ExitClean},
		{
			// The go command builds for the load before the type error of the package stops the tool.
			name:  "a package that does not type-check",
			args:  []string{"all"},
			added: map[string]string{"broken.go": "package greet\n\nvar count int = \"three\"\n"},
			want:  report.ExitUnmeasurable,
			named: "broken.go",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "greeter", dir)
			addFiles(t, dir, tt.added)
			before := tree(t, dir)
			p := startTool(t, dir, tt.args...)

			if code := exitCode(<-p.exited); code != tt.want || !strings.Contains(p.stderr.String(), tt.named) {
				t.Fatalf("exit %d, stderr:\n%s\nwant %d and %q named on stderr", code, p.stderr.String(), tt.want, tt.named)
			}
			p.checkLeftNothing(t, dir, before)
		})
	}
}
