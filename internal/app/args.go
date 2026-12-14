package app

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"regexp"
	"runtime"
	"time"

	"github.com/marshallku/go-mutants/internal/config"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/mutator"
	"github.com/marshallku/go-mutants/internal/runner"
	"github.com/marshallku/go-mutants/internal/source"
)

const (
	cmdDiff    = "diff"
	cmdAll     = "all"
	cmdRun     = "run"
	cmdShow    = "show"
	cmdVersion = "version"

	flagMutators    = "mutators"
	flagJobs        = "j"
	flagTimeout     = "timeout"
	flagMemoryLimit = "memory-limit"
	flagDependents  = "dependents"
	flagKeepHome    = "keep-home"
	flagCacheLimit  = "cache-limit"

	defaultPattern  = "./..."
	defaultBase     = "HEAD"
	defaultMutators = "all"
	allCacheLimit   = 10 << 30

	usage = `usage: go-mutants diff [--base <ref> | --staged] [flags] [pkg-pattern...]
       go-mutants all [flags] [pkg-pattern...]
       go-mutants run --id <mutant-id>... [--patch <file.jsonl>] [flags]
       go-mutants show --id <mutant-id>... [--patch <file.jsonl>]
       go-mutants version
`
)

// errUsage marks an invocation error whose message and usage are already on stderr.
var errUsage = errors.New("usage error")

type options struct {
	command     string
	base        string
	staged      bool
	mutators    string
	workers     int
	timeout     time.Duration
	memoryLimit config.Size
	dependents  bool
	keepHome    bool
	noCoverage  bool
	noRecheck   bool
	json        bool
	patch       string
	list        bool
	reportHTML  string
	reportJSON  string
	noProgress  bool
	// cacheLimit, when above 0, gives the go tests a private build cache held near this size.
	cacheLimit config.Size
	// ids holds the mutant IDs of run and show, in the order given.
	ids []string
	// filter, when set, keeps only the mutants of diff and all whose ID it matches.
	filter   *regexp.Regexp
	patterns []string
	// set holds the names of the flags given on the command line, which win over the configuration.
	set map[string]bool
}

func (o options) mutates() bool {
	return o.command == cmdDiff || o.command == cmdAll
}

