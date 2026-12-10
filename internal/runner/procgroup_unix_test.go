//go:build unix

package runner_test

import (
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

func TestRunStoppedLeavesNoProcess(t *testing.T) {
	root := testmod.Write(t, map[string]string{"spawn/spawn.go": spawnSrc, "spawn/spawn_test.go": spawnTests})
	m := sourceFile{root, "spawn/spawn.go", spawnPkg, spawnSrc}.replacing(t, "return 0", "return 1")

	got := runner.Run(t.Context(), runner.Config{
		Root:     root,
		TempDir:  t.TempDir(),
		Timeout:  mutantTimeout,
		Baseline: map[string]runner.Baseline{spawnPkg: {HasTests: true}},
	}, []mutant.Mutant{m})[0]

	if got.Status != mutant.StatusTimedOut {
		t.Fatalf("status %s (%s), want TIMED_OUT", got.Status, got.Detail)
	}
	content, err := os.ReadFile(filepath.Join(root, "spawn", "child.pid"))
	if err != nil {
		t.Fatal(err)
	}
	child, err := strconv.Atoi(string(content))
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.After(goneDeadline)
	for !errors.Is(syscall.Kill(child, 0), syscall.ESRCH) {
		select {
		case <-deadline:
			_ = syscall.Kill(child, syscall.SIGKILL)
			t.Fatalf("the child of the test binary still runs %s after the mutant timed out", goneDeadline)
		case <-time.After(pollInterval):
		}
	}
}
