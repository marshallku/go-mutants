package app

import (
	"bufio"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	// why is the reason a patch mutant carries in the JSON line.
	why string
}

var (
	killed    = verdict{status: mutant.StatusKilled}
	lived     = verdict{status: mutant.StatusLived}
	livedOut  = verdict{status: mutant.StatusLived, hint: mutant.HintOutput}
	timedOut  = verdict{status: mutant.StatusTimedOut}
	uncovered = verdict{status: mutant.StatusNotCovered}
)

const configFile = ".go-mutants.toml"

// inventoryVerdicts is every mutant of testdata/inventory with the verdict its tests deserve.
var inventoryVerdicts = map[string]verdict{
	// Every test dereferences the nil store.
	"stock/stock.go:NewStore:RETURN_ZERO:1": killed,
	// TestAdd panics on the nil map.
	"stock/stock.go:NewStore:FIELD_DROP:1": killed,
	// TestAdd checks SKU and Quantity but never Name.
	"stock/stock.go:Store.Add:FIELD_DROP:1": killed,
	"stock/stock.go:Store.Add:FIELD_DROP:2": lived,
	"stock/stock.go:Store.Add:FIELD_DROP:3": killed,
	// TestRestockUnknownSKU dereferences the nil item.
	"stock/stock.go:Store.Restock:ERROR_BRANCH_SKIP:1": killed,
	// TestRestock returns before restocking; TestRestockUnknownSKU gets nil.
	"stock/stock.go:Store.Restock:COND_NEGATE:1": killed,
	"stock/stock.go:Store.Restock:RETURN_ZERO:1": killed,
	// TestRestock wants 1+4.
	"stock/stock.go:Store.Restock:ARITH:1":     killed,
	"stock/stock.go:Store.Restock:ASSIGN_OP:1": killed,
	// Needs `_ = entry`; nobody reads History.
	"stock/stock.go:Store.Restock:CALL_DROP:1": lived,
	// Needs the blank "log" import; nobody reads the log.
	"stock/stock.go:Store.Restock:CALL_DROP:2": livedOut,
	// InStock is only asked about a known SKU: the error check runs, the return in its branch never does.
	"stock/stock.go:Store.InStock:ERROR_BRANCH_SKIP:1": lived,
	"stock/stock.go:Store.InStock:RETURN_BOOL_FLIP:1":  uncovered,
	// The known SKU takes the error return.
	"stock/stock.go:Store.InStock:COND_NEGATE:1": killed,
	// Needs `_ = item`; TestInStock gets false.
	"stock/stock.go:Store.InStock:RETURN_ZERO:2": killed,
	// TestDrain wants 3 units taken.
	"stock/stock.go:Store.Drain:LOOP_BREAK:1":  killed,
	"stock/stock.go:Store.Drain:INCDEC:2":      killed,
	"stock/stock.go:Store.Drain:RETURN_ZERO:1": killed,
	// The quantity grows, so the item never empties.
	"stock/stock.go:Store.Drain:INCDEC:1": timedOut,
	// No test calls History; TestRestock fills it through note.
	"stock/stock.go:Store.History:RETURN_ZERO:1": uncovered,
	"stock/stock.go:Store.note:APPEND_SKIP:1":    lived,
	// TestSortedSKUs gets nothing back; dropping the append needs `_ = item` in the loop body.
	"stock/stock.go:SortedSKUs:LOOP_BREAK:1":  killed,
	"stock/stock.go:SortedSKUs:APPEND_SKIP:1": killed,
	"stock/stock.go:SortedSKUs:RETURN_ZERO:1": killed,
	// Needs the blank "slices" import; TestSortedSKUs gets the input order back.
	"stock/stock.go:SortedSKUs:CALL_DROP:1": killed,
	// TestRestockUnknownSKU dereferences the nil item that comes without an error.
	"stock/stock.go:Store.find:RETURN_ZERO:2": killed,
	// Needs `_ = item`; TestAdd dereferences the nil item.
	"stock/stock.go:Store.find:RETURN_ZERO:3": killed,
	// TestDrain takes a fourth unit at quantity 0.
	"stock/stock.go:Item.empty:COND_BOUNDARY:1": killed,
	// TestInStock sees a full item reported empty.
	"stock/stock.go:Item.empty:COND_NEGATE:1": killed,
	// empty never turns true, so TestDrain loops; TestInStock only sees a non-empty item first.
	"stock/stock.go:Item.empty:RETURN_BOOL_FLIP:1": timedOut,
	// TestInStock sees a full item reported empty.
	"stock/stock.go:Item.empty:RETURN_BOOL_FLIP:2": killed,
	// TestLabel asks for "hw" only. The map literal is package-level code, which no coverage block spans, so
	// its mutants run.
	"stock/labels.go:_:FIELD_DROP:1": killed,
	"stock/labels.go:_:FIELD_DROP:2": lived,
	// Needs `_ = label` in the if body; the return for an unknown category never runs.
	"stock/labels.go:Label:RETURN_ZERO:1": killed,
	"stock/labels.go:Label:RETURN_ZERO:2": uncovered,
	// cmd/stockctl has no tests.
	"cmd/stockctl/main.go:main:CALL_DROP:1": uncovered,
	"cmd/stockctl/main.go:main:CALL_DROP:2": {status: mutant.StatusNotCovered, hint: mutant.HintOutput},
}

