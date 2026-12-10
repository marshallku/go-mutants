package runner_test

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/runner"
	"github.com/marshallku/go-mutants/internal/testmod"
)

const (
	floodPkg = testmod.ModulePath + "/flood"
	herdPkg  = testmod.ModulePath + "/herd"
	basePkg  = testmod.ModulePath + "/base"
	userPkg  = testmod.ModulePath + "/user"

	floodSrc = `package flood

func Lines() int {
	return 1
}

func Width() int {
	return 1023
}
`
	floodTests = `package flood

import (
	"fmt"
	"strings"
	"testing"
)

func TestFlood(t *testing.T) {
	line := strings.Repeat("x", Width())
	for range Lines() {
		fmt.Println(line)
	}
	if Lines() != 1 || Width() != 1023 {
		t.Errorf("printed %d lines of %d bytes", Lines(), Width())
	}
}
`
	herdSrc = `package herd

func Size() int {
	return 0
}
`
	herdTests = `package herd

import "testing"

func TestHerd(t *testing.T) {
	gate := make(chan struct{})
	for range Size() {
		go func() { <-gate }()
	}
	if Size() > 0 {
		<-gate
	}
}
`
	baseSrc = `package base

const Slots = 4 - 2

func Rounds() int {
	return 1
}

func Label() string {
	return "base"
}
`
	baseTests = `package base

import "testing"

func TestLabel(t *testing.T) {
	if Label() != "base" {
		t.Errorf("Label() = %q", Label())
	}
}
`
	userSrc = `package user

import "example.com/fixture/base"

var table [8 / base.Slots]int

func Spin() int {
	n := len(table)
	for i := 0; i != base.Rounds(); i++ {
		n++
	}
	return n
}
`
	userTests = `package user

import "testing"

func TestSpin(t *testing.T) {
	if got := Spin(); got != 5 {
		t.Errorf("Spin() = %d, want 5", got)
	}
}
`
	// maxMemoryGrowth is far below the output of any mutant that floods.
	maxMemoryGrowth = 16 << 20
	// floodTimeout leaves a loaded machine the time to pipe the flood through go test.
	floodTimeout = time.Minute
)

// memoryGrowth returns how much memory this process obtained from the operating system during run. The runtime
// keeps what it obtained, so the growth bounds the peak however much of it is garbage again afterwards.
func memoryGrowth(run func()) int64 {
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	run()
	runtime.ReadMemStats(&after)
	return int64(after.Sys) - int64(before.Sys)
}

func TestRunOutputVolume(t *testing.T) {
	root := testmod.Write(t, map[string]string{
		"flood/flood.go":      floodSrc,
		"flood/flood_test.go": floodTests,
		"herd/herd.go":        herdSrc,
		"herd/herd_test.go":   herdTests,
	})
	flood := sourceFile{root, "flood/flood.go", floodPkg, floodSrc}
	herd := sourceFile{root, "herd/herd.go", herdPkg, herdSrc}
	tests := []struct {
		name    string
		mutant  mutant.Mutant
		timeout time.Duration
		want    mutant.Status
		// killedBy is the only test of the mutant's package when it must fail.
		killedBy []string
	}{
		{
			name:     "64 MiB in lines of 1 KiB",
			mutant:   flood.replacing(t, "return 1\n", "return 65536\n"),
			timeout:  floodTimeout,
			want:     mutant.StatusKilled,
			killedBy: []string{"TestFlood"},
		},
		{
			name:     "one line of 32 MiB",
			mutant:   flood.replacing(t, "return 1023", "return 33554432"),
			timeout:  floodTimeout,
			want:     mutant.StatusKilled,
			killedBy: []string{"TestFlood"},
		},
		{
			// The timeout panic prints the stack of every goroutine after the line that names the timeout.
			name:    "timeout with 4000 goroutines",
			mutant:  herd.replacing(t, "return 0", "return 4000"),
			timeout: mutantTimeout,
			want:    mutant.StatusTimedOut,
		},
	}
	temp := t.TempDir()
	baseline, err := runner.RunBaseline(t.Context(), runner.Suite{Root: root, TempDir: temp, Packages: []string{floodPkg, herdPkg}})
	if err != nil {
		t.Fatalf("RunBaseline: %v", err)
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := runner.Config{Root: root, TempDir: temp, Timeout: tt.timeout, Baseline: baseline}
			var got mutant.Result
			grown := memoryGrowth(func() {
				got = runner.Run(t.Context(), cfg, []mutant.Mutant{tt.mutant})[0]
			})
			if got.Status != tt.want || !slices.Equal(got.KilledBy, tt.killedBy) {
				t.Errorf("%s by %q (%s), want %s by %q", got.Status, got.KilledBy, got.Detail, tt.want, tt.killedBy)
			}
			if grown > maxMemoryGrowth {
				t.Errorf("memory grew by %d bytes while reading the output, want at most %d", grown, maxMemoryGrowth)
			}
		})
	}
}

func TestRunWithDependents(t *testing.T) {
	root := testmod.Write(t, map[string]string{
		"base/base.go":      baseSrc,
		"base/base_test.go": baseTests,
		"user/user.go":      userSrc,
		"user/user_test.go": userTests,
	})
	base := sourceFile{root, "base/base.go", basePkg, baseSrc}
	endless := base.replacing(t, "return 1", "return -1")
	mislabelled := base.replacing(t, `"base"`, `"bass"`)
	both := endless
	both.Edits = append(slices.Clone(endless.Edits), mislabelled.Edits...)
	tests := []struct {
		name     string
		mutant   mutant.Mutant
		want     mutant.Status
		killedBy []string
	}{
		// The package still compiles and its own test passes, but the array of its importer gets a zero divisor.
		{"only the importer fails to build", base.replacing(t, "4 - 2", "4 - 4"), mutant.StatusNotViable, nil},
		{"only the importer's test hangs", endless, mutant.StatusTimedOut, nil},
		{"a failed test decides before a hanging one", both, mutant.StatusKilled, []string{"./base:TestLabel"}},
	}
	var mutants []mutant.Mutant
	for _, tt := range tests {
		mutants = append(mutants, tt.mutant)
	}
	temp := t.TempDir()
	baseline, err := runner.RunBaseline(t.Context(), runner.Suite{Root: root, TempDir: temp, Packages: []string{basePkg, userPkg}})
	if err != nil {
		t.Fatalf("RunBaseline: %v", err)
	}

	results := runner.Run(t.Context(), runner.Config{
		Root:       root,
		TempDir:    temp,
		Workers:    len(mutants),
		Timeout:    mutantTimeout,
		Dependents: map[string][]string{basePkg: {userPkg}},
		Baseline:   baseline,
	}, mutants)

	for i, tt := range tests {
		got := results[i]
		if got.Status != tt.want || !slices.Equal(got.KilledBy, tt.killedBy) {
			t.Errorf("%s: %s by %q (%s), want %s by %q", tt.name, got.Status, got.KilledBy, got.Detail, tt.want, tt.killedBy)
		}
		if want := []string{"./base", "./user"}; !slices.Equal(got.Tests, want) {
			t.Errorf("%s: Tests = %q, want %q", tt.name, got.Tests, want)
		}
	}
}
