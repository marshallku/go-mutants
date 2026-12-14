//go:build unix

package runner_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/marshallku/go-mutants/internal/gocache"
	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/runner"
	"github.com/marshallku/go-mutants/internal/testmod"
)

// fakeGo puts first on PATH a go command that runs script, a shell script without its #! line.
func fakeGo(t *testing.T, script string) {
	t.Helper()
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "go"), []byte("#!/bin/sh\n"+script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func printed(line string) string {
	return `printf '%s\n' '` + line + `'` + "\n"
}

// TestRunJudgesGoTestOutput feeds Run what go test, which a script stands in for, prints for a mutant of user
// judged by the tests of user and base: outputs a real go test prints rarely or never in a reproducible order.
func TestRunJudgesGoTestOutput(t *testing.T) {
	const (
		startUser = `{"Action":"start","Package":"` + userPkg + `"}`
		startBase = `{"Action":"start","Package":"` + basePkg + `"}`
		passUser  = `{"Action":"pass","Package":"` + userPkg + `","Elapsed":0.1}`
		passBase  = `{"Action":"pass","Package":"` + basePkg + `","Elapsed":0.1}`
	)
	const (
		// manyTests is more tests than the runner keeps the output of at once.
		manyTests = 200
		// longOutput is lines of lineWidth bytes, far more than a failure excerpt holds.
		longOutput = 100
		lineWidth  = 100
		// excerptLines is how many of those lines fit in a failure excerpt of 2 KiB after the notice of the drop.
		excerptLines = 20
	)
	output := func(pkg, test, text string) string {
		line, err := json.Marshal(map[string]string{"Action": "output", "Package": pkg, "Test": test, "Output": text})
		if err != nil {
			t.Fatal(err)
		}
		return string(line)
	}
	var crowd []string
	var stillRunning strings.Builder
	for i := range manyTests {
		crowd = append(crowd, output(userPkg, fmt.Sprintf("TestRunning%d", i), "r\n"))
		stillRunning.WriteString("r\n")
	}
	var flood, floodEnd []string
	for i := range longOutput {
		line := fmt.Sprintf("line %03d %s\n", i, strings.Repeat("x", lineWidth-len("line 000 \n")))
		flood = append(flood, output(userPkg, "TestSpin", line))
		if i >= longOutput-excerptLines {
			floodEnd = append(floodEnd, line)
		}
	}
	root := testmod.Write(t, map[string]string{"base/base.go": baseSrc, "user/user.go": userSrc})
	m := sourceFile{root, "user/user.go", userPkg, userSrc}.replacing(t, "n++", "n--")
	tests := []struct {
		name     string
		events   []string
		exit     int
		want     mutant.Status
		killedBy []string
		failure  string
	}{
		{
			name: "the failed tests of both packages, sorted, with the output of the first failed subtest",
			events: []string{
				startUser, startBase,
				output(userPkg, "TestSpin", "=== RUN   TestSpin\n"),
				output(userPkg, "TestSpin/twice", "=== RUN   TestSpin/twice\n"),
				output(userPkg, "TestParallel", "    user_test.go:20: a parallel test logs\n"),
				output(userPkg, "TestSpin/twice", "    user_test.go:9: Spin() = 3, want 5\n"),
				`{"Action":"fail","Package":"` + userPkg + `","Test":"TestSpin/twice"}`,
				output(userPkg, "TestSpin", "--- FAIL: TestSpin (0.00s)\n"),
				`{"Action":"fail","Package":"` + userPkg + `","Test":"TestSpin"}`,
				`{"Action":"fail","Package":"` + userPkg + `","Elapsed":0.1}`,
				output(basePkg, "TestLabel", "    base_test.go:5: Label() = \"bass\"\n"),
				`{"Action":"fail","Package":"` + basePkg + `","Test":"TestLabel"}`,
				`{"Action":"fail","Package":"` + basePkg + `","Elapsed":0.1}`,
			},
			exit:     1,
			want:     mutant.StatusKilled,
			killedBy: []string{"./base:TestLabel", "./user:TestSpin", "./user:TestSpin/twice"},
			failure:  "=== RUN   TestSpin/twice\n    user_test.go:9: Spin() = 3, want 5\n",
		},
		{
			name: "a test binary that exits without failing a test",
			events: []string{
				startUser,
				output(userPkg, "TestSpin", "=== RUN   TestSpin\n"),
				output(userPkg, "", "exit status 3\n"),
				`{"Action":"fail","Package":"` + userPkg + `","Elapsed":0.1}`,
				startBase, passBase,
			},
			exit:    1,
			want:    mutant.StatusKilled,
			failure: "=== RUN   TestSpin\nexit status 3\n",
		},
		{
			name: "a failed test that started while too many others ran",
			events: append(append([]string{startUser}, crowd...),
				output(userPkg, "TestSpin", "boom\n"),
				`{"Action":"fail","Package":"`+userPkg+`","Test":"TestSpin"}`,
				`{"Action":"fail","Package":"`+userPkg+`","Elapsed":0.1}`,
				startBase, passBase,
			),
			exit:     1,
			want:     mutant.StatusKilled,
			killedBy: []string{"./user:TestSpin"},
			failure:  stillRunning.String() + "boom\n",
		},
		{
			name: "a failed test that printed more than an excerpt holds",
			events: append(append([]string{startUser, output(userPkg, "TestSpin", "=== RUN   TestSpin\n")}, flood...),
				`{"Action":"fail","Package":"`+userPkg+`","Test":"TestSpin"}`,
				`{"Action":"fail","Package":"`+userPkg+`","Elapsed":0.1}`,
				startBase, passBase,
			),
			exit:     1,
			want:     mutant.StatusKilled,
			killedBy: []string{"./user:TestSpin"},
			failure:  "[earlier output dropped]\n" + strings.Join(floodEnd, ""),
		},
		{
			name: "the timeout panic in the middle of a line that a failing test printed",
			events: []string{
				`{"Time":"2026-01-01T00:00:00Z","Action":"start","Package":"` + userPkg + `"}`,
				`{"Action":"output","Package":"` + userPkg + `","Test":"TestSpin","Output":"it said: "}`,
				`{"Time":"2026-01-01T00:00:02Z","Action":"output","Package":"` + userPkg +
					`","Test":"TestSpin","Output":"panic: test timed out after 2s\n"}`,
				`{"Action":"fail","Package":"` + userPkg + `","Test":"TestSpin"}`,
				`{"Action":"fail","Package":"` + userPkg + `","Elapsed":0.1}`,
				startBase, passBase,
			},
			exit:     1,
			want:     mutant.StatusKilled,
			killedBy: []string{"./user:TestSpin"},
			failure:  "it said: panic: test timed out after 2s\n",
		},
		{
			name: "the timeout panic sooner after the start than the timeout",
			events: []string{
				`{"Time":"2026-01-01T00:00:00Z","Action":"start","Package":"` + userPkg + `"}`,
				`{"Time":"2026-01-01T00:00:01Z","Action":"output","Package":"` + userPkg +
					`","Test":"TestSpin","Output":"panic: test timed out after 2s\n"}`,
				`{"Action":"fail","Package":"` + userPkg + `","Test":"TestSpin"}`,
				`{"Action":"fail","Package":"` + userPkg + `","Elapsed":0.1}`,
				startBase, passBase,
			},
			exit:     1,
			want:     mutant.StatusKilled,
			killedBy: []string{"./user:TestSpin"},
			failure:  "panic: test timed out after 2s\n",
		},
		{
			name:   "a line that is not an event",
			events: []string{startUser, "ok  \t" + userPkg, passUser, startBase, passBase},
			want:   mutant.StatusError,
		},
		{
			name:   "a package without a result",
			events: []string{startUser, passUser},
			exit:   1,
			want:   mutant.StatusError,
		},
		{
			name:   "results the exit status contradicts",
			events: []string{startUser, passUser, startBase, passBase},
			exit:   1,
			want:   mutant.StatusError,
		},
		{
			name:   "no test files after all",
			events: []string{`{"Action":"skip","Package":"` + userPkg + `","Elapsed":0}`, startBase, passBase},
			want:   mutant.StatusError,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// One printf writes every event at once, so a reader that stops the process at one still gets the rest.
			fakeGo(t, fmt.Sprintf("printf '%%s\\n' '%s'\nexit %d\n", strings.Join(tt.events, "' '"), tt.exit))

			got := runner.Run(t.Context(), runner.Config{
				Root:       root,
				TempDir:    t.TempDir(),
				Timeout:    mutantTimeout,
				Dependents: map[string][]string{userPkg: {basePkg}},
				Baseline:   map[string]runner.Baseline{userPkg: {HasTests: true}, basePkg: {HasTests: true}},
			}, []mutant.Mutant{m})[0]

			if got.Status != tt.want || !slices.Equal(got.KilledBy, tt.killedBy) {
				t.Errorf("%s by %q (%s), want %s by %q", got.Status, got.KilledBy, got.Detail, tt.want, tt.killedBy)
			}
			if tt.want == mutant.StatusError && got.Detail == "" {
				t.Error("ERROR without the reason")
			}
			if got.Failure != tt.failure {
				t.Errorf("failure %q, want %q", got.Failure, tt.failure)
			}
		})
	}
}

