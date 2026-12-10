package app

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/report"
)

// shortTimeout bounds the test binary of every fixture mutant; the fixtures' own tests finish in milliseconds.
const shortTimeout = "3s"

type verdict struct {
	status mutant.Status
	hint   mutant.Hint
}

var (
	killed    = verdict{status: mutant.StatusKilled}
	lived     = verdict{status: mutant.StatusLived}
	livedOut  = verdict{status: mutant.StatusLived, hint: mutant.HintOutput}
	timedOut  = verdict{status: mutant.StatusTimedOut}
	uncovered = verdict{status: mutant.StatusNotCovered}
)

// inventoryVerdicts is every mutant of testdata/inventory with the verdict its tests deserve.
var inventoryVerdicts = map[string]verdict{
	// TestAdd panics on the nil map.
	"stock/stock.go:NewStore:FIELD_DROP:1": killed,
	// TestAdd checks SKU and Quantity but never Name.
	"stock/stock.go:Store.Add:FIELD_DROP:1": killed,
	"stock/stock.go:Store.Add:FIELD_DROP:2": lived,
	"stock/stock.go:Store.Add:FIELD_DROP:3": killed,
	// TestRestockUnknownSKU dereferences the nil item.
	"stock/stock.go:Store.Restock:ERROR_BRANCH_SKIP:1": killed,
	// Needs `_ = entry`; nobody reads History.
	"stock/stock.go:Store.Restock:CALL_DROP:1": lived,
	// Needs the blank "log" import; nobody reads the log.
	"stock/stock.go:Store.Restock:CALL_DROP:2": livedOut,
	// InStock is only asked about a known SKU.
	"stock/stock.go:Store.InStock:ERROR_BRANCH_SKIP:1": lived,
	"stock/stock.go:Store.InStock:RETURN_BOOL_FLIP:1":  lived,
	// Needs the blank "slices" import; TestSortedSKUs gets the input order back.
	"stock/stock.go:SortedSKUs:CALL_DROP:1": killed,
	// empty never turns true, so TestDrain loops; TestInStock only sees a non-empty item first.
	"stock/stock.go:Item.empty:RETURN_BOOL_FLIP:1": timedOut,
	// TestInStock sees a full item reported empty.
	"stock/stock.go:Item.empty:RETURN_BOOL_FLIP:2": killed,
	// TestLabel asks for "hw" only.
	"stock/labels.go:_:FIELD_DROP:1": killed,
	"stock/labels.go:_:FIELD_DROP:2": lived,
	// cmd/stockctl has no tests.
	"cmd/stockctl/main.go:main:CALL_DROP:1": uncovered,
	"cmd/stockctl/main.go:main:CALL_DROP:2": {status: mutant.StatusNotCovered, hint: mutant.HintOutput},
}

func pick(all map[string]verdict, keep func(id string) bool) map[string]verdict {
	picked := map[string]verdict{}
	for id, v := range all {
		if keep(id) {
			picked[id] = v
		}
	}
	return picked
}

func ids(names ...string) func(string) bool {
	return func(id string) bool {
		for _, name := range names {
			if id == name {
				return true
			}
		}
		return false
	}
}

type outcome struct {
	code     int
	verdicts map[string]verdict
	stdout   string
	stderr   string
}

// runJSON runs the tool with --json from dir and collects the verdict of every reported mutant.
func runJSON(t *testing.T, dir string, args ...string) outcome {
	t.Helper()
	var stdout, stderr strings.Builder
	args = append(args[:1:1], append([]string{"--json"}, args[1:]...)...)
	code := run(t.Context(), invocation{dir: dir, args: args, stdout: &stdout, stderr: &stderr})
	got := outcome{code: code, verdicts: map[string]verdict{}, stdout: stdout.String(), stderr: stderr.String()}
	scanner := bufio.NewScanner(strings.NewReader(got.stdout))
	for scanner.Scan() {
		var line struct {
			ID     string
			Status mutant.Status
			Hint   *mutant.Hint
		}
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("stdout line %q: %v", scanner.Text(), err)
		}
		v := verdict{status: line.Status}
		if line.Hint != nil {
			v.hint = *line.Hint
		}
		if _, dup := got.verdicts[line.ID]; dup {
			t.Errorf("%s reported twice", line.ID)
		}
		got.verdicts[line.ID] = v
	}
	return got
}

