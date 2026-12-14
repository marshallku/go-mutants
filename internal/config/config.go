// Package config loads .go-mutants.toml, the suppression and defaults file at the module root.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const FileName = ".go-mutants.toml"

// Output is the policy for mutants that only drop a print or log call.
type Output string

const (
	// OutputHint reports their survivors apart from the gaps.
	OutputHint Output = "hint"
	// OutputGap counts their survivors as gaps.
	OutputGap Output = "gap"
	// OutputSkip does not generate them.
	OutputSkip Output = "skip"
)

const (
	keyJobs    = "jobs"
	keyTimeout = "timeout"
	tomlString = "String"

	// anyDirs is the glob segment that matches any number of directories, none included.
	anyDirs = "**"
)

// Skip suppresses one mutant; Why says what keeps a test from killing it.
type Skip struct {
	ID  string `toml:"id"`
	Why string `toml:"why"`
}

type Config struct {
	Output Output `toml:"output"`
	// Mutators is the --mutators default; "" leaves the built-in default.
	Mutators string `toml:"mutators"`
	// Exclude holds globs of module-relative paths that are never mutated.
	Exclude []string `toml:"exclude"`
	// Jobs is the -j default; 0 leaves the built-in default.
	Jobs int `toml:"jobs"`
	// Timeout is the --timeout default; 0 leaves the built-in default.
	Timeout time.Duration `toml:"timeout"`
	// MemoryLimit is the --memory-limit default; 0 means no limit.
	MemoryLimit Size `toml:"memory_limit"`
	// Dependents is the --dependents default.
	Dependents bool `toml:"dependents"`
	KeepHome   bool `toml:"keep_home"`
	// CacheLimit is the --cache-limit default; nil leaves the default of the command.
	CacheLimit *Size  `toml:"cache_limit"`
	Skips      []Skip `toml:"skip"`
}

// Load reads FileName in the module root. Without the file it returns the defaults. A file that does not
// parse, has an unknown key or output value, jobs below 1, a timeout that is not a positive duration string, a
// memory or cache limit that ParseSize rejects, a malformed exclude glob, or a skip with an empty id, an empty why or a
// repeated id is an error. Mutators is not checked here: the mutator names belong to the caller.
func Load(root string) (Config, error) {
	cfg := Config{Output: OutputHint, MemoryLimit: DefaultMemoryLimit}
	meta, err := toml.DecodeFile(filepath.Join(root, FileName), &cfg)
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return Config{}, fmt.Errorf("%s: %w", FileName, err)
	}
	if unknown := meta.Undecoded(); len(unknown) > 0 {
		return Config{}, fmt.Errorf("%s: unknown key %q", FileName, unknown[0].String())
	}
	if err := cfg.validate(meta); err != nil {
		return Config{}, fmt.Errorf("%s: %w", FileName, err)
	}
	return cfg, nil
}

func (c Config) validate(meta toml.MetaData) error {
	if c.Output != OutputHint && c.Output != OutputGap && c.Output != OutputSkip {
		return fmt.Errorf("output is %q, want %q, %q or %q", c.Output, OutputHint, OutputGap, OutputSkip)
	}
	if meta.IsDefined(keyJobs) && c.Jobs < 1 {
		return fmt.Errorf("jobs must be at least 1, got %d", c.Jobs)
	}
	// An integer would decode as nanoseconds, which no one means.
	if meta.IsDefined(keyTimeout) && (meta.Type(keyTimeout) != tomlString || c.Timeout <= 0) {
		return errors.New(`timeout must be a positive duration string such as "30s"`)
	}
	for _, glob := range c.Exclude {
		if err := validateGlob(glob); err != nil {
			return err
		}
	}
	return validateSkips(c.Skips)
}

func validateSkips(skips []Skip) error {
	seen := map[string]bool{}
	for i, skip := range skips {
		switch {
		case strings.TrimSpace(skip.ID) == "":
			return fmt.Errorf("skip %d has no id", i+1)
		case strings.TrimSpace(skip.Why) == "":
			return fmt.Errorf("skip %s has no why", skip.ID)
		case seen[skip.ID]:
			return fmt.Errorf("skip %s is listed twice", skip.ID)
		}
		seen[skip.ID] = true
	}
	return nil
}

func validateGlob(glob string) error {
	if glob == "" {
		return errors.New("exclude holds an empty glob")
	}
	for segment := range strings.SplitSeq(glob, "/") {
		if _, err := path.Match(segment, ""); err != nil {
			return fmt.Errorf("exclude glob %q: %w", glob, err)
		}
	}
	return nil
}

// Suppression returns the why of the skip for id, and whether there is one.
func (c Config) Suppression(id string) (string, bool) {
	i := slices.IndexFunc(c.Skips, func(skip Skip) bool { return skip.ID == id })
	if i < 0 {
		return "", false
	}
	return c.Skips[i].Why, true
}

// Excludes reports whether a module-relative, slash-separated file path matches an exclude glob. A glob segment
// "**" matches any number of directories; the other segments match one path element as path.Match does.
func (c Config) Excludes(file string) bool {
	name := strings.Split(file, "/")
	return slices.ContainsFunc(c.Exclude, func(glob string) bool {
		return matchSegments(strings.Split(glob, "/"), name)
	})
}

func matchSegments(glob, name []string) bool {
	if len(glob) == 0 {
		return len(name) == 0
	}
	if glob[0] == anyDirs {
		for i := range len(name) + 1 {
			if matchSegments(glob[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	// Load rejected every malformed segment, so Match cannot fail here.
	matched, _ := path.Match(glob[0], name[0])
	return matched && matchSegments(glob[1:], name[1:])
}

// Stale returns the IDs of the skips that no longer match a mutant. generated maps every file that was mutated
// in this run to the IDs of all its rule-based mutants; a skip for a file that is not a key cannot be judged and
// is kept, and so is a skip of a patch mutant, which only its patch file can regenerate.
func (c Config) Stale(generated map[string][]string) []string {
	var stale []string
	for _, skip := range c.Skips {
		id, ok := mutant.ParseID(skip.ID)
		if !ok || id.Kind == mutant.KindPatch {
			continue
		}
		ids, mutated := generated[id.File]
		if mutated && !slices.Contains(ids, skip.ID) {
			stale = append(stale, skip.ID)
		}
	}
	return stale
}
