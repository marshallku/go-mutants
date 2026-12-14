package app

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/marshallku/go-mutants/internal/mutant"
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
	// defaultTimeoutFlag is what go test passes on without a -timeout of its own, as the baseline's does.
	defaultTimeoutFlag = "-test.timeout=10m0s"
)

// holding is a test that does not return within any wait of these tests.
const holding = `package quota

import (
	"testing"
	"time"
)

func TestHold(t *testing.T) {
	time.Sleep(time.Hour)
}
`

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

// startTool starts the tool in dir on the user's build cache, with every go command keeping its work directory.
func startTool(t *testing.T, dir string, args ...string) *tool {
	t.Helper()
	return start(t, launch{dir: dir, args: userCache(args), env: []string{keepWork}})
}

// launch is how a test starts the tool as a process of its own.
type launch struct {
	dir  string
	args []string
	// env is added to the test's own environment, after the TMPDIR of the tool.
	env []string
}

func start(t *testing.T, l launch) *tool {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := &tool{cmd: exec.Command(exe, l.args...), temp: t.TempDir(), exited: make(chan error, 1)}
	p.cmd.Dir = l.dir
	p.cmd.Env = append(append(os.Environ(), toolEnv+"=1", "TMPDIR="+p.temp), l.env...)
	p.cmd.Stdout, p.cmd.Stderr = &p.stdout, &p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.exited <- p.cmd.Wait() }()
	return p
}

// descendants returns the command lines of the live processes whose TMPDIR is the tool's or lies below it, where
// the tool puts the one of every test binary.
func (p *tool) descendants(t *testing.T) []string {
	t.Helper()
	entries, err := os.ReadDir("/proc")
	if err != nil {
		t.Fatal(err)
	}
	inherited := regexp.MustCompile(`(^|\x00)TMPDIR=` + regexp.QuoteMeta(p.temp) + `(/[^\x00]*)?\x00`)
	var found []string
	for _, entry := range entries {
		if _, err := strconv.Atoi(entry.Name()); err != nil {
			continue
		}
		// A process of another user, and one that is gone by now, cannot be read.
		environ, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "environ"))
		if err != nil || !inherited.Match(environ) {
			continue
		}
		cmdline, err := os.ReadFile(filepath.Join("/proc", entry.Name(), "cmdline"))
		if err == nil && entry.Name() != strconv.Itoa(p.cmd.Process.Pid) {
			found = append(found, strings.ReplaceAll(string(cmdline), "\x00", " "))
		}
	}
	return found
}

