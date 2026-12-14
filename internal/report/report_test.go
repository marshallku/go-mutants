package report_test

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/report"
)

func result(status mutant.Status, hint mutant.Hint) mutant.Result {
	return mutant.Result{Mutant: mutant.Mutant{ID: "f.go:F:CALL_DROP:1", Hint: hint}, Status: status}
}

func TestExitCode(t *testing.T) {
	tests := []struct {
		name    string
		results []mutant.Result
		want    int
	}{
		{"no mutants", nil, report.ExitClean},
		{"killed", []mutant.Result{result(mutant.StatusKilled, "")}, report.ExitClean},
		{"timed out", []mutant.Result{result(mutant.StatusTimedOut, "")}, report.ExitClean},
		{"not viable", []mutant.Result{result(mutant.StatusNotViable, "")}, report.ExitClean},
		{"skipped", []mutant.Result{result(mutant.StatusSkipped, "")}, report.ExitClean},
		{"killed with output hint", []mutant.Result{result(mutant.StatusKilled, mutant.HintOutput)}, report.ExitClean},
		{"lived with output hint", []mutant.Result{result(mutant.StatusLived, mutant.HintOutput)}, report.ExitClean},
		{"lived", []mutant.Result{result(mutant.StatusLived, "")}, report.ExitGaps},
		{"not covered", []mutant.Result{result(mutant.StatusNotCovered, "")}, report.ExitGaps},
		{"not covered with output hint", []mutant.Result{result(mutant.StatusNotCovered, mutant.HintOutput)}, report.ExitClean},
		{"gap after a clean result", []mutant.Result{result(mutant.StatusKilled, ""), result(mutant.StatusLived, "")}, report.ExitGaps},
		{"error", []mutant.Result{result(mutant.StatusError, "")}, report.ExitUnmeasurable},
		{"error after a gap", []mutant.Result{result(mutant.StatusLived, ""), result(mutant.StatusError, "")}, report.ExitUnmeasurable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := report.ExitCode(report.Run{Results: tt.results}); got != tt.want {
				t.Errorf("ExitCode = %d, want %d", got, tt.want)
			}
		})
	}
	outputAsGap := []struct {
		name   string
		result mutant.Result
		want   int
	}{
		{"lived with output hint", result(mutant.StatusLived, mutant.HintOutput), report.ExitGaps},
		{"not covered with output hint", result(mutant.StatusNotCovered, mutant.HintOutput), report.ExitGaps},
		{"killed with output hint", result(mutant.StatusKilled, mutant.HintOutput), report.ExitClean},
	}
	for _, tt := range outputAsGap {
		t.Run("output is a gap/"+tt.name, func(t *testing.T) {
			run := report.Run{Results: []mutant.Result{tt.result}, OutputIsGap: true}
			if got := report.ExitCode(run); got != tt.want {
				t.Errorf("ExitCode = %d, want %d", got, tt.want)
			}
		})
	}
}

const (
	storeAbs = "/mod/store/store.go"
	storeSrc = "package store\n\nfunc Save(db *DB) {\n\tdb.Flush()\n\tfmt.Println(\"saved\")\n}\n\nvar opts = Options{Retry: 3}\n"
	mainAbs  = "/mod/main.go"
	mainSrc  = "package main\n\nfunc main() {\n\trun()\n}\n"
)