func TestRunBaselineCancelled(t *testing.T) {
	// cancelAfter leaves the script the time to answer go list and then cancels its go test, which never ends.
	const cancelAfter = time.Second
	root := calcModule(t)
	fakeGo(t, `if [ "$1" = list ]; then echo `+calcPkg+"; exit 0; fi\nexec sleep 300\n")
	ctx, cancel := context.WithTimeout(t.Context(), cancelAfter)
	defer cancel()

	baseline, err := runner.RunBaseline(ctx, runner.Suite{Root: root, TempDir: t.TempDir(), Packages: []string{calcPkg}})

	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("RunBaseline = %v, %v; want the cancelled context reported", baseline, err)
	}
}

// TestRunOversizedEventLine feeds Run a single event line that go test itself never prints, because it splits
// the output of a test into pieces of a few KiB: a script stands in for the go command.
func TestRunOversizedEventLine(t *testing.T) {
	const (
		// escaped is one character of output as a six-byte JSON escape.
		escaped   = `\u0078`
		escapeLen = 6
	)
	tests := []struct {
		name string
		// lead precedes the filler in the output text, after the timeout panic, and shifts where the line is cut.
		lead   string
		filler string
		count  int
	}{
		{name: "32 MiB of plain text", filler: "x", count: 32 << 20},
	}
	// Whatever the length at which the line is cut, five of these six cut an escape sequence in two.
	for shift := range escapeLen {
		tests = append(tests, struct {
			name   string
			lead   string
			filler string
			count  int
		}{
			name:   fmt.Sprintf("escapes shifted by %d", shift),
			lead:   strings.Repeat("x", shift),
			filler: escaped,
			count:  1 << 20 / escapeLen,
		})
	}
	root := calcModule(t)
	m := sourceFile{root, "calc/calc.go", calcPkg, calcSrc}.replacing(t, "a + b", "a - b")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			// A reader that drops the line sees TestAdd fail; one that keeps its start sees the timeout first.
			fakeGo(t, printed(`{"Time":"2026-01-01T00:00:00Z","Action":"start","Package":"`+calcPkg+`"}`)+
				printed(`{"Action":"run","Package":"`+calcPkg+`","Test":"TestAdd"}`)+
				`printf '%s' '{"Time":"2026-01-01T00:00:02Z","Action":"output","Package":"`+calcPkg+`","Test":"TestAdd","Output":"`+
				`panic: test timed out after 2s\n`+tt.lead+`'`+"\n"+
				fmt.Sprintf("yes '%s' | head -n %d | tr -d '\\n'\n", tt.filler, tt.count)+
				printed(`"}`)+
				printed(`{"Action":"fail","Package":"`+calcPkg+`","Test":"TestAdd"}`)+
				printed(`{"Action":"fail","Package":"`+calcPkg+`","Elapsed":0.1}`)+
				"exit 1\n")

			var got mutant.Result
			grown := memoryGrowth(func() {
				got = runner.Run(t.Context(), runner.Config{
					Root:     root,
					TempDir:  t.TempDir(),
					Timeout:  mutantTimeout,
					Baseline: map[string]runner.Baseline{calcPkg: {HasTests: true}},
				}, []mutant.Mutant{m})[0]
			})

			if got.Status != mutant.StatusTimedOut {
				t.Errorf("status %s (%s), want TIMED_OUT from the start of the oversized line", got.Status, got.Detail)
			}
			if grown > maxMemoryGrowth {
				t.Errorf("memory grew by %d bytes while reading the line, want at most %d", grown, maxMemoryGrowth)
			}
		})
	}
}

