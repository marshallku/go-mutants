//go:build unix

package runner

import (
	"context"
	"os/exec"
	"syscall"
	"time"
)

// killGrace is how long the process group may take to exit after the interrupt before it is killed.
const killGrace = 2 * time.Second

// stopGroupOnCancel puts the command, which ctx cancels, in its own process group and, on cancel, interrupts the
// whole group and kills what is left of it after killGrace. The test binary is a child of the go command and
// would otherwise outlive it and hold the output pipes open. The go command removes its work directory on SIGINT
// and SIGQUIT only. The caller calls the returned function once the command has finished: it kills what is left
// of the group of a cancelled command at once, and leaves the group of any other command alone.
func stopGroupOnCancel(ctx context.Context, cmd *exec.Cmd) (finished func()) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	done := make(chan struct{})
	// The group is usually gone by the time it is killed, which makes the kill fail.
	kill := func() { _ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.Cancel = func() error {
		go func() {
			select {
			case <-done:
			case <-time.After(killGrace):
				kill()
			}
		}()
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGINT)
	}
	return func() {
		close(done)
		if ctx.Err() != nil && cmd.Process != nil {
			kill()
		}
	}
}
