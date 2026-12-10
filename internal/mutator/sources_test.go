package mutator_test

const returnZeroSrc = `package rz

import "errors"
import "unsafe"

type point struct{ X, Y int }

type level int

type pair[T any] struct{ a, b T }

func find() (*point, error) { return nil, nil }

func values(n int, name string, ok bool) (int, string, bool, error) {
	if n < 0 {
		return 0, "", false, errors.New("negative")
	}
	return n * 2, name, n > 0 || ok, nil
}

func structs(p point, grid [2]int) (point, [2]int, struct{ Z int }) {
	if p.X == 0 {
		return point{}, grid, struct{ Z int }{1}
	}
	return (p), [2]int{}, struct{ Z int }{}
}

func refs(p *point, l level) (*point, []int, map[string]int, func(), any, level) {
	return p, []int{}, map[string]int{}, func() {}, 0, l
}

func span(n int) (lo, hi int) {
	if n < 0 {
		return
	}
	return 1, n
}

func forwarded() (*point, error) {
	return find()
}

func flags(ok bool) (bool, bool) {
	return true, !ok
}

func generic[T any](v T, p pair[T]) (T, pair[T]) {
	return v, p
}

func literal() func() string {
	return func() string {
		return "x"
	}
}

func raw(p unsafe.Pointer) unsafe.Pointer {
	return p
}
`

const appendSkipSrc = `package as

type bag struct{ items []int }

func collect(b *bag, xs []int) []int {
	var out []int
	out = append(out, 1)
	b.items = append(b.items, xs...)
	out = append(xs, 2)
	other := append(out, 3)
	out = append(out)
	out, other = append(out, 4), other
	if len(xs) > 0 { out = append(out, 5) }
	out = (append(out, 6))
	if len(xs) > 1 { out := append(out, 7); other = out }
	return append(out, other...)
}
`

const ctxDetachSrc = `package cx

import (
	"context"
	"time"
)

type key struct{}

func run(ctx context.Context, n int) error { return ctx.Err() }

func call(ctx context.Context, cancel context.CancelFunc) error {
	child, stop := context.WithTimeout(ctx, time.Second)
	defer stop()
	run(context.Background(), 1)
	run(context.TODO(), 2)
	run(context.WithValue(child, key{}, 1), 3)
	cancel()
	return run(child, 4)
}

func merge(n int, a, b context.Context) {}

func relay(ctx, child context.Context) {
	merge(1, ctx, child)
}
`

const ctxAliasSrc = `package cxa

import (
	"errors"
	stdctx "context"
)

func wait(ctx stdctx.Context) error { return errors.ErrUnsupported }

func start(ctx stdctx.Context) {
	wait(ctx)
}
`

const ctxDotImportSrc = `package cxd

import . "context"

func wait(ctx Context) {}

func start(ctx Context) {
	wait(ctx)
}
`

const ctxNotImportedSrc = `package cxn

import "testing"

func handle(t *testing.T, next func(any)) {
	next(t.Context())
}
`

const deferDropSrc = `package dd

import "sync"

func work(mu *sync.Mutex, done func()) {
	mu.Lock()
	defer mu.Unlock()
	defer done() // release
	if mu != nil { defer done() }
	defer func() {
		done()
	}()
}
`

const loopBreakSrc = `package lb

func loops(xs []int, ch chan int) int {
	total := 0
	for _, x := range xs {
		total += x
	}
	for i := 0; i < 3; i++ { total += i }
	for {
		// first
		total++
		if total > 9 {
			break
		}
	}
	for range ch {
	}
	for total < 0 {}
	for range 3 {
		for _, x := range xs {
			total -= x
		}
	}
	for range xs {
		total++
		continue
	}
	for range xs {
		panic("never")
	}
	for range ch {
		break
	}
next:
	for range xs {
		goto next
	}
	for range ch {
		return total
	}
	for total > 100 {
		total-- // shrink
	}
	for _, x := range xs {
		println(x)
	}
	return total
}
`

const tokenSwapSrc = `package ts

func compare(a, b int) []bool {
	return []bool{
		a < b,
		a <= b,
		a > b,
		a >= b,
		a == b,
		a != b,
	}
}

func logic(p, q bool) bool {
	return p && q || !p
}

func arith(a, b int, f float64, s string) (int, float64, string) {
	a = a + b
	a = a - b
	a = a * b
	a = a / b
	a = a % b
	a += b
	a -= b
	a *= b
	a /= b
	a %= b
	s = s + "x"
	s += "y"
	f = f * 2
	return a, f, "a" + "b"
}

func bits(x, y uint, n int) uint {
	x = x & y
	x = x | y
	x = x ^ y
	x = x << y
	x = x >> y
	x = x &^ y
	x &= y
	x |= y
	x ^= y
	x <<= y
	x >>= y
	x &^= y
	x = ^x
	n++
	n--
	return x
}
`

const tokenOtherSrc = `package tk

func negate(a int, f float64) (int, float64) {
	b := -a
	return a - -b, -(f) + +f
}

func scan(xs []int, ch chan int) int {
	n := 0
outer:
	for _, x := range xs {
		if x < 0 {
			continue
		}
		if x == 0 {
			break
		}
		switch x {
		case 1:
			break
		case 2:
			continue
		}
		select {
		case <-ch:
			break
		default:
		}
		for range xs {
			if x > 5 {
				break outer
			}
			func() {
				for {
					break
				}
			}()
		}
		n++
	}
	return n
}

func assign(x int, f float64, s string, n uint, k int) (int, float64, string) {
	x += 2
	x -= k
	f *= 1.5
	s += "a"
	x <<= n
	x >>= k
	x &^= k
	x %= k
	x = k
	y := x
	return y, f, s
}
`

const makeCapacitySrc = `package mc

func grow(xs []int, n int) ([]int, []int, map[int]int) {
	a := make([]int, n+1, n*2+len(xs))
	b := make([]int, n-1)
	m := make(map[int]int, n*2)
	c := make([]int, 0, -n)
	_ = c
	return a[:n/2], b, m
}
`
