package mutator_test

import (
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"github.com/marshallku/go-mutants/internal/mutant"
	"github.com/marshallku/go-mutants/internal/mutator"
	"github.com/marshallku/go-mutants/internal/source"
	"github.com/marshallku/go-mutants/internal/testmod"
)

type generated struct {
	ID   string
	Line int
	Hint mutant.Hint
	Diff string
}

func deleted(line int, text string) string {
	return fmt.Sprintf("@@ -%d +%d,0 @@\n-%s\n", line, line-1, text)
}

func replaced(line int, before, after string) string {
	return fmt.Sprintf("@@ -%d +%d @@\n-%s\n+%s\n", line, line, before, after)
}

const errorBranchSrc = `package eb

import "errors"

type myErr struct{}

func (*myErr) Error() string { return "" }

func run() error { return errors.New("x") }

func find() *myErr { return nil }

func positive(p *int) error {
	if err := run(); err != nil {
		return err
	}
	err := run()
	if nil != err {
		return err
	}
	if p != nil {
		return nil
	}
	if e := find(); e != nil {
		return e
	}
	if err != nil && p != nil {
		return err
	}
	if err == nil {
		return nil
	}
	if p == nil {
		return nil
	} else if (err != nil) {
		return err
	}
	return nil
}

type result struct{ err error }

func field(r result) error {
	if r.err != nil {
		return r.err
	}
	return nil
}
`

const stdStreamErrorSrc = `package eq

import (
	"fmt"
	"io"
	"os"
)

func emit(w io.Writer) error {
	if _, err := fmt.Println("a"); err != nil {
		return err
	}
	_, err := fmt.Fprintf(os.Stdout, "b")
	if err != nil {
		return err
	}
	if _, err := os.Stderr.WriteString("c"); err != nil {
		return err
	}
	if _, err := fmt.Fprintln(w, "d"); err != nil {
		return err
	}
	if _, err := w.Write(nil); err != nil {
		return err
	}
	_, err = fmt.Fprint(os.Stderr, "e")
	w = io.Discard
	if err != nil {
		return err
	}
	_, err = fmt.Print("f")
	if err = other(); err != nil {
		return err
	}
	_, werr := fmt.Print("g")
	if err != nil {
		return werr
	}
	_, err = fmt.Print("h")
	if n := len("h"); err != nil {
		return fmt.Errorf("%d: %w", n, err)
	}
	err = io.EOF
	if err != nil {
		return err
	}
	if err := check(); err != nil {
		return err
	}
	return nil
}

func other() error { return nil }

var check = func() error { return nil }
`

const callDropSrc = `package cd

import "sync"

type store struct {
	mu     sync.Mutex
	wg     sync.WaitGroup
	items  map[string]int
	notify func()
}

type guarded struct{ sync.Mutex }

func (s *store) save(k string) int {
	s.items[k]++
	return 0
}

func (s *store) Put(k string, flag bool, g *guarded) {
	s.mu.Lock()
	defer s.mu.Unlock()
	g.Lock()
	s.save(k)
	if flag { s.save(k) }
	if flag {
		panic("boom")
	}
	s.notify()
	go s.save(k)
	delete(s.items, k)
	s.wg.Wait()
	func() { s.save(k) }()
	s.save(k) // trailing comment
	s.save(k); s.save(k)
	(s.save(k))
	<-make(chan int)
	sync.OnceFunc(s.notify)
}
`

const outputHintSrc = `package oh

import (
	"fmt"
	"io"
	"log"
	"log/slog"
	"os"
)

type app struct {
	logger *slog.Logger
	out    io.Writer
	logf   func(string)
	Stdout io.Writer
}

func (a *app) logEvent() {}

func (a *app) Printout() {}

func (a *app) flush() {}

func (a *app) run() {
	fmt.Println("a")
	fmt.Fprintf(os.Stderr, "b")
	fmt.Fprintf(a.out, "c")
	println("d")
	log.Fatal("e")
	a.logger.Info("f")
	slog.Warn("g")
	a.logEvent()
	a.Printout()
	a.flush()
	fmt.Fprint(os.Stdout, "h")
	a.logf("i")
	fmt.Sprint("j")
	fmt.Fprint(os.Stdin, "k")
	fmt.Fprint(a.Stdout, "l")
	a.login()
	a.printer()
	a.log_event()
	a.logln()
	a.Log()
	a.pop()
	a.jog()
}

func (a *app) login() {}

func (a *app) printer() {}

func (a *app) log_event() {}

func (a *app) logln() {}

func (a *app) Log() {}

func (a *app) pop() {}

func (a *app) jog() {}
`

const fieldDropSrc = `package fd

type opts struct {
	Name   string
	Strict bool
	Count  int
	Next   *opts
	Any    any
}

type point struct{ X, Y int }

func build(strict bool) opts {
	return opts{
		Name:   "x",
		Strict: strict,
		Count:  0,
		Next:   nil,
		Any:    0,
	}
}

func inline() []opts {
	return []opts{
		{Name: "a", Strict: true},
		{Name: "", Strict: false, Count: 1},
		{Any: nil, Count: (0)},
	}
}

func labels() map[string]int {
	return map[string]int{
		"a": 0,
		"b": 1,
	}
}

func nested() []*opts {
	return []*opts{{Name: "p", Next: &opts{Count: 2}, Count: 3}}
}

func unkeyed() (point, []int, [2]string) {
	return point{1, 2}, []int{1, 2}, [2]string{0: "a", 1: "b"}
}
`

const returnFlipSrc = `package rf

func check(n int) (bool, error) {
	if n > 0 {
		return true, nil
	}
	return (false), nil
}

func shadow() bool {
	true := false
	return true
}

func pair() (bool, bool) {
	return func() bool { return false }(), true
}

func expr(a bool) bool {
	return !a
}

func both() (bool, bool) {
	return true, false
}
`

const numberingSrc = `package num

type T[K comparable] struct{}

func notify() {}

var hook = func() { notify() }

func (t *T[K]) Run() {
	notify()
	func() { notify() }()
}

func (T[K]) Stop() bool {
	notify()
	return true
}

func init() { notify() }

func init() {
	notify()
}

type U[K comparable, V any] struct{}

func (u *U[K, V]) Go() { notify() }
`

const zeroConstantSrc = `package fz

const (
	none    = 0
	empty   = ""
	off     = false
	initial = 1
)

type conf struct {
	Retries int
	Label   string
	Debug   bool
	Ratio   float64
	Any     any
}

func defaults() conf {
	return conf{
		Retries: none,
		Label:   empty,
		Debug:   off,
		Ratio:   0.0,
		Any:     none,
	}
}

func tuned() conf {
	return conf{
		Retries: initial,
		Label:   empty + "x",
		Debug:   !off,
		Ratio:   1 - 1,
		Any:     nil,
	}
}
`

const cancelFuncSrc = `package dc

import (
	"context"
	"time"
)

type release func()

func fetch(ctx context.Context, unlock func(), free release) error {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	var stop context.CancelFunc = cancel
	defer stop()
	defer unlock()
	defer free()
	return ctx.Err()
}

func watch(ctx context.Context, done chan<- error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	go func() {
		<-ctx.Done()
		done <- ctx.Err()
	}()
}
`