// greeterVerdicts is every mutant of testdata/greeter: its tests miss only the printed greeting.
var greeterVerdicts = map[string]verdict{
	"greet.go:IsBlank:COND_NEGATE:1":      killed,
	"greet.go:IsBlank:RETURN_BOOL_FLIP:1": killed,
	"greet.go:IsBlank:RETURN_BOOL_FLIP:2": killed,
	"greet.go:Greeting:RETURN_ZERO:1":     killed,
	"greet.go:Greeting:RETURN_ZERO:2":     killed,
	"greet.go:Welcome:LOOP_BREAK:1":       killed,
	"greet.go:Welcome:LOOP_CTRL:1":        killed,
	"greet.go:Welcome:CALL_DROP:1":        livedOut,
	"greet.go:Welcome:INCDEC:1":           killed,
	"greet.go:Welcome:RETURN_ZERO:1":      killed,
}

// relayVerdicts is every AST mutant of testdata/relay.
var relayVerdicts = map[string]verdict{
	// TestEnqueue wants ErrNoTopic and the length 1.
	"relay.go:Relay.Enqueue:RETURN_ZERO:2": killed,
	"relay.go:Relay.Enqueue:APPEND_SKIP:1": killed,
	"relay.go:Relay.Enqueue:RETURN_ZERO:3": killed,
	// TestFlush wants both messages at the sink.
	"relay.go:Relay.Flush:LOOP_BREAK:1": killed,
	// TestFlushStopsOnError wants the sink's error.
	"relay.go:Relay.Flush:ERROR_BRANCH_SKIP:1": killed,
	"relay.go:Relay.Flush:RETURN_ZERO:2":       killed,
	// TestFlushCancelled wants the cancellation to reach the sink.
	"relay.go:Relay.Flush:CTX_DETACH:1": killed,
	// No test reads the count Flush returns.
	"relay.go:Relay.Flush:RETURN_ZERO:1": lived,
	"relay.go:Relay.Flush:RETURN_ZERO:3": lived,
	// TestPing wants one message with the ping topic, but never cancels.
	"relay.go:Relay.Ping:RETURN_ZERO:1": killed,
	"relay.go:Relay.Ping:FIELD_DROP:1":  killed,
	"relay.go:Relay.Ping:CTX_DETACH:1":  lived,
	// Nobody reads users; login is not an output call.
	"relay.go:Relay.Session:CALL_DROP:1": lived,
	"relay.go:Relay.login:APPEND_SKIP:1": lived,
	// TestSession wants the callback run and no session left open.
	"relay.go:Relay.Session:DEFER_DROP:1":  killed,
	"relay.go:Relay.Session:RETURN_ZERO:1": killed,
	// TestDrain reads what Drain returns (needs `_ = dropped`) but not the audit entry.
	"relay.go:Relay.Drain:RETURN_ZERO:1": killed,
	"relay.go:Relay.Drain:DEFER_DROP:1":  lived,
	// TestTopics wants two topics.
	"relay.go:Relay.Topics:LOOP_BREAK:1":  killed,
	"relay.go:Relay.Topics:APPEND_SKIP:1": killed,
	"relay.go:Relay.Topics:RETURN_ZERO:1": killed,
	// TestOldest queues one message, so a loop that stops after its first round still finds it.
	"relay.go:Relay.Oldest:LOOP_BREAK:1":  lived,
	"relay.go:Relay.Oldest:RETURN_ZERO:1": killed,
	// TestAnnounce wants two audit entries; dropping the call needs `_ = topic` in the loop body.
	"relay.go:Relay.Announce:LOOP_BREAK:1": killed,
	"relay.go:Relay.Announce:CALL_DROP:1":  killed,
	"relay.go:Relay.note:APPEND_SKIP:1":    killed,
}

