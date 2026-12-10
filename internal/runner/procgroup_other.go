//go:build !unix

package runner

import (
	"context"
	"os/exec"
)

// stopGroupOnCancel keeps exec's default of killing only the go command; cmd.WaitDelay then bounds the wait for
// a test binary that outlives it.
func stopGroupOnCancel(context.Context, *exec.Cmd) (finished func()) {
	return func() {}
}