// awaitTestRuns returns once n test binaries with the timeout flag are alive at the same time.
func (p *tool) awaitTestRuns(t *testing.T, flag string, n int) {
	t.Helper()
	deadline := time.After(startDeadline)
	for {
		alive := 0
		for _, cmdline := range p.descendants(t) {
			if strings.Contains(cmdline, flag) {
				alive++
			}
		}
		if alive >= n {
			return
		}
		select {
		case err := <-p.exited:
			t.Fatalf("the tool exited before its test binaries ran: %v\n%s", err, p.stderr.String())
		case <-deadline:
			t.Fatalf("%d test binaries with %s did not run at once within %s", n, flag, startDeadline)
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

// unlocking is a function with a deferred unlock that no test calls.
const unlocking = `package quota

import "sync"

func %s(mu *sync.Mutex) {
	mu.Lock()
	defer mu.Unlock()
}
`

func TestInterrupt(t *testing.T) {
	const (
		// Without the deferred unlock the next call blocks, so the test binary of either mutant runs into its
		// timeout. TestRefresh has left a temporary file by then.
		refresh = "quota.go:Tracker.Refresh:DEFER_DROP:2"
		used    = "quota.go:Tracker.Used:DEFER_DROP:1"
		// The files of these two come before and after quota.go. No test executes them, so the first has its
		// verdict without a test run, and the second gets no worker while the two above keep both busy.
		idle  = "idle.go:idle:DEFER_DROP:1"
		spare = "spare.go:spare:DEFER_DROP:1"
	)
	pending := verdict{status: mutant.StatusPending}
	tests := []struct {
		name  string
		args  []string
		files map[string]string
		// running marks the test binaries that are alive, runs of them at once, when the interrupt comes.
		running    string
		runs       int
		want       map[string]verdict
		wantStderr string
		// wantSchema is the status of every mutant in the report file.
		wantSchema map[string]string
	}{
		{
			name:       "every mutant",
			args:       []string{"all", "--json", "--mutators", "defer-drop", "-j", "2", "--timeout", longTimeout},
			running:    longTimeoutFlag,
			runs:       2,
			want:       map[string]verdict{idle: uncovered, refresh: pending, used: pending, spare: pending},
			wantStderr: "go-mutants: interrupted with 3 of 4 mutants not judged\n",
			wantSchema: map[string]string{idle: "NoCoverage", refresh: "Pending", used: "Pending", spare: "Pending"},
		},
		{
			name:       "the baseline",
			args:       []string{"all", "--json", "--mutators", "defer-drop", "--timeout", longTimeout},
			files:      map[string]string{"hold_test.go": holding},
			running:    defaultTimeoutFlag,
			runs:       1,
			want:       map[string]verdict{idle: pending, refresh: pending, used: pending, spare: pending},
			wantStderr: "go-mutants: interrupted with 4 of 4 mutants not judged\n",
		},
		{
			name:       "one mutant by ID",
			args:       []string{"run", "--json", "--id", used, "--timeout", longTimeout},
			running:    longTimeoutFlag,
			runs:       1,
			want:       map[string]verdict{used: pending},
			wantStderr: "go-mutants: interrupted with 1 of 1 mutants not judged\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "quota", dir)
			addFiles(t, dir, map[string]string{
				"idle.go":  fmt.Sprintf(unlocking, "idle"),
				"spare.go": fmt.Sprintf(unlocking, "spare"),
			})
			addFiles(t, dir, tt.files)
			before := tree(t, dir)
			args := tt.args
			schema := filepath.Join(t.TempDir(), "report.json")
			if tt.wantSchema != nil {
				args = append(args, "--report-json", schema)
			}
			p := startTool(t, dir, args...)
			p.awaitTestRuns(t, tt.running, tt.runs)

			if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
				t.Fatal(err)
			}
			select {
			case err := <-p.exited:
				got := readOutcome(t, exitCode(err), p.stdout.String(), p.stderr.String())
				got.check(t, report.ExitUnmeasurable, tt.want)
				if got.stderr != tt.wantStderr {
					t.Errorf("stderr %q, want %q", got.stderr, tt.wantStderr)
				}
			case <-time.After(promptly):
				t.Fatalf("the tool still runs %s after the interrupt", promptly)
			}
			if tt.wantSchema != nil {
				statuses := map[string]string{}
				for id, v := range readSchema(t, schema) {
					statuses[id] = v.status
				}
				if !reflect.DeepEqual(statuses, tt.wantSchema) {
					t.Errorf("report file statuses %v, want %v", statuses, tt.wantSchema)
				}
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
		{
			name:   "on a terminal for mutants given by ID",
			stderr: terminal,
			args:   []string{"run", "--id", "greet.go:IsBlank:RETURN_BOOL_FLIP:1"},
			want:   "\r[1/1]" + clearLine,
		},
		{name: "turned off", stderr: terminal, args: []string{"all", "--mutators", "return-flip", "--no-progress"}},
		// The run is over long before the first line that a file gets is due.
		{name: "not on a file within the first interval", stderr: file, args: []string{"all", "--mutators", "return-flip"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "greeter", dir)
			stderr, written := tt.stderr(t)
			var stdout strings.Builder
			code := run(t.Context(), invocation{dir: dir, args: userCache(tt.args), stdout: &stdout, stderr: stderr})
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
		// fixture is the module, greeter unless set.
		fixture string
		args    []string
		// added goes into the module before the run.
		added map[string]string
		want  int
		// named is what stderr must name.
		named string
	}{
		{name: "every mutant run", args: []string{"all"}, want: report.ExitClean},
		{
			// TestRefresh leaves a temporary file in the baseline and before either mutant makes it hang.
			name:    "test binaries that leave temporary files and run into the timeout",
			fixture: "quota",
			args:    []string{"all", "--mutators", "defer-drop", "-j", "2", "--timeout", shortTimeout, "--no-recheck"},
			want:    report.ExitClean,
		},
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
			copyFixture(t, cmp.Or(tt.fixture, "greeter"), dir)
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