// meterVerdicts is every token mutant of testdata/meter. Peaks has no ARITH:1: that one sits in a make capacity.
var meterVerdicts = map[string]verdict{
	// TestTier stays away from the boundary 1000.
	"meter.go:Tier:COND_BOUNDARY:1": lived,
	"meter.go:Tier:COND_NEGATE:1":   killed,
	// TestExceeded sits on the boundary.
	"meter.go:Exceeded:COND_BOUNDARY:1": killed,
	"meter.go:Exceeded:COND_NEGATE:1":   killed,
	// TestTotal checks both results of 5, -1, 7, which holds no zero.
	"meter.go:Total:COND_BOUNDARY:1": lived,
	"meter.go:Total:COND_NEGATE:1":   killed,
	"meter.go:Total:INCDEC:1":        killed,
	"meter.go:Total:LOOP_CTRL:1":     killed,
	"meter.go:Total:ARITH:1":         killed,
	"meter.go:Total:ASSIGN_OP:1":     killed,
	"meter.go:Active:LOGICAL:1":      killed,
	// TestThrottled never passes both flags set.
	"meter.go:Throttled:LOGICAL:1": lived,
	"meter.go:Credit:NEGATION:1":   killed,
	// TestCost multiplies by 1.
	"meter.go:Cost:ARITH:1": lived,
	// TestPeaks feeds 0, the limit itself and a peak, but nothing after the negative sample.
	"meter.go:Peaks:COND_BOUNDARY:1": killed,
	"meter.go:Peaks:COND_NEGATE:1":   killed,
	"meter.go:Peaks:LOOP_CTRL:1":     lived,
	"meter.go:Peaks:COND_BOUNDARY:2": killed,
	"meter.go:Peaks:COND_NEGATE:2":   killed,
	"meter.go:Peaks:ARITH:2":         killed,
	// TestFlags never asks Has about a flag that is not set.
	"meter.go:Grant:BITWISE:1":   killed,
	"meter.go:Has:BITWISE:1":     lived,
	"meter.go:Has:COND_NEGATE:1": killed,
	// TestMeter adds 30 units once, which is no spike, never reads spikes and drops what Settle returns.
	"meter.go:Meter.Add:ARITH:1":         killed,
	"meter.go:Meter.Add:ASSIGN_OP:1":     lived,
	"meter.go:Meter.Add:COND_BOUNDARY:1": lived,
	"meter.go:Meter.Add:COND_NEGATE:1":   lived,
	"meter.go:Meter.Add:INCDEC:1":        uncovered,
	"meter.go:Meter.Settle:NEGATION:1":   lived,
}

