package app

import (
	"cmp"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/report"
)

func TestRunByID(t *testing.T) {
	const (
		survivor = "stock/stock.go:Store.Add:FIELD_DROP:2"
		caught   = "stock/stock.go:Store.Add:FIELD_DROP:1"
		// Nobody reads the restock log.
		logged = "stock/stock.go:Store.Restock:CALL_DROP:2"
	)
	tests := []struct {
		name     string
		config   string
		args     []string
		wantCode int
		want     map[string]verdict
	}{
		{
			name:     "a suppressed survivor still runs",
			config:   skipEntry(survivor),
			args:     []string{"run", "--id", survivor},
			wantCode: report.ExitGaps,
			want:     map[string]verdict{survivor: lived},
		},
		{
			name:     "an output survivor is a gap under output = gap",
			config:   `output = "gap"`,
			args:     []string{"run", "--id", logged},
			wantCode: report.ExitGaps,
			want:     map[string]verdict{logged: livedOut},
		},
		{
			name:     "killed",
			args:     []string{"run", "-j", "1", "--id", caught},
			wantCode: report.ExitClean,
			want:     map[string]verdict{caught: killed},
		},
		{
			name:     "patch",
			args:     []string{"run", "--id", nameFromSKUID, "--patch", patchFile},
			wantCode: report.ExitGaps,
			want:     map[string]verdict{nameFromSKUID: {status: mutant.StatusLived, why: nameFromSKU.Why}},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "inventory", dir)
			writeConfig(t, dir, tt.config)
			writePatches(t, dir, nameFromSKU, swapped)
			runJSON(t, dir, tt.args...).check(t, tt.wantCode, tt.want)
		})
	}
}

// countRuns makes every run of the test binary of stock add a line to runs.log in the package directory.
const countRuns = `package stock

import (
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	log, err := os.OpenFile("runs.log", os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		panic(err)
	}
	if _, err := log.WriteString("run\n"); err != nil {
		panic(err)
	}
	log.Close()
	os.Exit(m.Run())
}
`

func TestRunSeveralIDs(t *testing.T) {
	t.Parallel()
	const (
		survivor = "stock/stock.go:Store.Add:FIELD_DROP:2"
		caught   = "stock/stock.go:Store.Add:FIELD_DROP:1"
	)
	dir := t.TempDir()
	copyFixture(t, "inventory", dir)
	addFiles(t, dir, map[string]string{"stock/runs_test.go": countRuns})

	got := runJSON(t, dir, "run", "--id", survivor, "--id", caught, "--id", survivor, "-j", "2")

	got.check(t, report.ExitGaps, map[string]verdict{survivor: lived, caught: killed})
	if !strings.HasPrefix(got.stdout, `{"id":"`+caught+`"`) {
		t.Errorf("stdout:\n%s\nwant one report, sorted as that of the other subcommands, with %s first", got.stdout, caught)
	}
	runs, err := os.ReadFile(filepath.Join(dir, "stock", "runs.log"))
	if err != nil {
		t.Fatal(err)
	}
	if got := strings.Count(string(runs), "\n"); got != 3 {
		t.Errorf("the test binary ran %d times, want 3: one baseline and each of the two mutants once", got)
	}
}

func TestRunByIDCoverage(t *testing.T) {
	const (
		// No test calls History.
		uncalled = "stock/stock.go:Store.History:RETURN_ZERO:1"
		// cmd/stockctl has no tests.
		untested = "cmd/stockctl/main.go:main:CALL_DROP:1"
		// The only test asks for an urgent job, so the statement after the early return never runs. Its line
		// starts with white space that no coverage block spans.
		unslept = "pacer.go:Wait:CALL_DROP:1"
	)
	tests := []struct {
		name       string
		fixture    string
		args       []string
		id         string
		want       verdict
		wantDetail string
		// ran tells whether go test ran the mutant, which takes time.
		ran bool
	}{
		{
			name:       "a statement that no test executes is not run",
			fixture:    "pacer",
			args:       []string{"run", "--id", unslept},
			id:         unslept,
			want:       uncovered,
			wantDetail: "no test of the package executes the mutated code",
		},
		{
			name:       "a package without test files",
			args:       []string{"run", "--id", untested},
			id:         untested,
			want:       uncovered,
			wantDetail: "the package has no test files",
		},
		{
			name: "without coverage the unexecuted mutant runs and survives",
			args: []string{"run", "--id", uncalled, "--no-coverage"},
			id:   uncalled,
			want: lived,
			ran:  true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, cmp.Or(tt.fixture, "inventory"), dir)
			got := runJSON(t, dir, tt.args...)
			got.check(t, report.ExitGaps, map[string]verdict{tt.id: tt.want})
			line := got.extras[tt.id]
			if line.Detail != tt.wantDetail || (line.ElapsedMs > 0) != tt.ran {
				t.Errorf("detail %q, elapsed %d ms; want detail %q and a run: %v", line.Detail, line.ElapsedMs, tt.wantDetail, tt.ran)
			}
		})
	}
}

