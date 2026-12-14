package runner_test

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/runner"
	"github.com/marshallku/go-mutants/internal/testmod"
)

const (
	calcPkg   = testmod.ModulePath + "/calc"
	plainPkg  = testmod.ModulePath + "/plain"
	calcSrc   = "package calc\n\nfunc Add(a, b int) int {\n\treturn a + b\n}\n"
	plainSrc  = "package plain\n\nfunc One() int { return 1 }\n"
	calcTests = `package calc

import "testing"

func TestAdd(t *testing.T) {
	if got := Add(2, 3); got != 5 {
		t.Errorf("Add(2, 3) = %d, want 5", got)
	}
}
`
	mutantTimeout = 2 * time.Second
	// derivedTimeoutBound is far above the timeout derived from a baseline of milliseconds and far below the
	// deadline of a go process that runs its test binary without a timeout.
	derivedTimeoutBound = time.Minute
)

func calcModule(t *testing.T) string {
	t.Helper()
	return testmod.Write(t, map[string]string{
		"calc/calc.go":      calcSrc,
		"calc/calc_test.go": calcTests,
		"plain/plain.go":    plainSrc,
	})
}

type sourceFile struct {
	root, rel, pkg, src string
}

// replacing builds a mutant that replaces the first occurrence of old in the file with new.
func (f sourceFile) replacing(t *testing.T, old, new string) mutant.Mutant {
	t.Helper()
	start := strings.Index(f.src, old)
	if start < 0 {
		t.Fatalf("%q is not in %s", old, f.rel)
	}
	return mutant.Mutant{
		ID:    f.rel + ":" + old + "->" + new,
		File:  f.rel,
		Abs:   filepath.Join(f.root, filepath.FromSlash(f.rel)),
		Pkg:   f.pkg,
		Edits: []mutant.Edit{{Start: start, End: start + len(old), New: new}},
	}
}

func TestRun(t *testing.T) {
	root := calcModule(t)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)
	calc := sourceFile{root, "calc/calc.go", calcPkg, calcSrc}
	plain := sourceFile{root, "plain/plain.go", plainPkg, plainSrc}
	unreadable := calc.replacing(t, "a + b", "a * b")
	unreadable.Abs = filepath.Join(root, "calc", "gone.go")
	overrunning := calc.replacing(t, "a + b", "a / b")
	overrunning.Edits = []mutant.Edit{{Start: 0, End: len(calcSrc) + 1}}
	tests := []struct {
		mutant mutant.Mutant
		want   mutant.Status
	}{
		{calc.replacing(t, "a + b", "b + a"), mutant.StatusLived},
		{calc.replacing(t, "a + b", "a - b"), mutant.StatusKilled},
		{calc.replacing(t, "return a + b", `panic("boom")`), mutant.StatusKilled},
		// go vet rejects the comparison of a function with nil; the tests still pass.
		{calc.replacing(t, "return a + b", "if Add == nil {\n\t\treturn 0\n\t}\n\treturn a + b"), mutant.StatusLived},
		{calc.replacing(t, "func Add", "func Sum"), mutant.StatusNotViable},
		{calc.replacing(t, "return a + b", "for {\n\t}"), mutant.StatusTimedOut},
		{plain.replacing(t, "return 1", "return 2"), mutant.StatusNotCovered},
		{unreadable, mutant.StatusError},
		{overrunning, mutant.StatusError},
	}
	var mutants []mutant.Mutant
	for _, tt := range tests {
		mutants = append(mutants, tt.mutant)
	}

	baseline, err := runner.RunBaseline(t.Context(), runner.Suite{Root: root, Packages: []string{calcPkg, plainPkg}})
	if err != nil {
		t.Fatalf("RunBaseline: %v", err)
	}
	if elapsed := baseline[calcPkg].Elapsed; elapsed <= 0 {
		t.Errorf("baseline of %s took %s, want the time its test binary ran", calcPkg, elapsed)
	}
	done := 0
	results := runner.Run(t.Context(), runner.Config{
		Root:     root,
		Workers:  3,
		Baseline: baseline,
		Done:     func() { done++ },
	}, mutants)

	if len(results) != len(tests) || done != len(tests) {
		t.Fatalf("Run returned %d results and called Done %d times, want %d", len(results), done, len(tests))
	}
	for i, tt := range tests {
		got := results[i]
		if got.Mutant.ID != tt.mutant.ID {
			t.Errorf("result %d is for %s, want %s", i, got.Mutant.ID, tt.mutant.ID)
		}
		if got.Status != tt.want {
			t.Errorf("%s: status %s (%s), want %s", tt.mutant.ID, got.Status, got.Detail, tt.want)
		}
		if tt.want == mutant.StatusError && got.Detail == "" {
			t.Errorf("%s: ERROR without the reason", tt.mutant.ID)
		}
		if (got.Failure != "") != (tt.want == mutant.StatusKilled) {
			t.Errorf("%s: %s with the failure %q, want one for KILLED only", tt.mutant.ID, got.Status, got.Failure)
		}
		wantTests := []string{"./calc"}
		if tt.want == mutant.StatusNotCovered {
			wantTests = nil
		}
		if !slices.Equal(got.Tests, wantTests) {
			t.Errorf("%s: Tests = %q, want %q", tt.mutant.ID, got.Tests, wantTests)
		}
		if tt.want == mutant.StatusTimedOut && got.Elapsed >= derivedTimeoutBound {
			t.Errorf("%s: timed out after %s, want the timeout derived from a baseline of milliseconds", tt.mutant.ID, got.Elapsed)
		}
	}

	if src, err := os.ReadFile(filepath.Join(root, "calc", "calc.go")); err != nil || string(src) != calcSrc {
		t.Errorf("calc.go after the runs = %q (%v), want it unchanged", src, err)
	}
	leftovers, err := filepath.Glob(filepath.Join(temp, "go-mutants-*"))
	if err != nil || len(leftovers) > 0 {
		t.Errorf("temporary directories left behind: %v (%v)", leftovers, err)
	}
}