func ofKinds(kinds ...string) func(string) bool {
	return func(id string) bool {
		for _, kind := range kinds {
			if strings.Contains(id, ":"+kind+":") {
				return true
			}
		}
		return false
	}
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
	// extras holds what a JSON line says beyond the verdict, by mutant ID.
	extras map[string]extra
	stdout string
	stderr string
}

type extra struct {
	Detail    string
	KilledBy  []string
	Failure   string
	Tests     []string
	ElapsedMs int64
}

// userCache returns args, a command line, with --cache-limit 0 after a diff, all or run that sets no cache limit.
// A private build cache starts empty, and the first build into it compiles the standard library; only the tests
// of the cache limit pay for that.
func userCache(args []string) []string {
	if len(args) == 0 || !slices.Contains([]string{cmdDiff, cmdAll, cmdRun}, args[0]) ||
		slices.ContainsFunc(args, func(arg string) bool { return strings.Contains(arg, "-"+flagCacheLimit) }) {
		return args
	}
	return append([]string{args[0], "--" + flagCacheLimit, "0"}, args[1:]...)
}

// runJSON runs the tool with --json from dir and collects the verdict of every reported mutant.
func runJSON(t *testing.T, dir string, args ...string) outcome {
	t.Helper()
	var stdout, stderr strings.Builder
	args = append(args[:1:1], append([]string{"--json"}, args[1:]...)...)
	code := run(t.Context(), invocation{dir: dir, args: userCache(args), stdout: &stdout, stderr: &stderr})
	return readOutcome(t, code, stdout.String(), stderr.String())
}

