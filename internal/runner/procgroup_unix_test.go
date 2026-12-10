//go:build unix

package runner_test

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/runner"
	"github.com/marshallku/go-mutants/internal/testmod"
)

const (
	spawnPkg = "example.com/fixture/spawn"
	spawnSrc = `package spawn

func Children() int {
	return 0
}
`
	// The child ignores the interrupt that stops the process group and holds none of the output pipes, so the
	// go command exits without it.
	spawnTests = `package spawn

import (
	"os"
	"os/exec"
	"strconv"
	"testing"
	"time"
)

func TestChildren(t *testing.T) {
	if Children() == 0 {
		return
	}
	child := exec.Command("sh", "-c", "trap '' INT; sleep 300")
	if err := child.Start(); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("child.pid", []byte(strconv.Itoa(child.Process.Pid)), 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Hour)
}
`
	pollInterval = 10 * time.Millisecond
	// goneDeadline bounds the wait for the kernel to deliver the kill and for the orphan to be reaped.
	goneDeadline = 10 * time.Second
)

func eventually(cond func() bool) bool {
	deadline := time.After(goneDeadline)
	for !cond() {
		select {
		case <-deadline:
			return false
		case <-time.After(pollInterval):
		}
	}
	return true
}

func TestRunStoppedLeavesNothing(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		// interrupt cancels the run once the test binary has started its child.
		interrupt bool
		want      mutant.Status
	}{
		{name: "timed out", timeout: mutantTimeout, want: mutant.StatusTimedOut},
		{name: "interrupted", timeout: time.Hour, interrupt: true, want: mutant.StatusError},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := testmod.Write(t, map[string]string{"spawn/spawn.go": spawnSrc, "spawn/spawn_test.go": spawnTests})
			temp := t.TempDir()
			t.Setenv("TMPDIR", temp)
			m := sourceFile{root, "spawn/spawn.go", spawnPkg, spawnSrc}.replacing(t, "return 0", "return 1")
			pidFile := filepath.Join(root, "spawn", "child.pid")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			if tt.interrupt {
				// The go command leaves its work directory behind when the interrupt comes before the test binary runs.
				go func() {
					eventually(func() bool { _, err := os.Stat(pidFile); return err == nil })
					cancel()
				}()
			}

			got := runner.Run(ctx, runner.Config{
				Root:     root,
				Timeout:  tt.timeout,
				Baseline: map[string]runner.Baseline{spawnPkg: {HasTests: true}},
			}, []mutant.Mutant{m})[0]

			if got.Status != tt.want {
				t.Fatalf("status %s (%s), want %s", got.Status, got.Detail, tt.want)
			}
			content, err := os.ReadFile(pidFile)
			if err != nil {
				t.Fatal(err)
			}
			child, err := strconv.Atoi(string(content))
			if err != nil {
				t.Fatal(err)
			}
			if !eventually(func() bool { return errors.Is(syscall.Kill(child, 0), syscall.ESRCH) }) {
				_ = syscall.Kill(child, syscall.SIGKILL)
				t.Errorf("the child of the test binary still runs %s after the run stopped", goneDeadline)
			}
			for _, pattern := range []string{"go-mutants-*", "go-build*"} {
				leftovers, err := filepath.Glob(filepath.Join(temp, pattern))
				if err != nil || len(leftovers) > 0 {
					t.Errorf("temporary directories left behind: %v (%v)", leftovers, err)
				}
			}
		})
	}
}