// parseArgs reads the subcommand and its flags from inv.args. On a usage error it writes the reason and the usage
// to stderr and returns errUsage. It returns flag.ErrHelp after writing the usage: for a top-level -h, --help or
// help to stdout, for -h after a subcommand to stderr with that subcommand's flags. It also returns flag.ErrHelp
// after writing the version to stdout for version or --version.
func parseArgs(inv invocation) (options, error) {
	args, stderr := inv.args, inv.stderr
	if len(args) == 0 {
		return options{}, usageError(stderr, nil, errors.New("missing subcommand"))
	}
	opts := options{command: args[0], set: map[string]bool{}}
	switch opts.command {
	case cmdDiff, cmdAll, cmdRun, cmdShow:
	case "-h", "--help", "help":
		writeUsage(inv.stdout, nil)
		return options{}, flag.ErrHelp
	case cmdVersion, "--version":
		if len(args) > 1 {
			return options{}, usageError(stderr, nil, fmt.Errorf("unexpected argument %q", args[1]))
		}
		fmt.Fprintf(inv.stdout, "go-mutants %s\n", currentVersion())
		return options{}, flag.ErrHelp
	default:
		return options{}, usageError(stderr, nil, fmt.Errorf("unknown subcommand %q", opts.command))
	}
	fs := flag.NewFlagSet("go-mutants "+opts.command, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	opts.register(fs)

	err := fs.Parse(args[1:])
	if errors.Is(err, flag.ErrHelp) {
		writeUsage(stderr, fs)
		return options{}, err
	}
	if err != nil {
		return options{}, usageError(stderr, fs, err)
	}
	fs.Visit(func(f *flag.Flag) { opts.set[f.Name] = true })
	opts.patterns = fs.Args()
	if err := opts.validate(); err != nil {
		return options{}, usageError(stderr, fs, err)
	}
	if len(opts.patterns) == 0 {
		opts.patterns = []string{defaultPattern}
	}
	return opts, nil
}

func (o *options) register(fs *flag.FlagSet) {
	if o.command == cmdDiff {
		fs.StringVar(&o.base, "base", "", "diff the working tree against `ref` (default "+defaultBase+")")
		fs.BoolVar(&o.staged, "staged", false, "diff the index against HEAD")
	}
	if o.mutates() {
		fs.StringVar(&o.mutators, flagMutators, defaultMutators, "comma-separated mutator `names` or groups all, ast, token, none")
		fs.Func("filter", "keep only the mutants whose ID matches the `regexp`", o.setFilter)
		fs.BoolVar(&o.list, "list", false, "list the mutants without running any test")
		fs.StringVar(&o.reportHTML, "report-html", "", "also write a self-contained HTML report to `path`")
		fs.StringVar(&o.reportJSON, "report-json", "", "also write a mutation-testing-report-schema JSON report to `path`")
	} else {
		fs.Func("id", "a `mutant-id` to "+o.command+"; may be given more than once", o.addID)
	}
	if o.command != cmdShow {
		fs.IntVar(&o.workers, flagJobs, max(runtime.NumCPU()/2, 1), "number of mutants tested at once")
		fs.BoolVar(&o.noProgress, "no-progress", false, "do not show progress on stderr")
		fs.DurationVar(&o.timeout, flagTimeout, 0, "test timeout per mutant (default: derived from the baseline)")
		fs.Func(flagMemoryLimit, "address space `size` a mutant's test binary may use, 0 for none (default 4GiB)",
			setSize(&o.memoryLimit))
		fs.Func(flagCacheLimit, "`size` of a private build cache for the tests, 0 to use your own "+
			"(default "+defaultCacheLimit(o.command).String()+")", setSize(&o.cacheLimit))
		fs.BoolVar(&o.dependents, flagDependents, false,
			"also run the tests of the module's packages that import the mutated package")
		fs.BoolVar(&o.keepHome, flagKeepHome, false, "run the tests with your home directory instead of an empty one")
		fs.BoolVar(&o.noCoverage, "no-coverage", false, "run every mutant, also where no test executes the mutated code")
		fs.BoolVar(&o.noRecheck, "no-recheck", false, "do not run TIMED_OUT mutants again, alone, at the end")
		fs.BoolVar(&o.json, "json", false, "print one JSON object per mutant")
	}
	fs.StringVar(&o.patch, "patch", "", "also read mutants from the JSON lines `file` of {file, diff, why}")
}

func setSize(dst *config.Size) func(string) error {
	return func(value string) error {
		size, err := config.ParseSize(value)
		*dst = size
		return err
	}
}

// defaultCacheLimit is the --cache-limit of a command without the flag or the configuration key. A run of whole
// packages builds enough mutants to fill a disk; a diff builds few.
func defaultCacheLimit(command string) config.Size {
	if command == cmdAll {
		return allCacheLimit
	}
	return 0
}

func (o *options) setFilter(value string) error {
	filter, err := regexp.Compile(value)
	o.filter = filter
	return err
}

func (o *options) addID(value string) error {
	o.ids = append(o.ids, value)
	return nil
}

func (o options) validate() error {
	switch {
	case o.base != "" && o.staged:
		return errors.New("--base and --staged exclude each other")
	case o.command != cmdShow && o.workers < 1:
		return fmt.Errorf("-j must be at least 1, got %d", o.workers)
	case o.timeout < 0:
		return fmt.Errorf("--timeout must not be negative, got %s", o.timeout)
	case !o.mutates() && len(o.ids) == 0:
		return errors.New("--id is required")
	case !o.mutates() && len(o.patterns) > 0:
		return fmt.Errorf("unexpected argument %q", o.patterns[0])
	}
	return nil
}

// withConfig fills the flags the command line left unset from the configuration. An unknown mutator name in
// the configuration is an error even when the flag overrides it.
func (o options) withConfig(cfg config.Config) (options, error) {
	if cfg.Mutators != "" {
		if _, err := mutator.Select(cfg.Mutators); err != nil {
			return options{}, fmt.Errorf("%s: mutators: %w", config.FileName, err)
		}
		if o.mutates() && !o.set[flagMutators] {
			o.mutators = cfg.Mutators
		}
	}
	if cfg.Jobs > 0 && !o.set[flagJobs] {
		o.workers = cfg.Jobs
	}
	if cfg.Timeout > 0 && !o.set[flagTimeout] {
		o.timeout = cfg.Timeout
	}
	if !o.set[flagMemoryLimit] {
		o.memoryLimit = cfg.MemoryLimit
	}
	if !o.set[flagDependents] {
		o.dependents = cfg.Dependents
	}
	if !o.set[flagKeepHome] {
		o.keepHome = cfg.KeepHome
	}
	if !o.set[flagCacheLimit] {
		o.cacheLimit = defaultCacheLimit(o.command)
		if cfg.CacheLimit != nil {
			o.cacheLimit = *cfg.CacheLimit
		}
	}
	return o, nil
}

// runnerConfig returns how the mutants of the module at root are run.
func (o options) runnerConfig(inv invocation, root string) runner.Config {
	return runner.Config{
		Root:        root,
		TempDir:     inv.temp,
		Workers:     o.workers,
		Timeout:     o.timeout,
		MemoryLimit: int64(o.memoryLimit),
		PortProbe:   runner.ProbeLocalPort,
		PortWait:    runner.LocalPortWait,
		Recheck:     !o.noRecheck,
		CacheCheck:  runner.CacheCheckInterval,
		Warn:        inv.warn,
	}
}

// dependentsOf returns, when the options ask for them, the packages of the module at root whose tests also judge
// the mutants, by the import path of each mutated package: the ones that import it. It lists every package of
// the module, whatever patterns selected the mutants.
func (o options) dependentsOf(inv invocation, root string, mutants []mutant.Mutant) (map[string][]string, error) {
	if !o.dependents || len(mutants) == 0 {
		return nil, nil
	}
	graph, err := source.Go{Dir: root, TempDir: inv.temp}.Graph()
	if err != nil {
		return nil, err
	}
	dependents := map[string][]string{}
	for _, pkg := range packagesOf(mutants) {
		dependents[pkg] = graph.Dependents(pkg)
	}
	return dependents, nil
}

// coverage returns the probe for the baseline's cover profile, or nil when the options turn the check off.
func (o options) coverage(p probe) *probe {
	if o.noCoverage {
		return nil
	}
	return &p
}

func usageError(stderr io.Writer, fs *flag.FlagSet, err error) error {
	fmt.Fprintf(stderr, "go-mutants: %v\n", err)
	writeUsage(stderr, fs)
	return errUsage
}

func writeUsage(w io.Writer, fs *flag.FlagSet) {
	fmt.Fprint(w, usage)
	if fs == nil {
		return
	}
	fs.SetOutput(w)
	fs.PrintDefaults()
}