// readOutcome collects the verdict of every mutant in stdout, the JSON lines of a finished tool.
func readOutcome(t *testing.T, code int, stdout, stderr string) outcome {
	t.Helper()
	got := outcome{code: code, verdicts: map[string]verdict{}, extras: map[string]extra{}, stdout: stdout, stderr: stderr}
	scanner := bufio.NewScanner(strings.NewReader(got.stdout))
	for scanner.Scan() {
		var line struct {
			ID     string
			Status mutant.Status
			Hint   *mutant.Hint
			Why    string
			extra
		}
		if err := json.Unmarshal(scanner.Bytes(), &line); err != nil {
			t.Fatalf("stdout line %q: %v", scanner.Text(), err)
		}
		v := verdict{status: line.Status, why: line.Why}
		if line.Hint != nil {
			v.hint = *line.Hint
		}
		if _, dup := got.verdicts[line.ID]; dup {
			t.Errorf("%s reported twice", line.ID)
		}
		got.verdicts[line.ID] = v
		got.extras[line.ID] = line.extra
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
			name:    "every kind",
			fixture: "inventory",
			// A recheck of the mutants that hang would only cost another timeout each.
			args:     []string{"all", "-j", "4", "--timeout", shortTimeout, "--no-recheck"},
			wantCode: report.ExitGaps,
			want:     inventoryVerdicts,
		},
		{
			name:    "selected kinds keep their IDs",
			fixture: "inventory",
			args: []string{
				"all", "-j", "4", "--timeout", shortTimeout, "--no-recheck", "--mutators", "return-flip,field-drop",
			},
			wantCode: report.ExitGaps,
			want:     pick(inventoryVerdicts, ofKinds("RETURN_BOOL_FLIP", "FIELD_DROP")),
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
			want:     greeterVerdicts,
		},
		{
			name:     "ast kinds",
			fixture:  "relay",
			args:     []string{"all", "-j", "4", "--timeout", shortTimeout, "--mutators", "ast"},
			wantCode: report.ExitGaps,
			want:     relayVerdicts,
		},
		{
			name:     "token kinds",
			fixture:  "meter",
			args:     []string{"all", "-j", "4", "--timeout", shortTimeout, "--mutators", "token"},
			wantCode: report.ExitGaps,
			want:     meterVerdicts,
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
	const homeHint = "use --keep-home or keep_home = true in .go-mutants.toml\n"
	tests := []struct {
		name string
		args []string
		// hinted says whether stderr ends with the hint that the tests ran with an empty home.
		hinted bool
	}{
		{name: "all", args: []string{"all"}, hinted: true},
		{name: "run", args: []string{"run", "--id", "ledger.go:Balance:ARITH:1"}, hinted: true},
		{name: "all with the home kept", args: []string{"all", "--keep-home"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "ledger", dir)
			got := runJSON(t, dir, tt.args...)
			if got.code != report.ExitUnmeasurable || got.stdout != "" || !strings.Contains(got.stderr, "Balance = 70, want 60") {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, no results and the failing test on stderr",
					got.code, got.stdout, got.stderr)
			}
			if hinted := strings.HasSuffix(got.stderr, homeHint); hinted != tt.hinted {
				t.Errorf("stderr ends with the hint to keep the home: %t, want %t\n%s", hinted, tt.hinted, got.stderr)
			}
		})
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
		runJSON(t, module, "diff", "--filter", "FIELD_DROP:[13]$", "--timeout", shortTimeout).
			check(t, report.ExitClean, pick(inventoryVerdicts, ids(addLineV[0], addLineV[2])))
		runJSON(t, module, "diff", "--base", "HEAD~1", "--timeout", shortTimeout).
			check(t, report.ExitGaps, pick(inventoryVerdicts, ids(append(addLineV, "stock/labels.go:_:FIELD_DROP:2")...)))
	})
	t.Run("staged skips files changed again in the working tree", func(t *testing.T) {
		t.Parallel()
		repo, module := gitModule(t, addLine, swLine)
		restore(t, module, addLine)
		restore(t, module, swLine)
		// Outside the module and ahead of it in git's order.
		addFiles(t, repo, map[string]string{"NOTES.md": "staged\n"})
		git(t, repo, "add", "--all")
		rewrite(t, filepath.Join(repo, "NOTES.md"), "staged", "changed again")
		stock := filepath.Join(module, "stock", "stock.go")
		rewrite(t, stock, "in a warehouse", "per warehouse")

		got := runJSON(t, module, "diff", "--staged", "--timeout", shortTimeout)
		got.check(t, report.ExitGaps, pick(inventoryVerdicts, ids("stock/labels.go:_:FIELD_DROP:2")))
		got.checkWarnings(t, []string{"skipping stock/stock.go"}, []string{"NOTES.md"})
	})
	t.Run("stale skips are judged in the changed files only, whatever lines changed", func(t *testing.T) {
		t.Parallel()
		const (
			gone        = "stock/stock.go:Store.Add:FIELD_DROP:7"
			otherLine   = "stock/stock.go:Store.InStock:RETURN_BOOL_FLIP:1"
			untouchedGo = "stock/labels.go:Label:RETURN_ZERO:9"
		)
		_, module := gitModule(t, addLine)
		restore(t, module, addLine)
		writeConfig(t, module, skipEntry(gone)+skipEntry(otherLine)+skipEntry(untouchedGo))

		got := runJSON(t, module, "diff", "--timeout", shortTimeout)
		got.check(t, report.ExitGaps, pick(inventoryVerdicts, ids(addLineV...)))
		got.checkWarnings(t, []string{gone}, []string{otherLine, untouchedGo})
	})
}

func TestDiffWithoutCommit(t *testing.T) {
	const want = "go-mutants: the git repository has no commit yet, so there is nothing to diff against: " +
		"commit first, or mutate every line with the all subcommand\n"
	dir := t.TempDir()
	copyFixture(t, "greeter", dir)
	git(t, dir, "init", "--quiet")
	git(t, dir, "add", "--all")
	for _, args := range [][]string{{"diff"}, {"diff", "--staged"}} {
		t.Run(strings.Join(args, " "), func(t *testing.T) {
			t.Parallel()
			if code, stdout, stderr := runText(t, dir, args...); code != report.ExitUnmeasurable || stdout != "" || stderr != want {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2 and only %q on stderr", code, stdout, stderr, want)
			}
		})
	}
}

