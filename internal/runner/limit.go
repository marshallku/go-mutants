package runner

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

// LimitCommand is the hidden subcommand that `go test -exec` runs in place of each mutant's test binary.
const LimitCommand = "__exec-with-memory-limit"

// limitFailure starts the line ExecLimited leaves in the test output when it could not start the test binary.
const limitFailure = "cannot run the test binary under the memory limit: "

// limitArgs counts the limit and the test binary that precede the test binary's own arguments.
const limitArgs = 2

// ExecLimited runs LimitCommand: args hold the limit in bytes, the test binary and its arguments. It caps the
// address space of the process and replaces it with the test binary, so it returns, with the exit code, only
// when that failed; the reason is then on stderr in the form the mutant run reports as an ERROR.
func ExecLimited(args []string, stderr io.Writer) int {
	fmt.Fprintf(stderr, "go-mutants: %s%v\n", limitFailure, execLimited(args))
	return 1
}

func execLimited(args []string) error {
	if len(args) < limitArgs {
		return errors.New("want a limit in bytes and a test binary")
	}
	limit, err := strconv.ParseUint(args[0], 10, 64)
	if err != nil {
		return fmt.Errorf("limit %q: %w", args[0], err)
	}
	return execWithAddressSpace(limit, args[1:])
}

// limitWrapper returns the `go test -exec` value that runs test binaries through LimitCommand of this executable.
func limitWrapper(limit int64) (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("memory limit: %w", err)
	}
	quoted, err := quoteExecField(exe)
	if err != nil {
		return "", fmt.Errorf("memory limit: %w", err)
	}
	return fmt.Sprintf("%s %s %d", quoted, LimitCommand, limit), nil
}

// quoteExecField quotes field the way go test splits -exec: a field in quotes ends at the next quote of the same
// kind and nothing inside it is unescaped.
func quoteExecField(field string) (string, error) {
	switch {
	case !strings.ContainsAny(field, " \t\r\n'\""):
		return field, nil
	case !strings.Contains(field, "'"):
		return "'" + field + "'", nil
	case !strings.Contains(field, `"`):
		return `"` + field + `"`, nil
	}
	return "", fmt.Errorf("go test -exec cannot take the path %s, which holds both kinds of quotes", field)
}

// limitFailureIn returns the line ExecLimited wrote into a test binary's output, if any.
func limitFailureIn(output string) (string, bool) {
	_, rest, found := strings.Cut(output, limitFailure)
	if !found {
		return "", false
	}
	reason, _, _ := strings.Cut(rest, "\n")
	return limitFailure + reason, true
}