func (o outcome) check(t *testing.T, wantCode int, want map[string]verdict) {
	t.Helper()
	if o.code != wantCode {
		t.Errorf("exit code %d, want %d\nstderr:\n%s", o.code, wantCode, o.stderr)
	}
	for id, w := range want {
		if g, ok := o.verdicts[id]; !ok {
			t.Errorf("%s: missing, want %v", id, w)
		} else if g != w {
			t.Errorf("%s: got %v, want %v", id, g, w)
		}
	}
	for id, g := range o.verdicts {
		if _, ok := want[id]; !ok {
			t.Errorf("%s: unexpected, got %v", id, g)
		}
	}
}

func copyFixture(t *testing.T, name, dst string) {
	t.Helper()
	if err := os.CopyFS(dst, os.DirFS(filepath.Join("testdata", name))); err != nil {
		t.Fatal(err)
	}
}

func TestAll(t *testing.T) {
	tests := []struct {
		name     string
		fixture  string
		args     []string
		wantCode int
		want     map[string]verdict
	}{
		{
			name:     "every kind",
			fixture:  "inventory",
			args:     []string{"all", "-j", "4", "--timeout", shortTimeout},
			wantCode: report.ExitGaps,
			want:     inventoryVerdicts,
		},
		{
			name:     "selected kinds keep their IDs",
			fixture:  "inventory",
			args:     []string{"all", "-j", "4", "--timeout", shortTimeout, "--mutators", "return-flip,field-drop"},
			wantCode: report.ExitGaps,
			want: pick(inventoryVerdicts, func(id string) bool {
				return strings.Contains(id, ":RETURN_BOOL_FLIP:") || strings.Contains(id, ":FIELD_DROP:")
			}),
		},
		{
			name:     "package pattern",
			fixture:  "inventory",
			args:     []string{"all", "./cmd/..."},
			wantCode: report.ExitGaps,
			want: pick(inventoryVerdicts, func(id string) bool {
				return strings.HasPrefix(id, "cmd/")
			}),
		},
		{
			name:     "output survivor alone",
			fixture:  "greeter",
			args:     []string{"all"},
			wantCode: report.ExitClean,
			want: map[string]verdict{
				"greet.go:IsBlank:RETURN_BOOL_FLIP:1": killed,
				"greet.go:IsBlank:RETURN_BOOL_FLIP:2": killed,
				"greet.go:Welcome:CALL_DROP:1":        livedOut,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, tt.fixture, dir)
			runJSON(t, dir, tt.args...).check(t, tt.wantCode, tt.want)
		})
	}
}

func TestFailingBaseline(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFixture(t, "ledger", dir)
	got := runJSON(t, dir, "all")
	if got.code != report.ExitUnmeasurable || got.stdout != "" || !strings.Contains(got.stderr, "Balance = 70, want 60") {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2, no results and the failing test on stderr",
			got.code, got.stdout, got.stderr)
	}
}

// edit is a replacement that turns a fixture file into its content at the base commit.
type edit struct {
	file, fixture, base string
}

var (
	addLine  = edit{"stock/stock.go", "&Item{SKU: sku, Name: name, Quantity: qty}", "&Item{SKU: sku, Quantity: qty}"}
	swLine   = edit{"stock/labels.go", `"sw": "Software",`, `"sw": "Soft",`}
	addLineV = []string{
		"stock/stock.go:Store.Add:FIELD_DROP:1",
		"stock/stock.go:Store.Add:FIELD_DROP:2",
		"stock/stock.go:Store.Add:FIELD_DROP:3",
	}
)