func TestDiffOutsideRepository(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFixture(t, "greeter", dir)
	want := "go-mutants: " + dir + " is not in a git repository, so there is nothing to diff: " +
		"mutate every line with the all subcommand\n"
	if code, stdout, stderr := runText(t, dir, "diff"); code != report.ExitUnmeasurable || stdout != "" || stderr != want {
		t.Errorf("exit %d, stdout %q, stderr %q; want 2 and only %q on stderr", code, stdout, stderr, want)
	}
}

func writeConfig(t *testing.T, dir, content string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, configFile), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func skipEntry(id string) string {
	return "\n[[skip]]\nid = \"" + id + "\"\nwhy = \"fixture\"\n"
}

func TestConfig(t *testing.T) {
	const (
		printed   = "greet.go:Welcome:CALL_DROP:1"
		gone      = "greet.go:Welcome:CALL_DROP:2"
		goneToo   = "greet.go:Greeting:CALL_DROP:1"
		otherKind = "greet.go:IsBlank:RETURN_BOOL_FLIP:1"
	)
	callsAndFlips := pick(greeterVerdicts, ofKinds("CALL_DROP", "RETURN_BOOL_FLIP"))
	skipped := pick(greeterVerdicts, ofKinds("CALL_DROP", "RETURN_BOOL_FLIP"))
	skipped[printed] = verdict{status: mutant.StatusSkipped, hint: mutant.HintOutput}
	tests := []struct {
		name     string
		config   string
		mutators string
		wantCode int
		want     map[string]verdict
		// warned and silent are mutant IDs that stderr must and must not mention.
		warned, silent []string
	}{
		{
			name:     "output survivors as gaps",
			config:   `output = "gap"`,
			mutators: "call-drop,return-flip",
			wantCode: report.ExitGaps,
			want:     callsAndFlips,
		},
		{
			name:     "a skipped gap is reported and not run",
			config:   `output = "gap"` + "\n" + skipEntry(printed),
			mutators: "call-drop,return-flip",
			wantCode: report.ExitClean,
			want:     skipped,
			silent:   []string{printed},
		},
		{
			name:     "output mutants not generated",
			config:   `output = "skip"`,
			mutators: "call-drop,return-flip",
			wantCode: report.ExitClean,
			want:     pick(greeterVerdicts, ofKinds("RETURN_BOOL_FLIP")),
		},
		{
			name:     "a skip that matches no mutant is stale, one of an unselected kind is not",
			config:   skipEntry(gone) + skipEntry(otherKind) + skipEntry(goneToo),
			mutators: "call-drop",
			wantCode: report.ExitClean,
			want:     pick(greeterVerdicts, ofKinds("CALL_DROP")),
			warned:   []string{gone, goneToo},
			silent:   []string{otherKind},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "greeter", dir)
			writeConfig(t, dir, tt.config)
			got := runJSON(t, dir, "all", "--mutators", tt.mutators)
			got.check(t, tt.wantCode, tt.want)
			got.checkWarnings(t, tt.warned, tt.silent)
		})
	}
}

func (o outcome) checkWarnings(t *testing.T, warned, silent []string) {
	t.Helper()
	for _, id := range warned {
		if !strings.Contains(o.stderr, id) {
			t.Errorf("stderr %q does not warn about %s", o.stderr, id)
		}
	}
	for _, id := range silent {
		if strings.Contains(o.stderr, id) {
			t.Errorf("stderr %q mentions %s", o.stderr, id)
		}
	}
}

func TestInvalidConfig(t *testing.T) {
	all := []string{"all"}
	show := []string{"show", "--id", "greet.go:Welcome:CALL_DROP:1"}
	tests := []struct {
		name, content string
		args          []string
	}{
		{"a file the configuration rejects", `output = "loud"`, all},
		{"a file the configuration rejects, by ID", `output = "loud"`, show},
		{"unknown mutator", `mutators = "call-drop,no-such-kind"`, all},
		{"unknown mutator by ID", `mutators = "call-drop,no-such-kind"`, show},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "greeter", dir)
			writeConfig(t, dir, tt.content)
			code, stdout, stderr := runText(t, dir, tt.args...)
			if code != report.ExitUnmeasurable || stdout != "" || !strings.Contains(stderr, configFile) {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2, no output and the config file named on stderr",
					code, stdout, stderr)
			}
		})
	}
}

