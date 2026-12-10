package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/report"
)

// addFiles writes files, keyed by slash-separated path relative to dir, creating their directories.
func addFiles(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, content := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		writeFile(t, path, content)
	}
}

func TestDiffLoadsOnlyChangedPackages(t *testing.T) {
	t.Parallel()
	repo, module := gitModule(t, addLine)
	addFiles(t, module, map[string]string{
		"broken/broken.go":         "package broken\n\nvar count int = \"three\"\n",
		"stock/retired.go":         "package stock\n\nconst retired = true\n",
		"stock/legacy.go":          "//go:build ignore\n\npackage stock\n\nfunc legacy() int { return 1 }\n",
		"stock/testdata/sample.go": "package sample\n\nfunc Rows() int { return 1 }\n",
	})
	git(t, repo, "add", "--all")
	git(t, repo, "commit", "--quiet", "--message", "more files")
	restore(t, module, addLine)
	if err := os.Remove(filepath.Join(module, "stock", "retired.go")); err != nil {
		t.Fatal(err)
	}
	rewrite(t, filepath.Join(module, "stock", "legacy.go"), "return 1", "return 2")
	rewrite(t, filepath.Join(module, "stock", "testdata", "sample.go"), "return 1", "return 2")

	runJSON(t, module, "diff", "--timeout", shortTimeout).
		check(t, report.ExitGaps, pick(inventoryVerdicts, ids(addLineV...)))

	if code, stdout, stderr := runText(t, module, "diff", "./cmd/..."); code != report.ExitClean ||
		!strings.Contains(stdout, "nothing to mutate") {
		t.Errorf("diff ./cmd/...: exit %d, stdout %q, stderr %q; want 0 and nothing to mutate, as no changed file is there",
			code, stdout, stderr)
	}

	if code, stdout, stderr := runText(t, module, "all", "--list"); code != report.ExitUnmeasurable || stdout != "" ||
		!strings.Contains(stderr, "broken/broken.go") {
		t.Errorf("all: exit %d, stdout %q, stderr %q; want 2 and the file that does not compile on stderr", code, stdout, stderr)
	}
	if code, stdout, stderr := runText(t, module, "diff", "./warehouse"); code != report.ExitUnmeasurable || stdout != "" ||
		!strings.Contains(stderr, "warehouse") {
		t.Errorf("diff ./warehouse: exit %d, stdout %q, stderr %q; want 2 and the missing directory on stderr", code, stdout, stderr)
	}
}

func TestStaged(t *testing.T) {
	t.Run("every changed file changed again in the working tree", func(t *testing.T) {
		t.Parallel()
		repo, module := gitModule(t, addLine)
		restore(t, module, addLine)
		git(t, repo, "add", "--all")
		rewrite(t, filepath.Join(module, "stock", "stock.go"), "in a warehouse", "per warehouse")

		code, stdout, stderr := runText(t, module, "diff", "--staged")
		if code != report.ExitUnmeasurable || stdout != "" || !strings.Contains(stderr, "nothing was measured") {
			t.Errorf("exit %d, stdout %q, stderr %q; want 2 and only the reason on stderr", code, stdout, stderr)
		}
	})
	t.Run("every changed file removed from the working tree", func(t *testing.T) {
		t.Parallel()
		const onlyFile = "depot/depot.go"
		removals := []struct {
			name, removed, pattern string
		}{
			{"one file of a package", addLine.file, "./stock"},
			{"the only Go file of a package", onlyFile, "./depot"},
			{"the directory of a package", "depot", "./depot"},
		}
		for _, tt := range removals {
			t.Run(tt.name, func(t *testing.T) {
				t.Parallel()
				repo, module := gitModule(t, addLine)
				restore(t, module, addLine)
				addFiles(t, module, map[string]string{
					onlyFile:           "package depot\n\nfunc Bays() int { return 4 }\n",
					"depot/README.txt": "bays\n",
				})
				git(t, repo, "add", "--all")
				if err := os.RemoveAll(filepath.Join(module, filepath.FromSlash(tt.removed))); err != nil {
					t.Fatal(err)
				}

				code, stdout, stderr := runText(t, module, "diff", "--staged", tt.pattern)
				if code != report.ExitUnmeasurable || stdout != "" || !strings.Contains(stderr, "nothing was measured") {
					t.Errorf("exit %d, stdout %q, stderr %q; want 2 and only the reason on stderr", code, stdout, stderr)
				}
			})
		}
	})
	t.Run("test files that are not staged as they run", func(t *testing.T) {
		t.Parallel()
		repo, module := gitModule(t, swLine)
		restore(t, module, swLine)
		git(t, repo, "add", "--all")
		const (
			changedTest   = "stock/stock_test.go"
			untrackedTest = "stock/fresh_test.go"
			// The staged change is in stock, so the tests of cmd/stockctl judge no mutant.
			unrelatedTest = "cmd/stockctl/main_test.go"
		)
		rewrite(t, filepath.Join(module, changedTest), "want SKU bolt with quantity 12", "want the bolt")
		rewrite(t, filepath.Join(module, addLine.file), "in a warehouse", "per warehouse")
		addFiles(t, module, map[string]string{untrackedTest: "package stock\n", unrelatedTest: "package main\n"})

		got := runJSON(t, module, "diff", "--staged", "--timeout", shortTimeout)
		got.check(t, report.ExitGaps, pick(inventoryVerdicts, ids("stock/labels.go:_:FIELD_DROP:2")))
		got.checkWarnings(t, []string{changedTest, untrackedTest}, []string{unrelatedTest, addLine.file})
	})
}

func TestWorkspaceRoot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFixture(t, "greeter", filepath.Join(dir, "greeter"))
	addFiles(t, dir, map[string]string{"go.work": "go 1.24\n\nuse ./greeter\n"})

	code, stdout, stderr := runText(t, dir, "all")
	if code != report.ExitUnmeasurable || stdout != "" ||
		!strings.Contains(stderr, filepath.Join(dir, "go.work")) ||
		!strings.Contains(stderr, "run go-mutants inside one of the workspace's modules") {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2 and the workspace named on stderr", code, stdout, stderr)
	}
}