// reply is how a scripted go command answers one go test of a mutant.
type reply struct {
	events []string
	exit   int
	// hold is how many seconds the go test takes before it answers.
	hold string
	// exhausts leaves the local ports used up when the go test ends, until the probe has looked once.
	exhausts bool
}

// scripted is a mutant and the replies to its go tests in turn; past the last reply, the last one repeats.
type scripted struct {
	// marker is text that only this mutant's source holds.
	marker  string
	replies []reply
}

// scriptedGo is a go command that answers the go tests of scripted mutants. Its log has a "start <mutant> <run>"
// and an "end <mutant> <run>" line for every go test, the mutant by its index and the runs of each counted from 1.
type scriptedGo struct {
	log    string
	noPort string
}

func fakeScriptedGo(t *testing.T, mutants []scripted) scriptedGo {
	t.Helper()
	state := t.TempDir()
	g := scriptedGo{log: filepath.Join(state, "log"), noPort: filepath.Join(state, "noport")}
	var s strings.Builder
	s.WriteString("prev=\nfor a; do\n\t[ \"$prev\" = -overlay ] && overlay=$a\n\tprev=$a\ndone\n")
	for k, m := range mutants {
		branch := "elif"
		if k == 0 {
			branch = "if"
		}
		fmt.Fprintf(&s, "%s grep -qF %s \"$(dirname \"$overlay\")\"/*.go; then key=%d last=%d\n",
			branch, shellQuoted(m.marker), k, len(m.replies))
	}
	s.WriteString("else\n\techo 'no scripted mutant matches' >&2\n\texit 3\nfi\n")
	fmt.Fprintf(&s, "count=%s/count.$key\n", shellQuoted(state))
	s.WriteString("n=$(( $(cat \"$count\" 2>/dev/null || echo 0) + 1 ))\necho \"$n\" > \"$count\"\n")
	s.WriteString("reply=$(( n < last ? n : last ))\n")
	fmt.Fprintf(&s, "echo \"start $key $n\" >> %s\ncase $key.$reply in\n", shellQuoted(g.log))
	for k, m := range mutants {
		for r, rep := range m.replies {
			fmt.Fprintf(&s, "%d.%d)\n", k, r+1)
			if rep.hold != "" {
				fmt.Fprintf(&s, "\tsleep %s\n", rep.hold)
			}
			if rep.exhausts {
				fmt.Fprintf(&s, "\t: > %s\n", shellQuoted(g.noPort))
			}
			quotedEvents := make([]string, len(rep.events))
			for i, e := range rep.events {
				quotedEvents[i] = shellQuoted(e)
			}
			fmt.Fprintf(&s, "\tprintf '%%s\\n' %s\n", strings.Join(quotedEvents, " "))
			fmt.Fprintf(&s, "\techo \"end $key $n\" >> %s\n\texit %d\n\t;;\n", shellQuoted(g.log), rep.exit)
		}
	}
	s.WriteString("esac\n")
	fakeGo(t, s.String())
	return g
}