func TestNothingToMutate(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, "greeter", dir)
	tests := []struct {
		name       string
		args       []string
		wantStderr string
	}{
		{name: "no mutator", args: []string{"all", "--mutators", "none"}},
		{
			name:       "a filter that no ID matches",
			args:       []string{"all", "--filter", "Farewell"},
			wantStderr: "go-mutants: no mutant ID matches --filter \"Farewell\"\n",
		},
		{name: "a filter with no mutant to match", args: []string{"all", "--mutators", "none", "--filter", "Farewell"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			const wantStdout = "go-mutants: nothing to mutate\n"
			code, stdout, stderr := runText(t, dir, tt.args...)
			if code != report.ExitClean || stdout != wantStdout || stderr != tt.wantStderr {
				t.Errorf("exit %d, stdout %q, stderr %q; want 0, %q and %q", code, stdout, stderr, wantStdout, tt.wantStderr)
			}
		})
	}
}

func TestFilter(t *testing.T) {
	// The expression matches anywhere in an ID; the mutants it keeps have the ordinals of an unfiltered run.
	const filter = `Welcome:(LOOP|CALL)|FLIP:2$`
	kept := pick(greeterVerdicts, ids(
		"greet.go:IsBlank:RETURN_BOOL_FLIP:2",
		"greet.go:Welcome:LOOP_BREAK:1",
		"greet.go:Welcome:LOOP_CTRL:1",
		"greet.go:Welcome:CALL_DROP:1",
	))
	tests := []struct {
		name string
		args []string
		want map[string]verdict
	}{
		{"a run", []string{"all", "--filter", filter}, kept},
		{"a list", []string{"all", "--list", "--filter", filter}, listed(kept)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "greeter", dir)
			runJSON(t, dir, tt.args...).check(t, report.ExitClean, tt.want)
		})
	}
}

func TestUnexecutedOutputMutant(t *testing.T) {
	// cmd/stockctl has no tests, and this call of main only prints.
	const printed = `main:CALL_DROP:2$`
	tests := []struct {
		name, config string
		wantCode     int
		wantSection  string
	}{
		{"is no gap by default", "", report.ExitClean, "Output not verified (1):\n"},
		{"is a gap when the configuration says so", `output = "gap"`, report.ExitGaps, "Gaps (1):\n"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "inventory", dir)
			writeConfig(t, dir, tt.config)
			code, stdout, stderr := runText(t, dir, "all", "--filter", printed)
			if code != tt.wantCode || !strings.HasPrefix(stdout, tt.wantSection) ||
				!strings.Contains(stdout, "cmd/stockctl/main.go:main:CALL_DROP:2  NOT_COVERED\n") {
				t.Errorf("exit %d, stdout:\n%s\nstderr: %s\nwant %d and the mutant alone under %q",
					code, stdout, stderr, tt.wantCode, tt.wantSection)
			}
		})
	}
}

