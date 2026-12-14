package app

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/report"
)

// realGoSettings returns, as NAME=value pairs, where the go command of the test's own environment keeps its
// build and module caches, so that a tool with another home does not build into an empty cache.
func realGoSettings(t *testing.T) []string {
	t.Helper()
	out, err := exec.Command("go", "env", "-json", "GOCACHE", "GOMODCACHE", "GOPATH").Output()
	if err != nil {
		t.Fatal(err)
	}
	var values map[string]string
	if err := json.Unmarshal(out, &values); err != nil {
		t.Fatal(err)
	}
	var settings []string
	for name, value := range values {
		settings = append(settings, name+"="+value)
	}
	return settings
}

func homeVariables(home string) []string {
	return []string{
		"HOME=" + home,
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"XDG_CACHE_HOME=" + filepath.Join(home, ".cache"),
		"XDG_DATA_HOME=" + filepath.Join(home, ".local", "share"),
		"XDG_STATE_HOME=" + filepath.Join(home, ".local", "state"),
	}
}

func exists(t *testing.T, path string) bool {
	t.Helper()
	_, err := os.Stat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	return err == nil
}

func TestHomeIsolation(t *testing.T) {
	if os.Getenv("GOENV") != "" {
		t.Skip("GOENV is set, so the GOENV file of the decoy home would not apply")
	}
	const (
		// Flipping the check of dir makes TestSave write into the home directory.
		pathFlip = "store.go:Path:COND_NEGATE:1"
		marker   = "go-mutants-homebound-marker"
	)
	tests := []struct {
		name   string
		args   []string
		config string
		// written says whether the tests write into the decoy home.
		written bool
	}{
		{name: "an empty home by default", args: []string{"run", "--id", pathFlip}},
		{name: "the home kept by the flag", args: []string{"run", "--id", pathFlip, "--keep-home"}, written: true},
		{name: "the home kept by the configuration", args: []string{"run", "--id", pathFlip}, config: "keep_home = true\n", written: true},
	}
	settings := realGoSettings(t)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "homebound", dir)
			writeConfig(t, dir, tt.config)
			decoy := t.TempDir()
			// The tests only build with the tag, so they pass only where the go command reads this GOENV file.
			addFiles(t, decoy, map[string]string{filepath.Join(".config", "go", "env"): "GOFLAGS=-tags=homebound\n"})

			p := start(t, launch{
				dir:  dir,
				args: slices.Concat(tt.args, []string{"--json"}),
				env:  slices.Concat(settings, homeVariables(decoy)),
			})
			got := readOutcome(t, exitCode(<-p.exited), p.stdout.String(), p.stderr.String())

			got.check(t, report.ExitClean, map[string]verdict{pathFlip: killed})
			for _, path := range []string{filepath.Join(decoy, marker), filepath.Join(decoy, ".config", marker)} {
				if written := exists(t, path); written != tt.written {
					t.Errorf("%s written: %t, want %t", path, written, tt.written)
				}
			}
		})
	}
}

