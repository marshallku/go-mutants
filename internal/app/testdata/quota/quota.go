// Package quota tracks how much of a plan's allowance an account has used.
package quota

import (
	"context"
	"log"
	"sync"
	"time"
)

const unlimited = 0

// Plan is what an account may use per day.
type Plan struct {
	Name  string
	Burst int
	Limit int
}

// Free is the plan every account starts on.
func Free() Plan {
	return Plan{Name: "free", Burst: unlimited, Limit: 100}
}

// Charge adds cost to used, never past the plan's limit, and reports whether the whole cost fit.
func Charge(used, cost int, p Plan) (int, bool) {
	total := used + cost
	if total > p.Limit {
		total = p.Limit
	}
	return total, used+cost <= p.Limit
}

// Remaining returns how much of the limit is left and logs a plan that has run out.
func Remaining(used int, p Plan) int {
	left := p.Limit - used
	if left <= 0 {
		log.Printf("plan %s has run out", p.Name)
	}
	return max(left, 0)
}

// Largest returns the biggest of the values, or zero without any.
func Largest[N ~int | ~float64](values ...N) N {
	var top N
	for _, v := range values {
		if v > top {
			top = v
		}
	}
	return top
}

// Tracker holds the usage last reported for one account.
type Tracker struct {
	mu   sync.Mutex
	used int
}

// Refresh stores the usage fetch reports within a second; a failed fetch leaves the old value.
func (t *Tracker) Refresh(ctx context.Context, fetch func(context.Context) (int, error)) {
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	used, err := fetch(ctx)
	if err != nil {
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	t.used = used
}

// Used returns the usage last stored.
func (t *Tracker) Used() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.used
}

// Await polls fetch until it answers without an error and returns the usage it reports.
func Await(fetch func() (int, error)) int {
	for {
		used, err := fetch()
		if err == nil {
			return used
		}
	}
}