func shellQuoted(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// probe reports no local port once after a reply that exhausts them.
func (g scriptedGo) probe() error {
	err := os.Remove(g.noPort)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return errors.Join(syscall.EADDRNOTAVAIL, err)
}

type goRun struct {
	start  bool
	mutant int
	run    int
	// at is when the line was seen; zero unless stamped.
	at time.Time
}

// stamped watches the log while run runs and returns its lines, each with the time the watch first saw it.
func (g scriptedGo) stamped(t *testing.T, run func()) []goRun {
	t.Helper()
	var seen []time.Time
	stamp := func() {
		for range len(g.runs(t)) - len(seen) {
			seen = append(seen, time.Now())
		}
	}
	done := make(chan struct{})
	var watch sync.WaitGroup
	watch.Go(func() {
		for {
			stamp()
			select {
			case <-done:
				stamp()
				return
			case <-time.After(time.Millisecond):
			}
		}
	})
	run()
	close(done)
	watch.Wait()
	runs := g.runs(t)
	for i := range min(len(runs), len(seen)) {
		runs[i].at = seen[i]
	}
	return runs
}

func (g scriptedGo) runs(t *testing.T) []goRun {
	t.Helper()
	data, err := os.ReadFile(g.log)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	// Run calls Done, which reads the log too, on a goroutine of its own, where Fatal must not be called.
	if err != nil {
		t.Error(err)
		return nil
	}
	var runs []goRun
	for line := range strings.Lines(string(data)) {
		var kind string
		var r goRun
		if _, err := fmt.Sscanf(line, "%s %d %d", &kind, &r.mutant, &r.run); err != nil {
			t.Errorf("log line %q: %v", line, err)
			return nil
		}
		r.start = kind == "start"
		runs = append(runs, r)
	}
	return runs
}

func (g scriptedGo) started(t *testing.T, mutants int) []int {
	t.Helper()
	counts := make([]int, mutants)
	for _, r := range g.runs(t) {
		if r.start {
			counts[r.mutant]++
		}
	}
	return counts
}

// testAdd returns the events of a run of calc's TestAdd that prints output and ends with action.
func testAdd(action, output string) []string {
	return []string{
		`{"Action":"start","Package":"` + calcPkg + `"}`,
		`{"Action":"output","Package":"` + calcPkg + `","Test":"TestAdd","Output":"` + output + `\n"}`,
		`{"Action":"` + action + `","Package":"` + calcPkg + `","Test":"TestAdd"}`,
		`{"Action":"` + action + `","Package":"` + calcPkg + `","Elapsed":0.1}`,
	}
}

var (
	passing  = reply{events: testAdd("pass", "ok")}
	failing  = reply{events: testAdd("fail", "    calc_test.go:6: Add(2, 3) = -1, want 5"), exit: 1}
	addrFail = reply{
		events: testAdd("fail", "    calc_test.go:6: dial tcp 127.0.0.1:8080: connect: cannot assign requested address"),
		exit:   1,
	}
	timingOut = reply{
		events: []string{
			`{"Time":"2026-01-01T00:00:00Z","Action":"start","Package":"` + calcPkg + `"}`,
			`{"Time":"2026-01-01T00:00:02Z","Action":"output","Package":"` + calcPkg +
				`","Test":"TestAdd","Output":"panic: test timed out after 2s\n"}`,
			`{"Action":"fail","Package":"` + calcPkg + `","Test":"TestAdd"}`,
			`{"Action":"fail","Package":"` + calcPkg + `","Elapsed":2}`,
		},
		exit: 1,
	}
)

// portWait stands in for the minute that a closed connection holds its port.
const portWait = 20 * time.Millisecond

func TestRunRerunsKillsThatLocalPortsMayHaveCaused(t *testing.T) {
	exhausting := func(r reply) reply {
		r.exhausts = true
		return r
	}
	tests := []struct {
		name    string
		replies []reply
		// noPort makes the probe find no local port at any time.
		noPort bool
		want   mutant.Status
		runs   int
		// detail is text the Detail holds; "" wants none.
		detail string
	}{
		{
			name:    "the address error and no local port after every run",
			replies: []reply{exhausting(addrFail)},
			want:    mutant.StatusError,
			runs:    3,
			detail:  "local ports ran out",
		},
		{
			name:    "the address error, then a pass",
			replies: []reply{addrFail, passing},
			want:    mutant.StatusLived,
			runs:    2,
		},
		{
			name:    "the address error in every run with local ports to spare",
			replies: []reply{addrFail},
			want:    mutant.StatusKilled,
			runs:    3,
			detail:  "in all 3 runs, the last 2 with no other mutant running",
		},
		{
			name:    "a failure without the address error and no local port after it, then a pass",
			replies: []reply{exhausting(failing), passing},
			want:    mutant.StatusLived,
			runs:    2,
		},
		{
			name:    "no local port before the first run",
			replies: []reply{passing},
			noPort:  true,
			want:    mutant.StatusError,
			runs:    0,
			detail:  "no free local port for 20ms",
		},
		{
			name:    "a failure without the address error with local ports to spare",
			replies: []reply{failing},
			want:    mutant.StatusKilled,
			runs:    1,
		},
	}
	root := calcModule(t)
	m := sourceFile{root, "calc/calc.go", calcPkg, calcSrc}.replacing(t, "a + b", "a - b")
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := fakeScriptedGo(t, []scripted{{marker: "a - b", replies: tt.replies}})
			probe := g.probe
			if tt.noPort {
				probe = func() error { return syscall.EADDRNOTAVAIL }
			}

			got := runner.Run(t.Context(), runner.Config{
				Root:      root,
				TempDir:   t.TempDir(),
				Timeout:   mutantTimeout,
				Baseline:  map[string]runner.Baseline{calcPkg: {HasTests: true}},
				PortProbe: probe,
				PortWait:  portWait,
			}, []mutant.Mutant{m})[0]

			runs := g.started(t, 1)[0]
			if got.Status != tt.want || runs != tt.runs {
				t.Errorf("%s (%s) after %d runs, want %s after %d", got.Status, got.Detail, runs, tt.want, tt.runs)
			}
			if (tt.detail == "") != (got.Detail == "") || !strings.Contains(got.Detail, tt.detail) {
				t.Errorf("detail %q, want one with %q", got.Detail, tt.detail)
			}
		})
	}
}

