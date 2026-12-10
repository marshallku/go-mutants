// Package config loads .go-mutants.toml, the suppression file at the module root.
package config

import (
	"errors"
	"fmt"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BurntSushi/toml"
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

// idFieldsAfterFile counts the function, kind and ordinal that follow the file path in a mutant ID.
const idFieldsAfterFile = 3

// Skip suppresses one mutant; Why says what keeps a test from killing it.
type Skip struct {
	ID  string `toml:"id"`
	Why string `toml:"why"`
}

type Config struct {
	Output Output `toml:"output"`
	Skips  []Skip `toml:"skip"`
}

// Load reads FileName in the module root. Without the file it returns the defaults. A file that does not
// parse, has an unknown key or output value, or a skip with an empty id, an empty why or a repeated id is an
// error.
func Load(root string) (Config, error) {
	cfg := Config{Output: OutputHint}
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
	if err := cfg.validate(); err != nil {
		return Config{}, fmt.Errorf("%s: %w", FileName, err)
	}
	return cfg, nil
}

func (c Config) validate() error {
	if c.Output != OutputHint && c.Output != OutputGap && c.Output != OutputSkip {
		return fmt.Errorf("output is %q, want %q, %q or %q", c.Output, OutputHint, OutputGap, OutputSkip)
	}
	seen := map[string]bool{}
	for i, skip := range c.Skips {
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

func (c Config) Suppresses(id string) bool {
	return slices.ContainsFunc(c.Skips, func(skip Skip) bool { return skip.ID == id })
}

// Stale returns the IDs of the skips that no longer match a mutant. generated maps every file that was mutated
// in this run to the IDs of all its mutants; a skip for a file that is not a key cannot be judged and is kept.
func (c Config) Stale(generated map[string][]string) []string {
	var stale []string
	for _, skip := range c.Skips {
		ids, mutated := generated[fileOf(skip.ID)]
		if mutated && !slices.Contains(ids, skip.ID) {
			stale = append(stale, skip.ID)
		}
	}
	return stale
}

func fileOf(id string) string {
	file := id
	for range idFieldsAfterFile {
		i := strings.LastIndexByte(file, ':')
		if i < 0 {
			return ""
		}
		file = file[:i]
	}
	return file
}
