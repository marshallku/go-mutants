package app

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"runtime"
	"time"
)

const (
	cmdDiff = "diff"
	cmdAll  = "all"

	defaultPattern  = "./..."
	defaultBase     = "HEAD"
	defaultMutators = "all"

	usage = `usage: go-mutants diff [--base <ref> | --staged] [flags] [pkg-pattern...]
       go-mutants all [flags] [pkg-pattern...]
`
)

// errUsage marks an invocation error whose message and usage are already on stderr.
var errUsage = errors.New("usage error")

type options struct {
	command  string
	base     string
	staged   bool
	mutators string
	workers  int
	timeout  time.Duration
	json     bool
	patterns []string
}

// parseArgs reads the subcommand and its flags. On a usage error it writes the reason and the usage to stderr
// and returns errUsage; for -h it writes the usage and returns flag.ErrHelp.
func parseArgs(args []string, stderr io.Writer) (options, error) {
	if len(args) == 0 {
		return options{}, usageError(stderr, nil, errors.New("missing subcommand"))
	}
	opts := options{command: args[0]}
	if opts.command != cmdDiff && opts.command != cmdAll {
		return options{}, usageError(stderr, nil, fmt.Errorf("unknown subcommand %q", opts.command))
	}
	fs := flag.NewFlagSet("go-mutants "+opts.command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	if opts.command == cmdDiff {
		fs.StringVar(&opts.base, "base", "", "diff the working tree against `ref` (default "+defaultBase+")")
		fs.BoolVar(&opts.staged, "staged", false, "diff the index against HEAD")
	}
	fs.StringVar(&opts.mutators, "mutators", defaultMutators, "comma-separated mutator `names` or groups all, ast, token, none")
	fs.IntVar(&opts.workers, "j", max(runtime.NumCPU()/2, 1), "number of mutants tested at once")
	fs.DurationVar(&opts.timeout, "timeout", 0, "test timeout per mutant (default: derived from the baseline)")
	fs.BoolVar(&opts.json, "json", false, "print one JSON object per mutant")

	err := fs.Parse(args[1:])
	if errors.Is(err, flag.ErrHelp) {
		writeUsage(stderr, fs)
		return options{}, err
	}
	if err != nil {
		return options{}, usageError(stderr, fs, err)
	}
	if err := opts.validate(); err != nil {
		return options{}, usageError(stderr, fs, err)
	}
	opts.patterns = fs.Args()
	if len(opts.patterns) == 0 {
		opts.patterns = []string{defaultPattern}
	}
	return opts, nil
}

func (o options) validate() error {
	switch {
	case o.base != "" && o.staged:
		return errors.New("--base and --staged exclude each other")
	case o.workers < 1:
		return fmt.Errorf("-j must be at least 1, got %d", o.workers)
	case o.timeout < 0:
		return fmt.Errorf("--timeout must not be negative, got %s", o.timeout)
	}
	return nil
}

func usageError(stderr io.Writer, fs *flag.FlagSet, err error) error {
	fmt.Fprintf(stderr, "go-mutants: %v\n", err)
	writeUsage(stderr, fs)
	return errUsage
}

func writeUsage(stderr io.Writer, fs *flag.FlagSet) {
	fmt.Fprint(stderr, usage)
	if fs == nil {
		return
	}
	fs.SetOutput(stderr)
	fs.PrintDefaults()
}