func TestRunRerunsASuspectKillAlone(t *testing.T) {
	root := calcModule(t)
	calc := sourceFile{root, "calc/calc.go", calcPkg, calcSrc}
	mutants := []mutant.Mutant{calc.replacing(t, "a + b", "a - b"), calc.replacing(t, "a + b", "a * b")}
	const (
		// wait is far above the scheduling noise of starting a go command and far below a second.
		wait = 200 * time.Millisecond
		// lag bounds how much later than its line was written the log watch can see it.
		lag = 50 * time.Millisecond
	)
	g := fakeScriptedGo(t, []scripted{
		{marker: "a - b", replies: []reply{addrFail, addrFail, passing}},
		// It is still running when the other mutant turns suspect, and it ends later.
		{marker: "a * b", replies: []reply{{events: passing.events, hold: "0.3"}}},
	})

	var results []mutant.Result
	runs := g.stamped(t, func() {
		results = runner.Run(t.Context(), runner.Config{
			Root:      root,
			TempDir:   t.TempDir(),
			Workers:   2,
			Timeout:   mutantTimeout,
			Baseline:  map[string]runner.Baseline{calcPkg: {HasTests: true}},
			PortProbe: g.probe,
			PortWait:  wait,
		}, mutants)
	})

	for _, got := range results {
		if got.Status != mutant.StatusLived {
			t.Errorf("%s: %s (%s), want LIVED", got.Mutant.ID, got.Status, got.Detail)
		}
	}
	if started := g.started(t, len(mutants)); !slices.Equal(started, []int{3, 1}) {
		t.Fatalf("runs per mutant %v, want [3 1]", started)
	}
	type runID struct{ mutant, run int }
	open := map[runID]bool{}
	starts, ends := map[runID]time.Time{}, map[runID]time.Time{}
	for _, r := range runs {
		id := runID{r.mutant, r.run}
		if !r.start {
			delete(open, id)
			ends[id] = r.at
			continue
		}
		starts[id] = r.at
		for other := range open {
			if other.run > 1 || id.run > 1 {
				t.Errorf("run %d of mutant %d started while run %d of mutant %d ran", id.run, id.mutant, other.run, other.mutant)
			}
		}
		open[id] = true
	}
	for _, gap := range []struct{ before, rerun runID }{{runID{1, 1}, runID{0, 2}}, {runID{0, 2}, runID{0, 3}}} {
		if apart := starts[gap.rerun].Sub(ends[gap.before]); apart < wait-lag {
			t.Errorf("run %d of mutant %d started %s after run %d of mutant %d ended, want %s at least",
				gap.rerun.run, gap.rerun.mutant, apart, gap.before.run, gap.before.mutant, wait)
		}
	}
}