// fixtureRun holds a mutant for every report section, plus a killed and a skipped one that no section lists,
// deliberately unsorted.
func fixtureRun() report.Run {
	flush := mutant.Edit{Start: 35, End: 47}
	printSaved := mutant.Edit{Start: 47, End: 69}
	retry := mutant.Edit{Start: 91, End: 99}
	run := mutant.Edit{Start: 28, End: 35}
	return report.Run{
		Results: []mutant.Result{
			{
				Mutant: mutant.Mutant{ID: "store/store.go:_:FIELD_DROP:1", Kind: "FIELD_DROP", Func: "_", File: "store/store.go",
					Abs: storeAbs, Line: 8, Edits: []mutant.Edit{retry}},
				Status: mutant.StatusLived, Tests: []string{"./store"}, Elapsed: 1500 * time.Millisecond,
			},
			{
				Mutant: mutant.Mutant{ID: "store/store.go:Save:CALL_DROP:2", Kind: "CALL_DROP", Func: "Save", File: "store/store.go",
					Abs: storeAbs, Line: 5, Edits: []mutant.Edit{printSaved}, Hint: mutant.HintOutput},
				Status: mutant.StatusLived, Tests: []string{"./store"}, Elapsed: 900 * time.Millisecond,
			},
			{
				Mutant: mutant.Mutant{ID: "store/store.go:Save:CALL_DROP:1", Kind: "CALL_DROP", Func: "Save", File: "store/store.go",
					Abs: storeAbs, Line: 4, Edits: []mutant.Edit{flush}},
				Status: mutant.StatusKilled, Tests: []string{"./store"}, Elapsed: 800 * time.Millisecond,
				KilledBy: []string{"TestSave", "TestSave/flushes"},
				Failure:  "=== RUN   TestSave/flushes\n    store_test.go:12: <nothing flushed>\n",
			},
			{
				Mutant: mutant.Mutant{ID: "store/store.go:Save:CALL_DROP:4", Kind: "CALL_DROP", Func: "Save", File: "store/store.go",
					Abs: storeAbs, Line: 4, Edits: []mutant.Edit{flush}},
				Status: mutant.StatusLived, Tests: []string{"./store"}, Elapsed: 700 * time.Millisecond,
			},
			{
				Mutant: mutant.Mutant{ID: "main.go:main:CALL_DROP:1", Kind: "CALL_DROP", Func: "main", File: "main.go",
					Abs: mainAbs, Line: 4, Edits: []mutant.Edit{run}},
				Status: mutant.StatusNotCovered,
			},
			{
				Mutant: mutant.Mutant{ID: "store/store.go:Save:CALL_DROP:3", Kind: "CALL_DROP", Func: "Save", File: "store/store.go",
					Abs: storeAbs, Line: 4, Edits: []mutant.Edit{flush}},
				Status: mutant.StatusError, Tests: []string{"./store"}, Detail: "go test reported no result:\nboom",
			},
			{
				Mutant: mutant.Mutant{ID: "main.go:main:CALL_DROP:2", Kind: "CALL_DROP", Func: "main", File: "main.go",
					Abs: mainAbs, Line: 4, Edits: []mutant.Edit{run}},
				Status: mutant.StatusSkipped,
			},
		},
		Sources:        map[string][]byte{storeAbs: []byte(storeSrc), mainAbs: []byte(mainSrc)},
		Discarded:      3,
		FilterDisabled: []string{"example.com/mod/cgo", "example.com/mod/sys"},
	}
}

