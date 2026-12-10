package app

import (
	"os"
	"testing"

	"github.com/marshallku/go-mutants/internal/runner"
)

// TestMain lets this test binary stand in for the go-mutants executable: a mutant run starts its test binary
// through os.Executable with the hidden memory limit subcommand, which Run answers here as it does in main.
func TestMain(m *testing.M) {
	if len(os.Args) > 1 && os.Args[1] == runner.LimitCommand {
		os.Exit(Run(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}
