// Package gocache keeps a private Go build cache for one run of the tool and holds it near a size limit.
package gocache

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
)

const (
	// runPattern names the directory of one run below the parent; stale runs are found by it.
	runPattern = "run-"
	// lockName is the lock file of the parent and of every run directory.
	lockName  = "lock"
	cacheName = "gocache"
	ownerOnly = 0o700
)

// Cache is the private build cache of one run, which nothing else uses.
type Cache struct {
	// Dir is the build cache directory, for the go command's GOCACHE.
	Dir string
	run string
	// lock is held for the lifetime of the cache, so that another run can tell it from the cache of a dead
	// one; nil where there is no such lock.
	lock *os.File
}

// Open creates a build cache of its own below parent, which it creates when missing. Before that it removes
// the caches that runs which are no longer alive left below parent, and passes every error doing so to warn
// without failing. Close removes the cache.
func Open(parent string, warn func(error)) (_ *Cache, err error) {
	if err := os.MkdirAll(parent, ownerOnly); err != nil {
		return nil, fmt.Errorf("build cache: %w", err)
	}
	unlock, err := lockParent(parent)
	if err != nil {
		return nil, fmt.Errorf("build cache: %w", err)
	}
	defer func() {
		err = errors.Join(err, unlock())
	}()
	if err := removeStale(parent); err != nil {
		warn(fmt.Errorf("remove the build cache of a run that is gone: %w", err))
	}
	c, err := create(parent)
	if err != nil {
		return nil, fmt.Errorf("build cache: %w", err)
	}
	return c, nil
}

func create(parent string) (_ *Cache, err error) {
	run, err := os.MkdirTemp(parent, runPattern)
	if err != nil {
		return nil, err
	}
	c := &Cache{Dir: filepath.Join(run, cacheName), run: run}
	defer func() {
		if err != nil {
			err = errors.Join(err, c.Close())
		}
	}()
	if c.lock, err = holdLock(filepath.Join(run, lockName)); err != nil {
		return nil, err
	}
	return c, os.Mkdir(c.Dir, ownerOnly)
}

// Close removes the cache with everything in it.
func (c *Cache) Close() error {
	err := os.RemoveAll(c.run)
	if c.lock != nil {
		err = errors.Join(err, c.lock.Close())
	}
	return err
}

// Bound holds a build cache near a size limit by removing what was added to it after the bound was made.
type Bound struct {
	dir   string
	limit int64
	keep  map[string]bool
	// KeepSize is the size in bytes of the files that the bound never removes.
	KeepSize int64
}

// NewBound bounds the build cache in dir to limit bytes. The files in it now are the keep set, which Trim never
// removes.
func NewBound(dir string, limit int64) (*Bound, error) {
	b := &Bound{dir: dir, limit: limit, keep: map[string]bool{}}
	err := walkFiles(dir, func(rel string, size int64) error {
		b.keep[rel] = true
		b.KeepSize += size
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("build cache: %w", err)
	}
	return b, nil
}

func (b *Bound) Over() (bool, error) {
	var total int64
	err := walkFiles(b.dir, func(_ string, size int64) error {
		total += size
		return nil
	})
	if err != nil {
		return false, fmt.Errorf("build cache: %w", err)
	}
	return total > b.limit, nil
}

// Trim removes every file of the cache that is not in the keep set. No go command may use the cache meanwhile.
func (b *Bound) Trim() error {
	err := walkFiles(b.dir, func(rel string, _ int64) error {
		if b.keep[rel] {
			return nil
		}
		return ignoreGone(os.Remove(filepath.Join(b.dir, rel)))
	})
	if err != nil {
		return fmt.Errorf("trim the build cache: %w", err)
	}
	return nil
}

// walkFiles calls visit with the path relative to dir and the size of every regular file below dir. A file the
// go command removes meanwhile, as it does when it trims old entries, is left out.
func walkFiles(dir string, visit func(rel string, size int64) error) error {
	return filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return ignoreGone(err)
		}
		if !entry.Type().IsRegular() {
			return nil
		}
		info, err := entry.Info()
		if err != nil {
			return ignoreGone(err)
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		return visit(rel, info.Size())
	})
}

func ignoreGone(err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	return err
}