func TestWriteJSON(t *testing.T) {
	var out strings.Builder
	if err := report.WriteJSON(&out, fixtureRun()); err != nil {
		t.Fatalf("WriteJSON: %v", err)
	}
	want := `{"id":"main.go:main:CALL_DROP:1","status":"NOT_COVERED","kind":"CALL_DROP","file":"main.go","line":4,"diff":"@@ -4 +3,0 @@\n-\trun()\n","tests":[],"hint":null,"elapsedMs":0}
{"id":"main.go:main:CALL_DROP:2","status":"SKIPPED","kind":"CALL_DROP","file":"main.go","line":4,"diff":"@@ -4 +3,0 @@\n-\trun()\n","tests":[],"hint":null,"elapsedMs":0}
{"id":"store/store.go:Save:CALL_DROP:1","status":"KILLED","kind":"CALL_DROP","file":"store/store.go","line":4,"diff":"@@ -4 +3,0 @@\n-\tdb.Flush()\n","tests":["./store"],"hint":null,"elapsedMs":800,"killedBy":["TestSave","TestSave/flushes"],"failure":"=== RUN   TestSave/flushes\n    store_test.go:12: <nothing flushed>\n"}
{"id":"store/store.go:Save:CALL_DROP:3","status":"ERROR","kind":"CALL_DROP","file":"store/store.go","line":4,"diff":"@@ -4 +3,0 @@\n-\tdb.Flush()\n","tests":["./store"],"hint":null,"elapsedMs":0,"detail":"go test reported no result:\nboom"}
{"id":"store/store.go:Save:CALL_DROP:4","status":"LIVED","kind":"CALL_DROP","file":"store/store.go","line":4,"diff":"@@ -4 +3,0 @@\n-\tdb.Flush()\n","tests":["./store"],"hint":null,"elapsedMs":700}
{"id":"store/store.go:Save:CALL_DROP:2","status":"LIVED","kind":"CALL_DROP","file":"store/store.go","line":5,"diff":"@@ -5 +4,0 @@\n-\tfmt.Println(\"saved\")\n","tests":["./store"],"hint":"output","elapsedMs":900}
{"id":"store/store.go:_:FIELD_DROP:1","status":"LIVED","kind":"FIELD_DROP","file":"store/store.go","line":8,"diff":"@@ -8 +8 @@\n-var opts = Options{Retry: 3}\n+var opts = Options{}\n","tests":["./store"],"hint":null,"elapsedMs":1500}
`
	if out.String() != want {
		t.Errorf("WriteJSON:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestWriteText(t *testing.T) {
	var out strings.Builder
	if err := report.WriteText(&out, fixtureRun()); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	want := `Gaps (3):
  main.go: main (1)
    main.go:main:CALL_DROP:1  NOT_COVERED
      main.go:4
      @@ -4 +3,0 @@
      -	run()
  store/store.go: Save (1)
    store/store.go:Save:CALL_DROP:4  LIVED
      store/store.go:4
      @@ -4 +3,0 @@
      -	db.Flush()
  store/store.go: _ (1)
    store/store.go:_:FIELD_DROP:1  LIVED
      store/store.go:8
      @@ -8 +8 @@
      -var opts = Options{Retry: 3}
      +var opts = Options{}

Output not verified (1):
  store/store.go: Save (1)
    store/store.go:Save:CALL_DROP:2  LIVED
      store/store.go:5
      @@ -5 +4,0 @@
      -	fmt.Println("saved")

Errors (1):
  store/store.go: Save (1)
    store/store.go:Save:CALL_DROP:3  ERROR
      store/store.go:4
      go test reported no result:
      boom
      @@ -4 +3,0 @@
      -	db.Flush()

7 mutants: KILLED 1, LIVED 3, NOT_COVERED 1, ERROR 1, SKIPPED 1
Pre-filter discarded 3 candidates.
Pre-filter disabled for: example.com/mod/cgo, example.com/mod/sys
`
	if out.String() != want {
		t.Errorf("WriteText:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestWriteTextPending(t *testing.T) {
	run := mutant.Edit{Start: 28, End: 35}
	listed := report.Run{
		Results: []mutant.Result{
			{
				Mutant: mutant.Mutant{ID: "main.go:main:CALL_DROP:2", Kind: "CALL_DROP", Func: "main", File: "main.go",
					Abs: mainAbs, Line: 4, Edits: []mutant.Edit{run}},
				Status: mutant.StatusSkipped, Detail: "fixture",
			},
			{
				Mutant: mutant.Mutant{ID: "main.go:main:CALL_DROP:1", Kind: "CALL_DROP", Func: "main", File: "main.go",
					Abs: mainAbs, Line: 4, Edits: []mutant.Edit{run}},
				Status: mutant.StatusPending,
			},
			{
				Mutant: mutant.Mutant{ID: "main.go:main:PATCH:0a1b2c3d", Kind: mutant.KindPatch, Func: "main", File: "main.go",
					Abs: mainAbs, Line: 4, Edits: []mutant.Edit{run}, Why: "nothing checks\nthat main runs"},
				Status: mutant.StatusPending,
			},
		},
		Sources: map[string][]byte{mainAbs: []byte(mainSrc)},
	}
	var out strings.Builder
	if err := report.WriteText(&out, listed); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	want := `Pending (2):
  main.go: main (2)
    main.go:main:CALL_DROP:1  PENDING
      main.go:4
      @@ -4 +3,0 @@
      -	run()
    main.go:main:PATCH:0a1b2c3d  PENDING
      main.go:4
      why: nothing checks
      that main runs
      @@ -4 +3,0 @@
      -	run()

3 mutants: SKIPPED 1, PENDING 2
`
	if out.String() != want {
		t.Errorf("WriteText:\n%s\nwant:\n%s", out.String(), want)
	}
}

func TestWriteTextPreFilterSummary(t *testing.T) {
	tests := []struct {
		discarded int
		want      string
	}{
		{0, "1 mutants: KILLED 1\n"},
		{1, "1 mutants: KILLED 1\nPre-filter discarded 1 candidate.\n"},
		{2, "1 mutants: KILLED 1\nPre-filter discarded 2 candidates.\n"},
	}
	for _, tt := range tests {
		var out strings.Builder
		run := report.Run{Results: []mutant.Result{result(mutant.StatusKilled, "")}, Discarded: tt.discarded}
		if err := report.WriteText(&out, run); err != nil {
			t.Fatalf("WriteText: %v", err)
		}
		if out.String() != tt.want {
			t.Errorf("%d discarded: WriteText = %q, want %q", tt.discarded, out.String(), tt.want)
		}
	}
}

var errFull = errors.New("disk full")

type fullWriter struct{}

func (fullWriter) Write([]byte) (int, error) { return 0, errFull }

func TestWriteFails(t *testing.T) {
	gap := func(sources map[string][]byte, edit mutant.Edit) report.Run {
		return report.Run{
			Results: []mutant.Result{{
				Mutant: mutant.Mutant{ID: "main.go:main:CALL_DROP:1", Kind: "CALL_DROP", Func: "main", File: "main.go",
					Abs: mainAbs, Line: 4, Edits: []mutant.Edit{edit}},
				Status: mutant.StatusLived,
			}},
			Sources: sources,
		}
	}
	writers := []struct {
		name  string
		write func(io.Writer, report.Run) error
	}{
		{"WriteJSON", report.WriteJSON},
		{"WriteText", report.WriteText},
	}
	tests := []struct {
		name string
		run  report.Run
		w    io.Writer
		// want is the error the writer must pass on; nil accepts any error.
		want error
	}{
		{"source missing", gap(map[string][]byte{}, mutant.Edit{Start: 28, End: 35}), &strings.Builder{}, nil},
		{"edit past the end of the source", gap(map[string][]byte{mainAbs: []byte(mainSrc)}, mutant.Edit{Start: 28, End: 99}),
			&strings.Builder{}, nil},
		{"writer fails", fixtureRun(), fullWriter{}, errFull},
	}
	for _, w := range writers {
		for _, tt := range tests {
			t.Run(w.name+"/"+tt.name, func(t *testing.T) {
				err := w.write(tt.w, tt.run)
				if err == nil || tt.want != nil && !errors.Is(err, tt.want) {
					t.Errorf("%s = %v, want an error (%v)", w.name, err, tt.want)
				}
			})
		}
	}
}

func TestWriteTextOutputAsGap(t *testing.T) {
	run := fixtureRun()
	run.OutputIsGap = true
	var out strings.Builder
	if err := report.WriteText(&out, run); err != nil {
		t.Fatalf("WriteText: %v", err)
	}
	want := `Gaps (4):
  main.go: main (1)
    main.go:main:CALL_DROP:1  NOT_COVERED
      main.go:4
      @@ -4 +3,0 @@
      -	run()
  store/store.go: Save (2)
    store/store.go:Save:CALL_DROP:4  LIVED
      store/store.go:4
      @@ -4 +3,0 @@
      -	db.Flush()
    store/store.go:Save:CALL_DROP:2  LIVED
      store/store.go:5
      @@ -5 +4,0 @@
      -	fmt.Println("saved")
  store/store.go: _ (1)
    store/store.go:_:FIELD_DROP:1  LIVED
      store/store.go:8
      @@ -8 +8 @@
      -var opts = Options{Retry: 3}
      +var opts = Options{}

Errors (1):
  store/store.go: Save (1)
    store/store.go:Save:CALL_DROP:3  ERROR
      store/store.go:4
      go test reported no result:
      boom
      @@ -4 +3,0 @@
      -	db.Flush()

7 mutants: KILLED 1, LIVED 3, NOT_COVERED 1, ERROR 1, SKIPPED 1
Pre-filter discarded 3 candidates.
Pre-filter disabled for: example.com/mod/cgo, example.com/mod/sys
`
	if out.String() != want {
		t.Errorf("WriteText:\n%s\nwant:\n%s", out.String(), want)
	}
}