// cachingGo is a go command that writes a file of its own to GOCACHE, as a build does, holds it for 10 to 90 ms,
// so that the runs of several workers start and end apart, and then passes TestAdd. When its file is gone before
// it ends, it fails without a result, which makes the mutant ERROR.
const cachingGo = `own="$GOCACHE/run.$$"
head -c 1000 /dev/zero > "$own"
sleep 0.0$(( $$ % 9 + 1 ))
if [ ! -f "$own" ]; then
	echo "the build cache lost a file of this run while it ran" >&2
	exit 3
fi
`

func TestRunTrimsTheBuildCache(t *testing.T) {
	const (
		mutants = 12
		// keepBytes is the size of the files in the cache before the run, which no trim removes.
		keepBytes = 110
	)
	keep := map[string]string{"README": strings.Repeat("r", 10), filepath.Join("00", "kept-d"): strings.Repeat("k", 100)}
	tests := []struct {
		name    string
		workers int
		// limit, when above 0, bounds the cache.
		limit int64
		every time.Duration
		// minLeft and maxLeft bound the number of files of mutant runs left in the cache at the end.
		minLeft, maxLeft int
	}{
		{name: "no limit", workers: 4, minLeft: mutants, maxLeft: mutants},
		{name: "a check before every run, one run at a time", workers: 1, limit: keepBytes + 1, minLeft: 1, maxLeft: 1},
		// Only the runs that started after the last trim leave their file.
		{name: "a check before every run, four runs at a time", workers: 4, limit: keepBytes + 1, minLeft: 1, maxLeft: 4},
		{name: "no check within the interval", workers: 4, limit: keepBytes + 1, every: time.Hour, minLeft: mutants, maxLeft: mutants},
	}
	root := calcModule(t)
	calc := sourceFile{root, "calc/calc.go", calcPkg, calcSrc}
	var ms []mutant.Mutant
	for i := range mutants {
		m := calc.replacing(t, "a + b", "a - b")
		m.ID += strconv.Itoa(i)
		ms = append(ms, m)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fakeGo(t, cachingGo+printed(strings.Join(passing.events, "' '"))+"exit 0\n")
			cache := t.TempDir()
			for name, content := range keep {
				path := filepath.Join(cache, name)
				if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			cfg := runner.Config{
				Root:       root,
				TempDir:    t.TempDir(),
				Workers:    tt.workers,
				Timeout:    mutantTimeout,
				Baseline:   map[string]runner.Baseline{calcPkg: {HasTests: true}},
				Env:        runner.Environment{Settings: []string{"GOCACHE=" + cache}},
				CacheCheck: tt.every,
				Warn:       func(err error) { t.Error(err) },
			}
			if tt.limit > 0 {
				bound, err := gocache.NewBound(cache, tt.limit)
				if err != nil {
					t.Fatal(err)
				}
				cfg.Cache = bound
			}

			for _, r := range runner.Run(t.Context(), cfg, ms) {
				if r.Status != mutant.StatusLived {
					t.Errorf("%s: %s (%s), want LIVED", r.Mutant.ID, r.Status, r.Detail)
				}
			}
			for name, content := range keep {
				if data, err := os.ReadFile(filepath.Join(cache, name)); err != nil || string(data) != content {
					t.Errorf("%s holds %q (%v), want it kept as it was", name, data, err)
				}
			}
			entries, err := os.ReadDir(cache)
			if err != nil {
				t.Fatal(err)
			}
			left := 0
			for _, entry := range entries {
				if strings.HasPrefix(entry.Name(), "run.") {
					left++
				}
			}
			if left < tt.minLeft || left > tt.maxLeft {
				t.Errorf("%d files of mutant runs left in the cache, want %d to %d", left, tt.minLeft, tt.maxLeft)
			}
		})
	}
}