func TestShow(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFixture(t, "inventory", dir)
	var stdout, stderr strings.Builder
	args := []string{
		"show",
		"--id", "stock/stock.go:Store.Add:FIELD_DROP:2",
		"--id", "cmd/stockctl/main.go:main:CALL_DROP:1",
		"--id", "stock/labels.go:Label:RETURN_ZERO:1",
	}
	code := run(t.Context(), invocation{dir: dir, args: args, stdout: &stdout, stderr: &stderr})

	// The diffs come in the order of the IDs, whatever package each is in. The pre-filter's blank use of label
	// in the if body is part of the last mutant.
	want := "--- a/stock/stock.go\n+++ b/stock/stock.go\n@@ -29 +29 @@\n-" + addRow +
		"+\ts.items[sku] = &Item{SKU: sku, Quantity: qty}\n" +
		"--- a/cmd/stockctl/main.go\n+++ b/cmd/stockctl/main.go\n@@ -12 +11,0 @@\n-\tstore.Add(\"bolt\", \"Hex bolt\", 12)\n" +
		"--- a/stock/labels.go\n+++ b/stock/labels.go\n@@ -11 +11,2 @@\n-\t\treturn label\n+\t\t_ = label\n+\t\treturn \"\"\n"
	if code != report.ExitClean || stdout.String() != want {
		t.Errorf("exit %d, stdout:\n%s\nwant 0 and:\n%s\nstderr: %s", code, stdout.String(), want, stderr.String())
	}
}

func TestByIDErrors(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, "inventory", dir)
	writePatches(t, dir, nameFromSKU, broken,
		patchLine{stockFile, "@@ -30 +30 @@\n-" + addRow + "+\ts.items[sku] = nil\n", "wrong line"})
	tests := []struct {
		name string
		args []string
		// wantErr is a part of the message stderr must hold.
		wantErr string
	}{
		{"unknown ordinal", []string{"show", "--id", "stock/stock.go:Store.Add:FIELD_DROP:9"}, "generates no such ID"},
		{
			name:    "unknown ID after one that exists",
			args:    []string{"run", "--id", "stock/stock.go:Store.Add:FIELD_DROP:1", "--id", "stock/stock.go:Store.Add:FIELD_DROP:9"},
			wantErr: "no mutant stock/stock.go:Store.Add:FIELD_DROP:9",
		},
		{"malformed ID", []string{"run", "--id", "stock/stock.go"}, "malformed mutant ID"},
		{"file that is not a target", []string{"show", "--id", "stock/stock_test.go:TestAdd:CALL_DROP:1"}, "not a mutation target"},
		{"directory that does not exist", []string{"run", "--id", "nope/x.go:F:ARITH:1"}, "nope"},
		{"discarded by the pre-filter", []string{"run", "--id", brokenID, "--patch", patchFile}, "pre-filter discards it"},
		{"patch ID without a patch file", []string{"show", "--id", nameFromSKUID}, "pass the --patch file"},
		{"patch file that does not exist", []string{"show", "--id", nameFromSKUID, "--patch", "missing.jsonl"}, "missing.jsonl"},
		{
			name:    "patch ID that no patch has",
			args:    []string{"run", "--id", "stock/stock.go:Store.Add:PATCH:00000000", "--patch", patchFile},
			wantErr: patchFile + ":3: patch rejected",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			code := run(t.Context(), invocation{dir: dir, args: tt.args, stdout: &stdout, stderr: &stderr})
			if code != report.ExitUnmeasurable || stdout.Len() > 0 || !strings.Contains(stderr.String(), tt.wantErr) {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2 and only a message naming %q on stderr",
					code, stdout.String(), stderr.String(), tt.wantErr)
			}
		})
	}
}