// gitModule copies the inventory fixture into a subdirectory of a new repository whose first commit has edits
// applied, and returns the repository root and the module directory. The working tree holds the base content.
func gitModule(t *testing.T, edits ...edit) (string, string) {
	t.Helper()
	repo := t.TempDir()
	module := filepath.Join(repo, "services", "inventory")
	copyFixture(t, "inventory", module)
	for _, e := range edits {
		rewrite(t, filepath.Join(module, e.file), e.fixture, e.base)
	}
	git(t, repo, "init", "--quiet")
	git(t, repo, "add", "--all")
	git(t, repo, "commit", "--quiet", "--message", "base")
	return repo, module
}

func rewrite(t *testing.T, path, old, new string) {
	t.Helper()
	src, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(src), old) != 1 {
		t.Fatalf("%s does not hold %q exactly once", path, old)
	}
	if err := os.WriteFile(path, []byte(strings.Replace(string(src), old, new, 1)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func restore(t *testing.T, module string, e edit) {
	t.Helper()
	rewrite(t, filepath.Join(module, e.file), e.base, e.fixture)
}

func git(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=fixture", "GIT_AUTHOR_EMAIL=fixture@example.com",
		"GIT_COMMITTER_NAME=fixture", "GIT_COMMITTER_EMAIL=fixture@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

func TestDiff(t *testing.T) {
	t.Run("working tree against HEAD and an older base", func(t *testing.T) {
		t.Parallel()
		repo, module := gitModule(t, addLine, swLine)
		restore(t, module, swLine)
		git(t, repo, "commit", "--quiet", "--all", "--message", "labels")
		restore(t, module, addLine)

		runJSON(t, module, "diff", "--timeout", shortTimeout).
			check(t, report.ExitGaps, pick(inventoryVerdicts, ids(addLineV...)))
		runJSON(t, module, "diff", "--base", "HEAD~1", "--timeout", shortTimeout).
			check(t, report.ExitGaps, pick(inventoryVerdicts, ids(append(addLineV, "stock/labels.go:_:FIELD_DROP:2")...)))
	})
	t.Run("staged skips files changed again in the working tree", func(t *testing.T) {
		t.Parallel()
		repo, module := gitModule(t, addLine, swLine)
		restore(t, module, addLine)
		restore(t, module, swLine)
		git(t, repo, "add", "--all")
		stock := filepath.Join(module, "stock", "stock.go")
		rewrite(t, stock, "in a warehouse", "per warehouse")

		got := runJSON(t, module, "diff", "--staged", "--timeout", shortTimeout)
		got.check(t, report.ExitGaps, pick(inventoryVerdicts, ids("stock/labels.go:_:FIELD_DROP:2")))
		if !strings.Contains(got.stderr, "skipping stock/stock.go") {
			t.Errorf("stderr %q does not warn about skipping stock/stock.go", got.stderr)
		}
	})
}

func TestNothingToMutate(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFixture(t, "greeter", dir)
	var stdout, stderr strings.Builder
	code := run(t.Context(), invocation{dir: dir, args: []string{"all", "--mutators", "none"}, stdout: &stdout, stderr: &stderr})
	if code != report.ExitClean || strings.Count(stdout.String(), "\n") != 1 || !strings.Contains(stdout.String(), "nothing to mutate") {
		t.Errorf("exit %d, stdout %q; want 0 and one line saying there is nothing to mutate", code, stdout.String())
	}
}

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, "greeter", dir)
	tests := map[string][]string{
		"no subcommand":      nil,
		"unknown subcommand": {"mutate"},
		"unknown flag":       {"all", "--patch", "p.jsonl"},
		"base with staged":   {"diff", "--base", "HEAD", "--staged"},
		"base on all":        {"all", "--base", "HEAD"},
		"zero workers":       {"all", "-j", "0"},
		"negative timeout":   {"all", "--timeout", "-1s"},
		"unknown mutator":    {"all", "--mutators", "no-such-kind"},
		"unloadable pattern": {"all", "./no-such-dir"},
		"diff outside git":   {"diff"},
	}
	for name, args := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			code := run(t.Context(), invocation{dir: dir, args: args, stdout: &stdout, stderr: &stderr})
			if code != report.ExitUnmeasurable || stdout.Len() > 0 || stderr.Len() == 0 {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2 with only a message on stderr", code, stdout.String(), stderr.String())
			}
		})
	}
}
