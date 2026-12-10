package runner

import (
	"fmt"
	"os"
	"syscall"
)

const limitSupported = true

// execWithAddressSpace lowers the soft address space limit to limit bytes and replaces the process with argv.
// The hard limit stays, so the call needs no privilege whatever limit the process inherited.
func execWithAddressSpace(limit uint64, argv []string) error {
	var current syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_AS, &current); err != nil {
		return fmt.Errorf("getrlimit: %w", err)
	}
	current.Cur = min(limit, current.Max)
	if err := syscall.Setrlimit(syscall.RLIMIT_AS, &current); err != nil {
		return fmt.Errorf("setrlimit: %w", err)
	}
	return fmt.Errorf("exec %s: %w", argv[0], syscall.Exec(argv[0], argv, os.Environ()))
}