func TestTopLevelUsage(t *testing.T) {
	tests := []struct {
		name     string
		args     []string
		wantCode int
		// toStdout says which stream takes the usage; the other one stays empty.
		toStdout bool
		// reason is what the usage stream must say besides the usage.
		reason string
		// version makes stdout one "go-mutants <version>" line instead of the usage.
		version bool
	}{
		{"no arguments", nil, report.ExitUnmeasurable, false, "missing subcommand", false},
		{"-h", []string{"-h"}, report.ExitClean, true, "", false},
		{"--help", []string{"--help"}, report.ExitClean, true, "", false},
		{"help", []string{"help"}, report.ExitClean, true, "", false},
		{"version", []string{"version"}, report.ExitClean, true, "", true},
		{"--version", []string{"--version"}, report.ExitClean, true, "", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			var stdout, stderr strings.Builder
			code := Run(tt.args, &stdout, &stderr)
			if tt.version {
				version, ok := strings.CutPrefix(stdout.String(), "go-mutants ")
				if code != tt.wantCode || stderr.Len() > 0 || !ok || strings.Count(version, "\n") != 1 ||
					!strings.HasSuffix(version, "\n") || strings.TrimSpace(version) == "" {
					t.Errorf("exit %d, stdout %q, stderr %q; want %d and one \"go-mutants <version>\" line on stdout",
						code, stdout.String(), stderr.String(), tt.wantCode)
				}
				return
			}
			usage, other := stderr.String(), stdout.String()
			if tt.toStdout {
				usage, other = other, usage
			}
			var unnamed []string
			for _, command := range []string{"diff", "all", "run", "show"} {
				if !strings.Contains(usage, "go-mutants "+command+" ") {
					unnamed = append(unnamed, command)
				}
			}
			if code != tt.wantCode || other != "" || len(unnamed) > 0 || !strings.Contains(usage, tt.reason) {
				t.Errorf("exit %d, stdout %q, stderr %q; want %d, the usage of every subcommand and %q on one stream only",
					code, stdout.String(), stderr.String(), tt.wantCode, tt.reason)
			}
		})
	}
}

func TestUsageErrors(t *testing.T) {
	dir := t.TempDir()
	copyFixture(t, "greeter", dir)
	tests := []struct {
		name string
		args []string
		// offending is the part of the input that the one error line on stderr must name.
		offending string
	}{
		{"unknown subcommand", []string{"mutate"}, "mutate"},
		{"argument to version", []string{"version", "extra"}, "extra"},
		{"unknown flag", []string{"all", "--no-such-flag"}, "no-such-flag"},
		{"run without id", []string{"run"}, "id"},
		{"show with pattern", []string{"show", "--id", "greet.go:Welcome:CALL_DROP:1", "./..."}, "./..."},
		{"list on run", []string{"run", "--id", "greet.go:Welcome:CALL_DROP:1", "--list"}, "list"},
		{"base with staged", []string{"diff", "--base", "HEAD", "--staged"}, "staged"},
		{"base on all", []string{"all", "--base", "HEAD"}, "base"},
		{"zero workers", []string{"all", "-j", "0"}, "-j"},
		{"negative timeout", []string{"all", "--timeout", "-1s"}, "-1s"},
		{"memory limit unit", []string{"all", "--memory-limit", "4G"}, "4G"},
		{"unknown mutator", []string{"all", "--mutators", "no-such-kind"}, "no-such-kind"},
		{"unloadable pattern", []string{"all", "./no-such-dir"}, "no-such-dir"},
		{"filter that is no regular expression", []string{"all", "--filter", "IsBlank:(COND"}, "IsBlank:(COND"},
		{"filter on run", []string{"run", "--id", "greet.go:Welcome:CALL_DROP:1", "--filter", "CALL"}, "filter"},
		{"zero workers by ID", []string{"run", "--id", "greet.go:Welcome:CALL_DROP:1", "-j", "0"}, "-j"},
		{"unreadable patch file", []string{"all", "--mutators", "none", "--patch", "missing.jsonl"}, "missing.jsonl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			code, stdout, stderr := runText(t, dir, tt.args...)
			var errorLines []string
			for line := range strings.Lines(stderr) {
				if strings.HasPrefix(line, "go-mutants: ") {
					errorLines = append(errorLines, line)
				}
			}
			if code != report.ExitUnmeasurable || stdout != "" || len(errorLines) != 1 ||
				!strings.Contains(errorLines[0], tt.offending) {
				t.Errorf("exit %d, stdout %q, stderr %q; want 2 and only one error naming %q on stderr",
					code, stdout, stderr, tt.offending)
			}
		})
	}
}
