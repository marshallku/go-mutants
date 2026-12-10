//go:build !linux

package runner

import (
	"errors"
	"runtime"
)

const limitSupported = false

func execWithAddressSpace(uint64, []string) error {
	return errors.New("no address space limit on " + runtime.GOOS)
}