const clampSrc = `package cl

type window struct {
	lo, hi int
	seen   map[string]int
}

func clamp(n, limit int, ratio, top float64, name, floor string, w *window) (int, float64, string) {
	if n > limit {
		n = limit
	}
	if limit < n {
		n = limit
	}
	if (w.lo >= w.hi) {
		w.hi = w.lo
	}
	if name <= floor {
		name = floor
	}
	if ratio > top {
		ratio = top
	}
	if n > limit {
		n = limit
		w.lo++
	}
	if n < limit {
		n = limit
	} else {
		n--
	}
	if n > limit {
		n = limit + 1
	}
	if n > limit {
		w.hi = limit
	}
	if n > limit {
		n += limit
	}
	if w.seen[name] < n {
		w.seen[name] = n
	}
	if n > next() {
		n = next()
	}
	if n > 0 && n > limit {
		n = limit
	}
	if limit < n {
		n = limit + 1
	}
	return n, ratio, name
}

func next() int { return 1 }
`

const typeExprSrc = `package ty

type number interface {
	~int | ~int64 | ~float64
}

type text interface{ ~string }

type ordered interface {
	~int | ~string
}

func sum[N number](a, b N) N {
	return a + b
}

func join[S text](a, b S) S {
	return a + b
}

func merge[T ordered](a, b T) T {
	a += b
	return a + b
}

func mask[N ~int | ~uint](a, b N) N {
	return a | b
}
`

const outputGuardSrc = `package og

import (
	"fmt"
	"log"
)

func report(n, max int, err error, verbose bool) int {
	if err != nil {
		log.Printf("failed: %v", err)
	}
	if n > max && verbose {
		fmt.Println("over")
		log.Print(n)
	}
	if n > max {
		fmt.Println("over")
		n = max
	}
	if n == 0 {
		fmt.Println("empty")
	} else {
		n--
	}
	if err != nil {
		return -1
	}
	for i := 0; i < n; i++ {
		fmt.Println(i)
	}
	if verbose {
		if n >= max {
			println(n)
		}
	}
	return n
}

func audit(names []string, limit int64, verbose bool) {
	if attempts() > 0 {
		fmt.Println("retrying")
	}
	if verbose && attempts() > 0 {
		fmt.Println("attempted")
	}
	if err := flush(); err != nil {
		log.Print(err)
	}
	if len(names) > int(limit) {
		fmt.Println("too many")
	}
}

func attempts() int { return 1 }

func flush() error { return nil }

func tally(n, max int, ch <-chan int) func(a, b int) bool {
	if n > max {
		flush()
	}
	if <-ch > max {
		fmt.Println("received")
	}
	return func(a, b int) bool { return a < b }
}
`

