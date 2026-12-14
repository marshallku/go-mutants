//go:build unix

package runner_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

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