func TestRunRechecksTimeouts(t *testing.T) {
	tests := []struct {
		name    string
		replies []reply
		recheck bool
		// cancel cancels the run once the other mutant, which runs after this one, has its verdict.
		cancel bool
		want   mutant.Status
		runs   int
	}{
		{name: "a pass on the recheck", replies: []reply{timingOut, passing}, recheck: true, want: mutant.StatusLived, runs: 2},
		{name: "a timeout on the recheck", replies: []reply{timingOut}, recheck: true, want: mutant.StatusTimedOut, runs: 2},
		{name: "no recheck", replies: []reply{timingOut, passing}, want: mutant.StatusTimedOut, runs: 1},
		{
			name:    "cancelled before the recheck",
			replies: []reply{timingOut, passing},
			recheck: true,
			cancel:  true,
			want:    mutant.StatusTimedOut,
			runs:    1,
		},
	}
	root := calcModule(t)
	calc := sourceFile{root, "calc/calc.go", calcPkg, calcSrc}
	mutants := []mutant.Mutant{calc.replacing(t, "a + b", "a - b"), calc.replacing(t, "a + b", "a * b")}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			g := fakeScriptedGo(t, []scripted{{marker: "a - b", replies: tt.replies}, {marker: "a * b", replies: []reply{passing}}})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var startedAtDone []int
			done := func() {
				runs := g.started(t, len(mutants))
				startedAtDone = append(startedAtDone, runs[0]+runs[1])
				if tt.cancel {
					cancel()
				}
			}

			results := runner.Run(ctx, runner.Config{
				Root:     root,
				TempDir:  t.TempDir(),
				Timeout:  mutantTimeout,
				Baseline: map[string]runner.Baseline{calcPkg: {HasTests: true}},
				Recheck:  tt.recheck,
				Done:     done,
			}, mutants)

			runs := g.started(t, len(mutants))
			if got := results[0]; got.Status != tt.want || runs[0] != tt.runs {
				t.Errorf("%s (%s) after %d runs, want %s after %d", got.Status, got.Detail, runs[0], tt.want, tt.runs)
			}
			if got := results[1]; got.Status != mutant.StatusLived {
				t.Errorf("the other mutant: %s (%s), want LIVED", got.Status, got.Detail)
			}
			if len(startedAtDone) != len(mutants) || startedAtDone[len(startedAtDone)-1] != runs[0]+runs[1] {
				t.Errorf("Done saw %v runs started, want a call per mutant, the last after all %d runs",
					startedAtDone, runs[0]+runs[1])
			}
		})
	}
}