func TestGenerate(t *testing.T) {
	const (
		nestedLine = "\treturn []*opts{{Name: \"p\", Next: &opts{Count: 2}, Count: 3}}"
		pairLine   = "\treturn func() bool { return false }(), true"
		twoCalls   = "\ts.save(k); s.save(k)"

		valuesLine    = "\treturn n * 2, name, n > 0 || ok, nil"
		refsLine      = "\treturn p, []int{}, map[string]int{}, func() {}, 0, l"
		withValueLine = "\trun(context.WithValue(child, key{}, 1), 3)"
		sorterLine    = "\treturn func(a, b int) bool { return a < b }"
	)
	tests := []struct {
		dir string
		// kinds are the kinds under test; want lists every mutant of those kinds and no other.
		kinds []mutant.Kind
		src   string
		want  []generated
	}{
		{
			dir:   "eb",
			kinds: []mutant.Kind{"ERROR_BRANCH_SKIP"},
			src:   errorBranchSrc,
			want: []generated{
				{ID: "eb/p.go:positive:ERROR_BRANCH_SKIP:1", Line: 14, Diff: replaced(14,
					"\tif err := run(); err != nil {",
					"\tif err := run(); err != nil && false {")},
				{ID: "eb/p.go:positive:ERROR_BRANCH_SKIP:2", Line: 18, Diff: replaced(18,
					"\tif nil != err {",
					"\tif nil != err && false {")},
				{ID: "eb/p.go:positive:ERROR_BRANCH_SKIP:3", Line: 35, Diff: replaced(35,
					"\t} else if (err != nil) {",
					"\t} else if (err != nil) && false {")},
				{ID: "eb/p.go:field:ERROR_BRANCH_SKIP:1", Line: 44, Diff: replaced(44,
					"\tif r.err != nil {",
					"\tif r.err != nil && false {")},
			},
		},
		{
			dir:   "eq",
			kinds: []mutant.Kind{"ERROR_BRANCH_SKIP"},
			src:   stdStreamErrorSrc,
			want: []generated{
				{ID: "eq/p.go:emit:ERROR_BRANCH_SKIP:4", Line: 20, Diff: replaced(20,
					"\tif _, err := fmt.Fprintln(w, \"d\"); err != nil {",
					"\tif _, err := fmt.Fprintln(w, \"d\"); err != nil && false {")},
				{ID: "eq/p.go:emit:ERROR_BRANCH_SKIP:5", Line: 23, Diff: replaced(23,
					"\tif _, err := w.Write(nil); err != nil {",
					"\tif _, err := w.Write(nil); err != nil && false {")},
				{ID: "eq/p.go:emit:ERROR_BRANCH_SKIP:6", Line: 28, Diff: replaced(28,
					"\tif err != nil {",
					"\tif err != nil && false {")},
				{ID: "eq/p.go:emit:ERROR_BRANCH_SKIP:7", Line: 32, Diff: replaced(32,
					"\tif err = other(); err != nil {",
					"\tif err = other(); err != nil && false {")},
				{ID: "eq/p.go:emit:ERROR_BRANCH_SKIP:8", Line: 36, Diff: replaced(36,
					"\tif err != nil {",
					"\tif err != nil && false {")},
				{ID: "eq/p.go:emit:ERROR_BRANCH_SKIP:10", Line: 44, Diff: replaced(44,
					"\tif err != nil {",
					"\tif err != nil && false {")},
				{ID: "eq/p.go:emit:ERROR_BRANCH_SKIP:11", Line: 47, Diff: replaced(47,
					"\tif err := check(); err != nil {",
					"\tif err := check(); err != nil && false {")},
			},
		},
		{
			dir:   "cd",
			kinds: []mutant.Kind{"CALL_DROP"},
			src:   callDropSrc,
			want: []generated{
				{ID: "cd/p.go:store.Put:CALL_DROP:1", Line: 23, Diff: deleted(23, "\ts.save(k)")},
				{ID: "cd/p.go:store.Put:CALL_DROP:2", Line: 24, Diff: replaced(24,
					"\tif flag { s.save(k) }",
					"\tif flag {  }")},
				{ID: "cd/p.go:store.Put:CALL_DROP:3", Line: 28, Diff: deleted(28, "\ts.notify()")},
				{ID: "cd/p.go:store.Put:CALL_DROP:4", Line: 30, Diff: deleted(30, "\tdelete(s.items, k)")},
				{ID: "cd/p.go:store.Put:CALL_DROP:5", Line: 32, Diff: deleted(32, "\tfunc() { s.save(k) }()")},
				{ID: "cd/p.go:store.Put:CALL_DROP:6", Line: 32, Diff: replaced(32,
					"\tfunc() { s.save(k) }()",
					"\tfunc() {  }()")},
				{ID: "cd/p.go:store.Put:CALL_DROP:7", Line: 33, Diff: deleted(33, "\ts.save(k) // trailing comment")},
				{ID: "cd/p.go:store.Put:CALL_DROP:8", Line: 34, Diff: replaced(34, twoCalls, "\t; s.save(k)")},
				{ID: "cd/p.go:store.Put:CALL_DROP:9", Line: 34, Diff: replaced(34, twoCalls, "\ts.save(k); ")},
				{ID: "cd/p.go:store.Put:CALL_DROP:10", Line: 35, Diff: deleted(35, "\t(s.save(k))")},
				{ID: "cd/p.go:store.Put:CALL_DROP:11", Line: 37, Diff: deleted(37, "\tsync.OnceFunc(s.notify)")},
			},
		},
		{
			dir:   "oh",
			kinds: []mutant.Kind{"CALL_DROP"},
			src:   outputHintSrc,
			want: []generated{
				{ID: "oh/p.go:app.run:CALL_DROP:1", Line: 25, Hint: "output", Diff: deleted(25, "\tfmt.Println(\"a\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:2", Line: 26, Hint: "output", Diff: deleted(26, "\tfmt.Fprintf(os.Stderr, \"b\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:3", Line: 27, Diff: deleted(27, "\tfmt.Fprintf(a.out, \"c\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:4", Line: 28, Hint: "output", Diff: deleted(28, "\tprintln(\"d\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:5", Line: 29, Hint: "output", Diff: deleted(29, "\tlog.Fatal(\"e\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:6", Line: 30, Hint: "output", Diff: deleted(30, "\ta.logger.Info(\"f\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:7", Line: 31, Hint: "output", Diff: deleted(31, "\tslog.Warn(\"g\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:8", Line: 32, Hint: "output", Diff: deleted(32, "\ta.logEvent()")},
				{ID: "oh/p.go:app.run:CALL_DROP:9", Line: 33, Diff: deleted(33, "\ta.Printout()")},
				{ID: "oh/p.go:app.run:CALL_DROP:10", Line: 34, Diff: deleted(34, "\ta.flush()")},
				{ID: "oh/p.go:app.run:CALL_DROP:11", Line: 35, Hint: "output", Diff: deleted(35, "\tfmt.Fprint(os.Stdout, \"h\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:12", Line: 36, Hint: "output", Diff: deleted(36, "\ta.logf(\"i\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:13", Line: 37, Diff: deleted(37, "\tfmt.Sprint(\"j\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:14", Line: 38, Diff: deleted(38, "\tfmt.Fprint(os.Stdin, \"k\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:15", Line: 39, Diff: deleted(39, "\tfmt.Fprint(a.Stdout, \"l\")")},
				{ID: "oh/p.go:app.run:CALL_DROP:16", Line: 40, Diff: deleted(40, "\ta.login()")},
				{ID: "oh/p.go:app.run:CALL_DROP:17", Line: 41, Diff: deleted(41, "\ta.printer()")},
				{ID: "oh/p.go:app.run:CALL_DROP:18", Line: 42, Hint: "output", Diff: deleted(42, "\ta.log_event()")},
				{ID: "oh/p.go:app.run:CALL_DROP:19", Line: 43, Hint: "output", Diff: deleted(43, "\ta.logln()")},
				{ID: "oh/p.go:app.run:CALL_DROP:20", Line: 44, Hint: "output", Diff: deleted(44, "\ta.Log()")},
				{ID: "oh/p.go:app.run:CALL_DROP:21", Line: 45, Diff: deleted(45, "\ta.pop()")},
				{ID: "oh/p.go:app.run:CALL_DROP:22", Line: 46, Diff: deleted(46, "\ta.jog()")},
			},
		},
		{
			dir:   "fd",
			kinds: []mutant.Kind{"FIELD_DROP"},
			src:   fieldDropSrc,
			want: []generated{
				{ID: "fd/p.go:build:FIELD_DROP:1", Line: 15, Diff: deleted(15, "\t\tName:   \"x\",")},
				{ID: "fd/p.go:build:FIELD_DROP:2", Line: 16, Diff: deleted(16, "\t\tStrict: strict,")},
				{ID: "fd/p.go:build:FIELD_DROP:5", Line: 19, Diff: deleted(19, "\t\tAny:    0,")},
				{ID: "fd/p.go:inline:FIELD_DROP:1", Line: 25, Diff: replaced(25,
					"\t\t{Name: \"a\", Strict: true},",
					"\t\t{Strict: true},")},
				{ID: "fd/p.go:inline:FIELD_DROP:2", Line: 25, Diff: replaced(25,
					"\t\t{Name: \"a\", Strict: true},",
					"\t\t{Name: \"a\"},")},
				{ID: "fd/p.go:inline:FIELD_DROP:5", Line: 26, Diff: replaced(26,
					"\t\t{Name: \"\", Strict: false, Count: 1},",
					"\t\t{Name: \"\", Strict: false},")},
				{ID: "fd/p.go:labels:FIELD_DROP:1", Line: 33, Diff: deleted(33, "\t\t\"a\": 0,")},
				{ID: "fd/p.go:labels:FIELD_DROP:2", Line: 34, Diff: deleted(34, "\t\t\"b\": 1,")},
				{ID: "fd/p.go:nested:FIELD_DROP:1", Line: 39, Diff: replaced(39, nestedLine,
					"\treturn []*opts{{Next: &opts{Count: 2}, Count: 3}}")},
				{ID: "fd/p.go:nested:FIELD_DROP:2", Line: 39, Diff: replaced(39, nestedLine,
					"\treturn []*opts{{Name: \"p\", Count: 3}}")},
				{ID: "fd/p.go:nested:FIELD_DROP:3", Line: 39, Diff: replaced(39, nestedLine,
					"\treturn []*opts{{Name: \"p\", Next: &opts{}, Count: 3}}")},
				{ID: "fd/p.go:nested:FIELD_DROP:4", Line: 39, Diff: replaced(39, nestedLine,
					"\treturn []*opts{{Name: \"p\", Next: &opts{Count: 2}}}")},
			},
		},
		{
			dir:   "rf",
			kinds: []mutant.Kind{"RETURN_BOOL_FLIP"},
			src:   returnFlipSrc,
			want: []generated{
				{ID: "rf/p.go:check:RETURN_BOOL_FLIP:1", Line: 5, Diff: replaced(5,
					"\t\treturn true, nil",
					"\t\treturn false, nil")},
				{ID: "rf/p.go:check:RETURN_BOOL_FLIP:2", Line: 7, Diff: replaced(7,
					"\treturn (false), nil",
					"\treturn (true), nil")},
				{ID: "rf/p.go:pair:RETURN_BOOL_FLIP:1", Line: 16, Diff: replaced(16, pairLine,
					"\treturn func() bool { return true }(), true")},
				{ID: "rf/p.go:pair:RETURN_BOOL_FLIP:2", Line: 16, Diff: replaced(16, pairLine,
					"\treturn func() bool { return false }(), false")},
				{ID: "rf/p.go:both:RETURN_BOOL_FLIP:1", Line: 24, Diff: replaced(24,
					"\treturn true, false",
					"\treturn false, false")},
				{ID: "rf/p.go:both:RETURN_BOOL_FLIP:2", Line: 24, Diff: replaced(24,
					"\treturn true, false",
					"\treturn true, true")},
			},
		},
		{
			dir:   "num",
			kinds: []mutant.Kind{"CALL_DROP", "RETURN_BOOL_FLIP"},
			src:   numberingSrc,
			want: []generated{
				{ID: "num/p.go:_:CALL_DROP:1", Line: 7, Diff: replaced(7,
					"var hook = func() { notify() }",
					"var hook = func() {  }")},
				{ID: "num/p.go:T.Run:CALL_DROP:1", Line: 10, Diff: deleted(10, "\tnotify()")},
				{ID: "num/p.go:T.Run:CALL_DROP:2", Line: 11, Diff: deleted(11, "\tfunc() { notify() }()")},
				{ID: "num/p.go:T.Run:CALL_DROP:3", Line: 11, Diff: replaced(11,
					"\tfunc() { notify() }()",
					"\tfunc() {  }()")},
				{ID: "num/p.go:T.Stop:CALL_DROP:1", Line: 15, Diff: deleted(15, "\tnotify()")},
				{ID: "num/p.go:T.Stop:RETURN_BOOL_FLIP:1", Line: 16, Diff: replaced(16,
					"\treturn true",
					"\treturn false")},
				{ID: "num/p.go:init:CALL_DROP:1", Line: 19, Diff: replaced(19,
					"func init() { notify() }",
					"func init() {  }")},
				{ID: "num/p.go:init:CALL_DROP:2", Line: 22, Diff: deleted(22, "\tnotify()")},
				{ID: "num/p.go:U.Go:CALL_DROP:1", Line: 27, Diff: replaced(27,
					"func (u *U[K, V]) Go() { notify() }",
					"func (u *U[K, V]) Go() {  }")},
			},
		},
		{
			dir:   "rz",
			kinds: []mutant.Kind{"RETURN_ZERO"},
			src:   returnZeroSrc,
			want: []generated{
				{ID: "rz/p.go:values:RETURN_ZERO:4", Line: 16, Diff: replaced(16,
					"\t\treturn 0, \"\", false, errors.New(\"negative\")",
					"\t\treturn 0, \"\", false, nil")},
				{ID: "rz/p.go:values:RETURN_ZERO:5", Line: 18, Diff: replaced(18, valuesLine,
					"\treturn 0, name, n > 0 || ok, nil")},
				{ID: "rz/p.go:values:RETURN_ZERO:6", Line: 18, Diff: replaced(18, valuesLine,
					"\treturn n * 2, \"\", n > 0 || ok, nil")},
				{ID: "rz/p.go:values:RETURN_ZERO:7", Line: 18, Diff: replaced(18, valuesLine,
					"\treturn n * 2, name, false, nil")},
				{ID: "rz/p.go:structs:RETURN_ZERO:2", Line: 23, Diff: replaced(23,
					"\t\treturn point{}, grid, struct{ Z int }{1}",
					"\t\treturn point{}, [2]int{}, struct{ Z int }{1}")},
				{ID: "rz/p.go:structs:RETURN_ZERO:3", Line: 23, Diff: replaced(23,
					"\t\treturn point{}, grid, struct{ Z int }{1}",
					"\t\treturn point{}, grid, struct{ Z int }{}")},
				{ID: "rz/p.go:structs:RETURN_ZERO:4", Line: 25, Diff: replaced(25,
					"\treturn (p), [2]int{}, struct{ Z int }{}",
					"\treturn point{}, [2]int{}, struct{ Z int }{}")},
				{ID: "rz/p.go:refs:RETURN_ZERO:1", Line: 29, Diff: replaced(29, refsLine,
					"\treturn nil, []int{}, map[string]int{}, func() {}, 0, l")},
				{ID: "rz/p.go:refs:RETURN_ZERO:2", Line: 29, Diff: replaced(29, refsLine,
					"\treturn p, nil, map[string]int{}, func() {}, 0, l")},
				{ID: "rz/p.go:refs:RETURN_ZERO:3", Line: 29, Diff: replaced(29, refsLine,
					"\treturn p, []int{}, nil, func() {}, 0, l")},
				{ID: "rz/p.go:refs:RETURN_ZERO:4", Line: 29, Diff: replaced(29, refsLine,
					"\treturn p, []int{}, map[string]int{}, nil, 0, l")},
				{ID: "rz/p.go:refs:RETURN_ZERO:5", Line: 29, Diff: replaced(29, refsLine,
					"\treturn p, []int{}, map[string]int{}, func() {}, nil, l")},
				{ID: "rz/p.go:refs:RETURN_ZERO:6", Line: 29, Diff: replaced(29, refsLine,
					"\treturn p, []int{}, map[string]int{}, func() {}, 0, 0")},
				{ID: "rz/p.go:span:RETURN_ZERO:1", Line: 36, Diff: replaced(36, "\treturn 1, n", "\treturn 0, n")},
				{ID: "rz/p.go:span:RETURN_ZERO:2", Line: 36, Diff: replaced(36, "\treturn 1, n", "\treturn 1, 0")},
				{ID: "rz/p.go:flags:RETURN_ZERO:2", Line: 44, Diff: replaced(44, "\treturn true, !ok", "\treturn true, false")},
				{ID: "rz/p.go:generic:RETURN_ZERO:1", Line: 48, Diff: replaced(48, "\treturn v, p", "\treturn v, pair[T]{}")},
				{ID: "rz/p.go:literal:RETURN_ZERO:1", Line: 52,
					Diff: "@@ -52,3 +52 @@\n-\treturn func() string {\n-\t\treturn \"x\"\n-\t}\n+\treturn nil\n"},
				{ID: "rz/p.go:literal:RETURN_ZERO:2", Line: 53, Diff: replaced(53, "\t\treturn \"x\"", "\t\treturn \"\"")},
				{ID: "rz/p.go:raw:RETURN_ZERO:1", Line: 58, Diff: replaced(58, "\treturn p", "\treturn nil")},
			},
		},
		{
			dir:   "as",
			kinds: []mutant.Kind{"APPEND_SKIP"},
			src:   appendSkipSrc,
			want: []generated{
				{ID: "as/p.go:collect:APPEND_SKIP:1", Line: 7, Diff: deleted(7, "\tout = append(out, 1)")},
				{ID: "as/p.go:collect:APPEND_SKIP:2", Line: 8, Diff: deleted(8, "\tb.items = append(b.items, xs...)")},
				{ID: "as/p.go:collect:APPEND_SKIP:3", Line: 13, Diff: replaced(13,
					"\tif len(xs) > 0 { out = append(out, 5) }",
					"\tif len(xs) > 0 {  }")},
				{ID: "as/p.go:collect:APPEND_SKIP:4", Line: 14, Diff: deleted(14, "\tout = (append(out, 6))")},
			},
		},
		{
			dir:   "cx",
			kinds: []mutant.Kind{"CTX_DETACH"},
			src:   ctxDetachSrc,
			want: []generated{
				{ID: "cx/p.go:call:CTX_DETACH:1", Line: 13, Diff: replaced(13,
					"\tchild, stop := context.WithTimeout(ctx, time.Second)",
					"\tchild, stop := context.WithTimeout(context.Background(), time.Second)")},
				{ID: "cx/p.go:call:CTX_DETACH:4", Line: 17, Diff: replaced(17, withValueLine,
					"\trun(context.Background(), 3)")},
				{ID: "cx/p.go:call:CTX_DETACH:5", Line: 17, Diff: replaced(17, withValueLine,
					"\trun(context.WithValue(context.Background(), key{}, 1), 3)")},
				{ID: "cx/p.go:call:CTX_DETACH:6", Line: 19, Diff: replaced(19,
					"\treturn run(child, 4)",
					"\treturn run(context.Background(), 4)")},
				{ID: "cx/p.go:relay:CTX_DETACH:1", Line: 25, Diff: replaced(25,
					"\tmerge(1, ctx, child)",
					"\tmerge(1, context.Background(), child)")},
				{ID: "cx/p.go:relay:CTX_DETACH:2", Line: 25, Diff: replaced(25,
					"\tmerge(1, ctx, child)",
					"\tmerge(1, ctx, context.Background())")},
			},
		},
		{
			dir:   "cxa",
			kinds: []mutant.Kind{"CTX_DETACH"},
			src:   ctxAliasSrc,
			want: []generated{
				{ID: "cxa/p.go:start:CTX_DETACH:1", Line: 11, Diff: replaced(11, "\twait(ctx)", "\twait(stdctx.Background())")},
			},
		},
		{
			dir:   "cxn",
			kinds: []mutant.Kind{"CTX_DETACH"},
			src:   ctxNotImportedSrc,
		},
		{
			dir:   "cxd",
			kinds: []mutant.Kind{"CTX_DETACH"},
			src:   ctxDotImportSrc,
		},
		{
			dir:   "dd",
			kinds: []mutant.Kind{"DEFER_DROP"},
			src:   deferDropSrc,
			want: []generated{
				{ID: "dd/p.go:work:DEFER_DROP:1", Line: 7, Diff: deleted(7, "\tdefer mu.Unlock()")},
				{ID: "dd/p.go:work:DEFER_DROP:2", Line: 8, Diff: deleted(8, "\tdefer done() // release")},
				{ID: "dd/p.go:work:DEFER_DROP:3", Line: 9, Diff: replaced(9,
					"\tif mu != nil { defer done() }",
					"\tif mu != nil {  }")},
				{ID: "dd/p.go:work:DEFER_DROP:4", Line: 10,
					Diff: "@@ -10,3 +9,0 @@\n-\tdefer func() {\n-\t\tdone()\n-\t}()\n"},
			},
		},
		{
			dir:   "lb",
			kinds: []mutant.Kind{"LOOP_BREAK"},
			src:   loopBreakSrc,
			want: []generated{
				{ID: "lb/p.go:loops:LOOP_BREAK:1", Line: 5, Diff: replaced(6, "\t\ttotal += x", "\t\ttotal += x; break")},
				{ID: "lb/p.go:loops:LOOP_BREAK:2", Line: 8, Diff: replaced(8,
					"\tfor i := 0; i < 3; i++ { total += i }",
					"\tfor i := 0; i < 3; i++ { total += i; break }")},
				{ID: "lb/p.go:loops:LOOP_BREAK:3", Line: 9, Diff: replaced(14, "\t\t}", "\t\t}; break")},
				{ID: "lb/p.go:loops:LOOP_BREAK:4", Line: 19, Diff: replaced(22, "\t\t}", "\t\t}; break")},
				{ID: "lb/p.go:loops:LOOP_BREAK:5", Line: 20, Diff: replaced(21, "\t\t\ttotal -= x", "\t\t\ttotal -= x; break")},
				{ID: "lb/p.go:loops:LOOP_BREAK:11", Line: 41, Diff: replaced(42, "\t\ttotal-- // shrink", "\t\ttotal--; break // shrink")},
				{ID: "lb/p.go:loops:LOOP_BREAK:12", Line: 44, Diff: replaced(45, "\t\tprintln(x)", "\t\tprintln(x); break")},
			},
		},
		{
			dir:   "ts",
			kinds: []mutant.Kind{"COND_BOUNDARY", "COND_NEGATE", "ARITH", "LOGICAL", "INCDEC", "BITWISE"},
			src:   tokenSwapSrc,
			want: []generated{
				{ID: "ts/p.go:compare:COND_BOUNDARY:1", Line: 5, Diff: replaced(5, "\t\ta < b,", "\t\ta <= b,")},
				{ID: "ts/p.go:compare:COND_NEGATE:1", Line: 5, Diff: replaced(5, "\t\ta < b,", "\t\ta >= b,")},
				{ID: "ts/p.go:compare:COND_BOUNDARY:2", Line: 6, Diff: replaced(6, "\t\ta <= b,", "\t\ta < b,")},
				{ID: "ts/p.go:compare:COND_NEGATE:2", Line: 6, Diff: replaced(6, "\t\ta <= b,", "\t\ta > b,")},
				{ID: "ts/p.go:compare:COND_BOUNDARY:3", Line: 7, Diff: replaced(7, "\t\ta > b,", "\t\ta >= b,")},
				{ID: "ts/p.go:compare:COND_NEGATE:3", Line: 7, Diff: replaced(7, "\t\ta > b,", "\t\ta <= b,")},
				{ID: "ts/p.go:compare:COND_BOUNDARY:4", Line: 8, Diff: replaced(8, "\t\ta >= b,", "\t\ta > b,")},
				{ID: "ts/p.go:compare:COND_NEGATE:4", Line: 8, Diff: replaced(8, "\t\ta >= b,", "\t\ta < b,")},
				{ID: "ts/p.go:compare:COND_NEGATE:5", Line: 9, Diff: replaced(9, "\t\ta == b,", "\t\ta != b,")},
				{ID: "ts/p.go:compare:COND_NEGATE:6", Line: 10, Diff: replaced(10, "\t\ta != b,", "\t\ta == b,")},
				{ID: "ts/p.go:logic:LOGICAL:1", Line: 15, Diff: replaced(15, "\treturn p && q || !p", "\treturn p || q || !p")},
				{ID: "ts/p.go:logic:LOGICAL:2", Line: 15, Diff: replaced(15, "\treturn p && q || !p", "\treturn p && q && !p")},
				{ID: "ts/p.go:arith:ARITH:1", Line: 19, Diff: replaced(19, "\ta = a + b", "\ta = a - b")},
				{ID: "ts/p.go:arith:ARITH:2", Line: 20, Diff: replaced(20, "\ta = a - b", "\ta = a + b")},
				{ID: "ts/p.go:arith:ARITH:3", Line: 21, Diff: replaced(21, "\ta = a * b", "\ta = a / b")},
				{ID: "ts/p.go:arith:ARITH:4", Line: 22, Diff: replaced(22, "\ta = a / b", "\ta = a * b")},
				{ID: "ts/p.go:arith:ARITH:5", Line: 23, Diff: replaced(23, "\ta = a % b", "\ta = a * b")},
				{ID: "ts/p.go:arith:ARITH:6", Line: 24, Diff: replaced(24, "\ta += b", "\ta -= b")},
				{ID: "ts/p.go:arith:ARITH:7", Line: 25, Diff: replaced(25, "\ta -= b", "\ta += b")},
				{ID: "ts/p.go:arith:ARITH:8", Line: 26, Diff: replaced(26, "\ta *= b", "\ta /= b")},
				{ID: "ts/p.go:arith:ARITH:9", Line: 27, Diff: replaced(27, "\ta /= b", "\ta *= b")},
				{ID: "ts/p.go:arith:ARITH:10", Line: 28, Diff: replaced(28, "\ta %= b", "\ta *= b")},
				{ID: "ts/p.go:arith:ARITH:11", Line: 31, Diff: replaced(31, "\tf = f * 2", "\tf = f / 2")},
				{ID: "ts/p.go:bits:BITWISE:1", Line: 36, Diff: replaced(36, "\tx = x & y", "\tx = x | y")},
				{ID: "ts/p.go:bits:BITWISE:2", Line: 37, Diff: replaced(37, "\tx = x | y", "\tx = x & y")},
				{ID: "ts/p.go:bits:BITWISE:3", Line: 38, Diff: replaced(38, "\tx = x ^ y", "\tx = x & y")},
				{ID: "ts/p.go:bits:BITWISE:4", Line: 39, Diff: replaced(39, "\tx = x << y", "\tx = x >> y")},
				{ID: "ts/p.go:bits:BITWISE:5", Line: 40, Diff: replaced(40, "\tx = x >> y", "\tx = x << y")},
				{ID: "ts/p.go:bits:BITWISE:6", Line: 41, Diff: replaced(41, "\tx = x &^ y", "\tx = x & y")},
				{ID: "ts/p.go:bits:BITWISE:7", Line: 42, Diff: replaced(42, "\tx &= y", "\tx |= y")},
				{ID: "ts/p.go:bits:BITWISE:8", Line: 43, Diff: replaced(43, "\tx |= y", "\tx &= y")},
				{ID: "ts/p.go:bits:BITWISE:9", Line: 44, Diff: replaced(44, "\tx ^= y", "\tx &= y")},
				{ID: "ts/p.go:bits:BITWISE:10", Line: 45, Diff: replaced(45, "\tx <<= y", "\tx >>= y")},
				{ID: "ts/p.go:bits:BITWISE:11", Line: 46, Diff: replaced(46, "\tx >>= y", "\tx <<= y")},
				{ID: "ts/p.go:bits:BITWISE:12", Line: 47, Diff: replaced(47, "\tx &^= y", "\tx &= y")},
				{ID: "ts/p.go:bits:INCDEC:1", Line: 49, Diff: replaced(49, "\tn++", "\tn--")},
				{ID: "ts/p.go:bits:INCDEC:2", Line: 50, Diff: replaced(50, "\tn--", "\tn++")},
			},
		},
		{
			dir:   "tk",
			kinds: []mutant.Kind{"NEGATION", "LOOP_CTRL", "ASSIGN_OP"},
			src:   tokenOtherSrc,
			want: []generated{
				{ID: "tk/p.go:negate:NEGATION:1", Line: 4, Diff: replaced(4, "\tb := -a", "\tb := a")},
				{ID: "tk/p.go:negate:NEGATION:2", Line: 5, Diff: replaced(5,
					"\treturn a - -b, -(f) + +f",
					"\treturn a - b, -(f) + +f")},
				{ID: "tk/p.go:negate:NEGATION:3", Line: 5, Diff: replaced(5,
					"\treturn a - -b, -(f) + +f",
					"\treturn a - -b, (f) + +f")},
				{ID: "tk/p.go:scan:LOOP_CTRL:1", Line: 13, Diff: replaced(13, "\t\t\tcontinue", "\t\t\tbreak")},
				{ID: "tk/p.go:scan:LOOP_CTRL:2", Line: 16, Diff: replaced(16, "\t\t\tbreak", "\t\t\tcontinue")},
				{ID: "tk/p.go:scan:LOOP_CTRL:3", Line: 22, Diff: replaced(22, "\t\t\tcontinue", "\t\t\tbreak")},
				{ID: "tk/p.go:scan:LOOP_CTRL:4", Line: 35, Diff: replaced(35, "\t\t\t\t\tbreak", "\t\t\t\t\tcontinue")},
				{ID: "tk/p.go:assign:ASSIGN_OP:1", Line: 45, Diff: replaced(45, "\tx += 2", "\tx = 2")},
				{ID: "tk/p.go:assign:ASSIGN_OP:2", Line: 46, Diff: replaced(46, "\tx -= k", "\tx = k")},
				{ID: "tk/p.go:assign:ASSIGN_OP:3", Line: 47, Diff: replaced(47, "\tf *= 1.5", "\tf = 1.5")},
				{ID: "tk/p.go:assign:ASSIGN_OP:4", Line: 48, Diff: replaced(48, "\ts += \"a\"", "\ts = \"a\"")},
				{ID: "tk/p.go:assign:ASSIGN_OP:5", Line: 50, Diff: replaced(50, "\tx >>= k", "\tx = k")},
				{ID: "tk/p.go:assign:ASSIGN_OP:6", Line: 51, Diff: replaced(51, "\tx &^= k", "\tx = k")},
				{ID: "tk/p.go:assign:ASSIGN_OP:7", Line: 52, Diff: replaced(52, "\tx %= k", "\tx = k")},
			},
		},
		{
			dir:   "mc",
			kinds: []mutant.Kind{"ARITH", "NEGATION"},
			src:   makeCapacitySrc,
			want: []generated{
				{ID: "mc/p.go:grow:ARITH:1", Line: 4, Diff: replaced(4,
					"\ta := make([]int, n+1, n*2+len(xs))",
					"\ta := make([]int, n-1, n*2+len(xs))")},
				{ID: "mc/p.go:grow:ARITH:4", Line: 5, Diff: replaced(5, "\tb := make([]int, n-1)", "\tb := make([]int, n+1)")},
				{ID: "mc/p.go:grow:ARITH:5", Line: 6, Diff: replaced(6,
					"\tm := make(map[int]int, n*2)",
					"\tm := make(map[int]int, n/2)")},
				{ID: "mc/p.go:grow:ARITH:6", Line: 9, Diff: replaced(9, "\treturn a[:n/2], b, m", "\treturn a[:n*2], b, m")},
			},
		},
		{
			dir:   "fz",
			kinds: []mutant.Kind{"FIELD_DROP"},
			src:   zeroConstantSrc,
			want: []generated{
				{ID: "fz/p.go:defaults:FIELD_DROP:5", Line: 24, Diff: deleted(24, "\t\tAny:     none,")},
				{ID: "fz/p.go:tuned:FIELD_DROP:1", Line: 30, Diff: deleted(30, "\t\tRetries: initial,")},
				{ID: "fz/p.go:tuned:FIELD_DROP:2", Line: 31, Diff: deleted(31, "\t\tLabel:   empty + \"x\",")},
				{ID: "fz/p.go:tuned:FIELD_DROP:3", Line: 32, Diff: deleted(32, "\t\tDebug:   !off,")},
			},
		},
		{
			dir:   "dc",
			kinds: []mutant.Kind{"DEFER_DROP"},
			src:   cancelFuncSrc,
			want: []generated{
				{ID: "dc/p.go:fetch:DEFER_DROP:3", Line: 15, Diff: deleted(15, "\tdefer unlock()")},
				{ID: "dc/p.go:fetch:DEFER_DROP:4", Line: 16, Diff: deleted(16, "\tdefer free()")},
				{ID: "dc/p.go:watch:DEFER_DROP:1", Line: 22, Diff: deleted(22, "\tdefer cancel()")},
			},
		},
		{
			dir:   "cl",
			kinds: []mutant.Kind{"COND_BOUNDARY"},
			src:   clampSrc,
			want: []generated{
				{ID: "cl/p.go:clamp:COND_BOUNDARY:5", Line: 21, Diff: replaced(21, "\tif ratio > top {", "\tif ratio >= top {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:6", Line: 24, Diff: replaced(24, "\tif n > limit {", "\tif n >= limit {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:7", Line: 28, Diff: replaced(28, "\tif n < limit {", "\tif n <= limit {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:8", Line: 33, Diff: replaced(33, "\tif n > limit {", "\tif n >= limit {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:9", Line: 36, Diff: replaced(36, "\tif n > limit {", "\tif n >= limit {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:10", Line: 39, Diff: replaced(39, "\tif n > limit {", "\tif n >= limit {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:11", Line: 42, Diff: replaced(42,
					"\tif w.seen[name] < n {",
					"\tif w.seen[name] <= n {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:12", Line: 45, Diff: replaced(45, "\tif n > next() {", "\tif n >= next() {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:13", Line: 48, Diff: replaced(48,
					"\tif n > 0 && n > limit {",
					"\tif n >= 0 && n > limit {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:14", Line: 48, Diff: replaced(48,
					"\tif n > 0 && n > limit {",
					"\tif n > 0 && n >= limit {")},
				{ID: "cl/p.go:clamp:COND_BOUNDARY:15", Line: 51, Diff: replaced(51, "\tif limit < n {", "\tif limit <= n {")},
			},
		},
		{
			dir:   "ty",
			kinds: []mutant.Kind{"ARITH", "BITWISE"},
			src:   typeExprSrc,
			want: []generated{
				{ID: "ty/p.go:sum:ARITH:1", Line: 14, Diff: replaced(14, "\treturn a + b", "\treturn a - b")},
				{ID: "ty/p.go:mask:BITWISE:1", Line: 27, Diff: replaced(27, "\treturn a | b", "\treturn a & b")},
			},
		},
		{
			dir:   "og",
			kinds: []mutant.Kind{"ERROR_BRANCH_SKIP", "COND_BOUNDARY", "COND_NEGATE", "LOGICAL"},
			src:   outputGuardSrc,
			want: []generated{
				{ID: "og/p.go:report:ERROR_BRANCH_SKIP:1", Line: 9, Hint: "output", Diff: replaced(9,
					"\tif err != nil {",
					"\tif err != nil && false {")},
				{ID: "og/p.go:report:COND_NEGATE:1", Line: 9, Hint: "output", Diff: replaced(9,
					"\tif err != nil {",
					"\tif err == nil {")},
				{ID: "og/p.go:report:COND_BOUNDARY:1", Line: 12, Hint: "output", Diff: replaced(12,
					"\tif n > max && verbose {",
					"\tif n >= max && verbose {")},
				{ID: "og/p.go:report:COND_NEGATE:2", Line: 12, Hint: "output", Diff: replaced(12,
					"\tif n > max && verbose {",
					"\tif n <= max && verbose {")},
				{ID: "og/p.go:report:LOGICAL:1", Line: 12, Hint: "output", Diff: replaced(12,
					"\tif n > max && verbose {",
					"\tif n > max || verbose {")},
				{ID: "og/p.go:report:COND_BOUNDARY:2", Line: 16, Diff: replaced(16, "\tif n > max {", "\tif n >= max {")},
				{ID: "og/p.go:report:COND_NEGATE:3", Line: 16, Diff: replaced(16, "\tif n > max {", "\tif n <= max {")},
				{ID: "og/p.go:report:COND_NEGATE:4", Line: 20, Diff: replaced(20, "\tif n == 0 {", "\tif n != 0 {")},
				{ID: "og/p.go:report:ERROR_BRANCH_SKIP:2", Line: 25, Diff: replaced(25,
					"\tif err != nil {",
					"\tif err != nil && false {")},
				{ID: "og/p.go:report:COND_NEGATE:5", Line: 25, Diff: replaced(25, "\tif err != nil {", "\tif err == nil {")},
				{ID: "og/p.go:report:COND_BOUNDARY:3", Line: 28, Diff: replaced(28,
					"\tfor i := 0; i < n; i++ {",
					"\tfor i := 0; i <= n; i++ {")},
				{ID: "og/p.go:report:COND_NEGATE:6", Line: 28, Diff: replaced(28,
					"\tfor i := 0; i < n; i++ {",
					"\tfor i := 0; i >= n; i++ {")},
				{ID: "og/p.go:report:COND_BOUNDARY:4", Line: 32, Hint: "output", Diff: replaced(32,
					"\t\tif n >= max {",
					"\t\tif n > max {")},
				{ID: "og/p.go:report:COND_NEGATE:7", Line: 32, Hint: "output", Diff: replaced(32,
					"\t\tif n >= max {",
					"\t\tif n < max {")},
				{ID: "og/p.go:audit:COND_BOUNDARY:1", Line: 40, Diff: replaced(40,
					"\tif attempts() > 0 {",
					"\tif attempts() >= 0 {")},
				{ID: "og/p.go:audit:COND_NEGATE:1", Line: 40, Diff: replaced(40,
					"\tif attempts() > 0 {",
					"\tif attempts() <= 0 {")},
				{ID: "og/p.go:audit:LOGICAL:1", Line: 43, Diff: replaced(43,
					"\tif verbose && attempts() > 0 {",
					"\tif verbose || attempts() > 0 {")},
				{ID: "og/p.go:audit:COND_BOUNDARY:2", Line: 43, Diff: replaced(43,
					"\tif verbose && attempts() > 0 {",
					"\tif verbose && attempts() >= 0 {")},
				{ID: "og/p.go:audit:COND_NEGATE:2", Line: 43, Diff: replaced(43,
					"\tif verbose && attempts() > 0 {",
					"\tif verbose && attempts() <= 0 {")},
				{ID: "og/p.go:audit:ERROR_BRANCH_SKIP:1", Line: 46, Hint: "output", Diff: replaced(46,
					"\tif err := flush(); err != nil {",
					"\tif err := flush(); err != nil && false {")},
				{ID: "og/p.go:audit:COND_NEGATE:3", Line: 46, Hint: "output", Diff: replaced(46,
					"\tif err := flush(); err != nil {",
					"\tif err := flush(); err == nil {")},
				{ID: "og/p.go:audit:COND_BOUNDARY:3", Line: 49, Hint: "output", Diff: replaced(49,
					"\tif len(names) > int(limit) {",
					"\tif len(names) >= int(limit) {")},
				{ID: "og/p.go:audit:COND_NEGATE:4", Line: 49, Hint: "output", Diff: replaced(49,
					"\tif len(names) > int(limit) {",
					"\tif len(names) <= int(limit) {")},
				{ID: "og/p.go:tally:COND_BOUNDARY:1", Line: 59, Diff: replaced(59, "\tif n > max {", "\tif n >= max {")},
				{ID: "og/p.go:tally:COND_NEGATE:1", Line: 59, Diff: replaced(59, "\tif n > max {", "\tif n <= max {")},
				{ID: "og/p.go:tally:COND_BOUNDARY:2", Line: 62, Diff: replaced(62, "\tif <-ch > max {", "\tif <-ch >= max {")},
				{ID: "og/p.go:tally:COND_NEGATE:2", Line: 62, Diff: replaced(62, "\tif <-ch > max {", "\tif <-ch <= max {")},
				{ID: "og/p.go:tally:COND_BOUNDARY:3", Line: 65, Diff: replaced(65, sorterLine,
					"\treturn func(a, b int) bool { return a <= b }")},
				{ID: "og/p.go:tally:COND_NEGATE:3", Line: 65, Diff: replaced(65, sorterLine,
					"\treturn func(a, b int) bool { return a >= b }")},
			},
		},
	}

	files := map[string]string{}
	for _, tt := range tests {
		files[tt.dir+"/p.go"] = tt.src
	}
	loaded := loadFiles(t, testmod.Write(t, files))

	for _, tt := range tests {
		t.Run(tt.dir, func(t *testing.T) {
			file := loaded[tt.dir+"/p.go"]
			var got []generated
			for _, m := range mutator.Generate(file) {
				if !slices.Contains(tt.kinds, m.Kind) {
					continue
				}
				diff, err := mutant.Diff(file.Src, m.Edits)
				if err != nil {
					t.Fatalf("%s: %v", m.ID, err)
				}
				got = append(got, generated{ID: m.ID, Line: m.Line, Hint: m.Hint, Diff: diff})
			}
			for i := 0; i < max(len(got), len(tt.want)); i++ {
				var g, w generated
				if i < len(got) {
					g = got[i]
				}
				if i < len(tt.want) {
					w = tt.want[i]
				}
				if g != w {
					t.Errorf("mutant %d:\n got %+v\nwant %+v", i, g, w)
				}
			}
		})
	}
}

func TestGenerateFillsMutant(t *testing.T) {
	root := testmod.Write(t, map[string]string{
		"one/p.go": "package one\n\nfunc ok() bool {\n\treturn true\n}\n",
	})
	got := mutator.Generate(loadFiles(t, root)["one/p.go"])
	want := []mutant.Mutant{{
		ID:    "one/p.go:ok:RETURN_BOOL_FLIP:1",
		Kind:  "RETURN_BOOL_FLIP",
		File:  "one/p.go",
		Abs:   filepath.Join(root, "one", "p.go"),
		Pkg:   "example.com/fixture/one",
		Func:  "ok",
		Line:  4,
		Edits: []mutant.Edit{{Start: 38, End: 42, New: "false"}},
	}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Generate = %+v, want %+v", got, want)
	}
}

func loadFiles(t *testing.T, root string) map[string]*source.File {
	t.Helper()
	module, err := source.Go{Dir: root}.Load([]string{"./..."})
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	files := map[string]*source.File{}
	for _, pkg := range module.Packages {
		for _, f := range pkg.Files {
			files[f.Rel] = f
		}
	}
	return files
}

func TestSelect(t *testing.T) {
	const (
		errorBranch = mutant.Kind("ERROR_BRANCH_SKIP")
		callDrop    = mutant.Kind("CALL_DROP")
		fieldDrop   = mutant.Kind("FIELD_DROP")
		returnFlip  = mutant.Kind("RETURN_BOOL_FLIP")
	)
	ast := map[mutant.Kind]bool{
		errorBranch: true, callDrop: true, fieldDrop: true, returnFlip: true, "RETURN_ZERO": true,
		"APPEND_SKIP": true, "CTX_DETACH": true, "DEFER_DROP": true, "LOOP_BREAK": true,
	}
	token := map[mutant.Kind]bool{
		"COND_BOUNDARY": true, "COND_NEGATE": true, "ARITH": true, "LOGICAL": true, "INCDEC": true,
		"NEGATION": true, "BITWISE": true, "LOOP_CTRL": true, "ASSIGN_OP": true,
	}
	every := map[mutant.Kind]bool{}
	maps.Copy(every, ast)
	maps.Copy(every, token)
	tests := []struct {
		list    string
		want    map[mutant.Kind]bool
		wantErr bool
	}{
		{list: "all", want: every},
		{list: "ast", want: ast},
		{list: "token", want: token},
		{list: "none", want: map[mutant.Kind]bool{}},
		{list: "error-branch", want: map[mutant.Kind]bool{errorBranch: true}},
		{list: "call-drop", want: map[mutant.Kind]bool{callDrop: true}},
		{list: "field-drop", want: map[mutant.Kind]bool{fieldDrop: true}},
		{list: "return-flip", want: map[mutant.Kind]bool{returnFlip: true}},
		{list: "return-zero", want: map[mutant.Kind]bool{"RETURN_ZERO": true}},
		{list: "append-skip", want: map[mutant.Kind]bool{"APPEND_SKIP": true}},
		{list: "ctx-detach", want: map[mutant.Kind]bool{"CTX_DETACH": true}},
		{list: "defer-drop", want: map[mutant.Kind]bool{"DEFER_DROP": true}},
		{list: "loop-break", want: map[mutant.Kind]bool{"LOOP_BREAK": true}},
		{list: "cond-boundary", want: map[mutant.Kind]bool{"COND_BOUNDARY": true}},
		{list: "cond-negate", want: map[mutant.Kind]bool{"COND_NEGATE": true}},
		{list: "arith", want: map[mutant.Kind]bool{"ARITH": true}},
		{list: "logical", want: map[mutant.Kind]bool{"LOGICAL": true}},
		{list: "incdec", want: map[mutant.Kind]bool{"INCDEC": true}},
		{list: "negation", want: map[mutant.Kind]bool{"NEGATION": true}},
		{list: "bitwise", want: map[mutant.Kind]bool{"BITWISE": true}},
		{list: "loop-ctrl", want: map[mutant.Kind]bool{"LOOP_CTRL": true}},
		{list: "assign-op", want: map[mutant.Kind]bool{"ASSIGN_OP": true}},
		{list: "call-drop,return-flip", want: map[mutant.Kind]bool{callDrop: true, returnFlip: true}},
		{list: "none,field-drop", want: map[mutant.Kind]bool{fieldDrop: true}},
		{list: "CALL_DROP", wantErr: true},
		{list: "call-drop,bogus", wantErr: true},
		{list: "", wantErr: true},
	}
	for _, tt := range tests {
		t.Run(tt.list, func(t *testing.T) {
			got, err := mutator.Select(tt.list)
			if tt.wantErr {
				if err == nil {
					t.Fatalf("Select = %v, want an error", got)
				}
				return
			}
			if err != nil {
				t.Fatalf("Select: %v", err)
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("Select = %v, want %v", got, tt.want)
			}
		})
	}
}
