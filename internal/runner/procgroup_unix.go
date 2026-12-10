//go:build unix

package runner

import (
	"os/exec"
	"syscall"
)

// killGroupOnCancel puts the command in its own process group and kills the whole group on cancel. The test
// binary is a child of the go command and would otherwise outlive it and hold the output pipes open.
func killGroupOnCancel(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
}
