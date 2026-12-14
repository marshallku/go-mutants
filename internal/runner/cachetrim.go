package runner

import (
	"sync"
	"time"

	"github.com/marshallku/go-mutants/internal/gocache"
)

// CacheCheckInterval is how often a run measures its bounded build cache: often enough that a few hundred
// mutant builds do not pile up in between, rarely enough that the walk of the cache costs nothing.
const CacheCheckInterval = time.Minute

// schedule is what the mutant runs of one Run share.
type schedule struct {
	// runs is held for reading by every run that may overlap other runs, and for writing by whatever no run may
	// overlap: the later runs of a suspect mutant and a trim of the build cache.
	runs *sync.RWMutex
	gate *portGate
	trim *cacheTrim
}

func newSchedule(cfg Config) schedule {
	runs := &sync.RWMutex{}
	return schedule{runs: runs, gate: newPortGate(cfg, runs), trim: newCacheTrim(cfg, runs)}
}

// cacheTrim holds the build cache of a run near its limit.
type cacheTrim struct {
	bound *gocache.Bound
	every time.Duration
	warn  func(error)
	runs  *sync.RWMutex
	// mu is held by the one check going on; the others skip theirs.
	mu   sync.Mutex
	last time.Time
}

// newCacheTrim returns nil when cfg has no Cache.
func newCacheTrim(cfg Config, runs *sync.RWMutex) *cacheTrim {
	if cfg.Cache == nil {
		return nil
	}
	return &cacheTrim{bound: cfg.Cache, every: cfg.CacheCheck, warn: cfg.Warn, runs: runs, last: time.Now()}
}

// check measures the cache when CacheCheck has passed since the last measure, and trims it when it is over its
// limit, as soon as no run holds the runs lock. The caller holds no lock.
func (t *cacheTrim) check() {
	if t == nil || !t.mu.TryLock() {
		return
	}
	defer t.mu.Unlock()
	if time.Since(t.last) < t.every {
		return
	}
	t.last = time.Now()
	over, err := t.bound.Over()
	if err == nil && over {
		err = t.trim()
	}
	if err != nil {
		t.warn(err)
	}
}

func (t *cacheTrim) trim() error {
	t.runs.Lock()
	defer t.runs.Unlock()
	return t.bound.Trim()
}