// scratchTests leave a temporary directory behind and record it, with the one the testing package gives them, in
// where.txt of the package directory.
const scratchTests = `package calc

import (
	"os"
	"testing"
)

func TestScratch(t *testing.T) {
	left, err := os.MkdirTemp("", "scratch-*")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("where.txt", []byte(left+"\n"+t.TempDir()+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}
`

func TestTestBinariesKeepTemporaryFilesInTempDir(t *testing.T) {
	root := testmod.Write(t, map[string]string{"calc/calc.go": calcSrc, "calc/calc_test.go": scratchTests})
	temp := t.TempDir()
	checkScratch := func(run string) {
		t.Helper()
		recorded, err := os.ReadFile(filepath.Join(root, "calc", "where.txt"))
		if err != nil {
			t.Fatal(err)
		}
		dirs := strings.Split(strings.TrimSuffix(string(recorded), "\n"), "\n")
		if len(dirs) != 2 {
			t.Fatalf("where.txt after %s holds %q, want two directories", run, recorded)
		}
		for _, dir := range dirs {
			t.Cleanup(func() { os.RemoveAll(dir) })
			if !strings.HasPrefix(dir, temp+string(filepath.Separator)) {
				t.Errorf("the test binary of %s used %s, want a directory below %s", run, dir, temp)
			}
			if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("%s is still there after %s (%v)", dir, run, err)
			}
		}
	}

	baseline, err := runner.RunBaseline(t.Context(), runner.Suite{Root: root, TempDir: temp, Packages: []string{calcPkg}})
	if err != nil {
		t.Fatalf("RunBaseline: %v", err)
	}
	checkScratch("the baseline")

	m := sourceFile{root, "calc/calc.go", calcPkg, calcSrc}.replacing(t, "a + b", "b + a")
	got := runner.Run(t.Context(), runner.Config{Root: root, TempDir: temp, Timeout: mutantTimeout, Baseline: baseline},
		[]mutant.Mutant{m})[0]
	if got.Status != mutant.StatusLived {
		t.Fatalf("status %s (%s), want LIVED", got.Status, got.Detail)
	}
	checkScratch("the mutant run")
}

func TestRunWithoutGo(t *testing.T) {
	root := calcModule(t)
	t.Setenv("PATH", "")
	m := sourceFile{root, "calc/calc.go", calcPkg, calcSrc}.replacing(t, "a + b", "a - b")

	results := runner.Run(t.Context(), runner.Config{
		Root:     root,
		Timeout:  mutantTimeout,
		Baseline: map[string]runner.Baseline{calcPkg: {HasTests: true}},
	}, []mutant.Mutant{m})

	if got := results[0]; got.Status != mutant.StatusError || !strings.Contains(got.Detail, "executable file not found") {
		t.Errorf("status %s (%q), want ERROR because go cannot be found", got.Status, got.Detail)
	}
}

func TestRunBaselineFailures(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		withoutGo bool
		check     func(error) bool
	}{
		{
			name:  "failing test",
			files: map[string]string{"calc/calc.go": strings.Replace(calcSrc, "a + b", "a * b", 1), "calc/calc_test.go": calcTests},
			check: func(err error) bool { return strings.Contains(err.Error(), "Add(2, 3) = 6, want 5") },
		},
		{
			name:  "build failure",
			files: map[string]string{"calc/calc.go": strings.Replace(calcSrc, "a + b", "a + c", 1), "calc/calc_test.go": calcTests},
			check: func(err error) bool { return strings.Contains(err.Error(), "undefined: c") },
		},
		{
			name: "failing test after 64 MiB of output",
			files: map[string]string{
				"calc/calc.go":      strings.NewReplacer("package flood", "package calc", "return 1\n", "return 65536\n").Replace(floodSrc),
				"calc/calc_test.go": strings.Replace(floodTests, "package flood", "package calc", 1),
			},
			check: func(err error) bool {
				return strings.Contains(err.Error(), "[earlier output dropped]") &&
					strings.Contains(err.Error(), "printed 65536 lines of 1023 bytes") && len(err.Error()) < 1<<20
			},
		},
		{
			name:      "go not executable",
			files:     map[string]string{"calc/calc.go": calcSrc, "calc/calc_test.go": calcTests},
			withoutGo: true,
			check:     func(err error) bool { return errors.Is(err, exec.ErrNotFound) },
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := testmod.Write(t, tt.files)
			if tt.withoutGo {
				t.Setenv("PATH", "")
			}
			baseline, err := runner.RunBaseline(t.Context(), runner.Suite{Root: root, Packages: []string{calcPkg}})
			if err == nil || !tt.check(err) {
				t.Errorf("RunBaseline = %v, %v; want the %s reported", baseline, err, tt.name)
			}
		})
	}
}
