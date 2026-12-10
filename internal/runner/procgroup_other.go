//go:build !unix

package runner

import "os/exec"

// killGroupOnCancel keeps exec's default of killing only the go command; cmd.WaitDelay then bounds the wait for
// a test binary that outlives it.
func killGroupOnCancel(*exec.Cmd) {}