func TestBuildCache(t *testing.T) {
	const (
		twice = "doubler.go:Twice:ARITH:1"
		// Counting n up never reaches 0, so the test binary hangs.
		hanging = "doubler.go:Countdown:INCDEC:1"
	)
	tests := []struct {
		name   string
		args   []string
		config string
		// changed makes the module a repository whose working tree changes the line of Twice.
		changed bool
		// interrupted interrupts the tool once the test binary of a mutant runs.
		interrupted bool
		want        map[string]verdict
		// private says whether the go tests use a build cache of their own rather than the user's.
		private bool
		// warned says whether stderr warns that what the baseline left in the cache exceeds the limit.
		warned bool
	}{
		{name: "all by default", args: []string{"all", "--mutators", "arith"}, want: map[string]verdict{twice: killed}, private: true},
		{
			name:        "a limit below what the baseline leaves, interrupted",
			args:        []string{"all", "--mutators", "incdec", "--cache-limit", "1", "--timeout", longTimeout},
			interrupted: true,
			private:     true,
			warned:      true,
		},
		{name: "all without a limit", args: []string{"all", "--mutators", "arith", "--cache-limit", "0"}, want: map[string]verdict{twice: killed}},
		{
			name:   "all without a limit in the configuration",
			args:   []string{"all", "--mutators", "arith"},
			config: `cache_limit = "0"` + "\n",
			want:   map[string]verdict{twice: killed},
		},
		{name: "diff by default", args: []string{"diff", "--mutators", "arith"}, changed: true, want: map[string]verdict{twice: killed}},
	}
	settings := realGoSettings(t)
	var userCache string
	for _, s := range settings {
		if value, ok := strings.CutPrefix(s, "GOCACHE="); ok {
			userCache = value
		}
	}
	warning := regexp.MustCompile(`go-mutants: warning: .* [0-9.]+[KMG]iB .* 1B[;,. ]`)
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "doubler", dir)
			writeConfig(t, dir, tt.config)
			if tt.changed {
				git(t, dir, "init", "--quiet")
				git(t, dir, "add", "--all")
				git(t, dir, "commit", "--quiet", "--message", "base")
				rewrite(t, filepath.Join(dir, "doubler.go"), "n * 2", "2 * n")
			}
			caches := t.TempDir()

			p := start(t, launch{
				dir:  dir,
				args: slices.Concat(tt.args, []string{"--json"}),
				env:  slices.Concat(settings, []string{"XDG_CACHE_HOME=" + caches}),
			})
			if tt.interrupted {
				p.awaitTestRuns(t, longTimeoutFlag, 1)
				if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
					t.Fatal(err)
				}
			}
			var code int
			select {
			case err := <-p.exited:
				code = exitCode(err)
			case <-time.After(startDeadline):
				t.Fatalf("the tool still runs after %s", startDeadline)
			}

			got := readOutcome(t, code, p.stdout.String(), p.stderr.String())
			if !tt.interrupted {
				got.check(t, report.ExitClean, tt.want)
			} else if got.code != report.ExitUnmeasurable || got.verdicts[hanging].status != mutant.StatusPending {
				t.Errorf("exit %d, %s %v; want 2 and the hanging mutant PENDING\n%s",
					got.code, hanging, got.verdicts[hanging], got.stderr)
			}
			if warned := warning.MatchString(got.stderr); warned != tt.warned {
				t.Errorf("stderr warns about the limit: %t, want %t\n%s", warned, tt.warned, got.stderr)
			}
			checkCaches(t, filepath.Join(dir, "caches.log"), cacheWant{user: userCache, private: tt.private, below: caches})
		})
	}
}

// cacheWant is the build cache that every test binary of a run should have seen.
type cacheWant struct {
	user string
	// private says whether it is a cache of the run's own below the go-mutants directory in below, rather than user.
	private bool
	below   string
}

// checkCaches reads the build caches that the test binaries of a finished run logged, one per run, and checks
// that every one was the cache want names; a private cache must be gone, with nothing else left below it.
func checkCaches(t *testing.T, logged string, want cacheWant) {
	t.Helper()
	data, err := os.ReadFile(logged)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(data))
	// The baseline and at least one mutant.
	if len(lines) < 2 {
		t.Fatalf("%d test binary runs logged their cache, want at least 2", len(lines))
	}
	ours := filepath.Join(want.below, "go-mutants") + string(filepath.Separator)
	for _, cache := range lines {
		if want.private && (!strings.HasPrefix(cache, ours) || exists(t, cache)) {
			t.Errorf("a test binary used the build cache %s, want one below %s that is gone after the run", cache, ours)
		}
		if !want.private && cache != want.user {
			t.Errorf("a test binary used the build cache %s, want the user's %s", cache, want.user)
		}
	}
	if !want.private {
		return
	}
	entries, err := os.ReadDir(ours)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		if entry.IsDir() {
			t.Errorf("%s is left in %s", entry.Name(), ours)
		}
	}
}
