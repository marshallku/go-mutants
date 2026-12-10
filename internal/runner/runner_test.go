package runner_test

import (
	"errors"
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
	}
	var mutants []mutant.Mutant
	for _, tt := range tests {
		mutants = append(mutants, tt.mutant)
	}

	baseline, err := runner.RunBaseline(t.Context(), runner.Suite{Root: root, Packages: []string{calcPkg, plainPkg}})
	if err != nil {
		t.Fatalf("RunBaseline: %v", err)
	}
	results := runner.Run(t.Context(), runner.Config{
		Root:     root,
		Workers:  3,
		Timeout:  mutantTimeout,
		Baseline: baseline,
	}, mutants)

	if len(results) != len(tests) {
		t.Fatalf("Run returned %d results, want %d", len(results), len(tests))
	}
	for i, tt := range tests {
		got := results[i]
		if got.Mutant.ID != tt.mutant.ID {
			t.Errorf("result %d is for %s, want %s", i, got.Mutant.ID, tt.mutant.ID)
		}
		if got.Status != tt.want {
			t.Errorf("%s: status %s (%s), want %s", tt.mutant.ID, got.Status, got.Detail, tt.want)
		}
		wantTests := []string{"./calc"}
		if tt.want == mutant.StatusNotCovered {
			wantTests = nil
		}
		if !slices.Equal(got.Tests, wantTests) {
			t.Errorf("%s: Tests = %q, want %q", tt.mutant.ID, got.Tests, wantTests)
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
