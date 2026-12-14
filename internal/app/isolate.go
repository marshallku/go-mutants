package app

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/marshallku/go-mutants/internal/config"
	"github.com/marshallku/go-mutants/internal/gocache"
	"github.com/marshallku/go-mutants/internal/runner"
)

const (
	// cacheDirName is the directory below the user's cache directory that holds the private build caches.
	cacheDirName  = "go-mutants"
	emptyHomeHint = "hint: the tests run with an empty home directory; if they need yours, use --" + flagKeepHome +
		" or keep_home = true in " + config.FileName
)

// environment returns what every go test of the run in root gets: the go command's settings as the tool's own
// environment has them, an empty home unless the options keep it, and, with a cache limit, a private build
// cache, which the caller closes. Without a cache limit the returned cache is nil.
func (o options) environment(ctx context.Context, inv invocation, root string) (runner.Environment, *privateCache, error) {
	settings, err := runner.GoSettings(ctx, root)
	if err != nil {
		return runner.Environment{}, nil, err
	}
	env := runner.Environment{Settings: settings, EmptyHome: !o.keepHome}
	if o.cacheLimit <= 0 {
		return env, nil, nil
	}
	parent, err := os.UserCacheDir()
	if err != nil {
		return runner.Environment{}, nil, fmt.Errorf("build cache: %w; --%s 0 uses your own", err, flagCacheLimit)
	}
	cache, err := gocache.Open(filepath.Join(parent, cacheDirName), inv.warn)
	if err != nil {
		return runner.Environment{}, nil, err
	}
	env.Settings = append(env.Settings, "GOCACHE="+cache.Dir)
	return env, &privateCache{cache: cache, limit: o.cacheLimit, stderr: inv.stderr}, nil
}

// privateCache is the build cache of a run with a cache limit.
type privateCache struct {
	cache  *gocache.Cache
	limit  config.Size
	stderr io.Writer
}

// bound takes what the baseline left in the cache, which every mutant build reuses, as what a trim keeps, and
// warns when that alone is over the limit. Without a cache it returns nil.
func (c *privateCache) bound() (*gocache.Bound, error) {
	if c == nil {
		return nil, nil
	}
	b, err := gocache.NewBound(c.cache.Dir, int64(c.limit))
	if err != nil {
		return nil, err
	}
	if kept := config.Size(b.KeepSize); kept > c.limit {
		fmt.Fprintf(c.stderr, "go-mutants: warning: the baseline left %s in the build cache, more than the cache "+
			"limit of %s; the cache is trimmed back to these %s, which every mutant build reuses\n", kept, c.limit, kept)
	}
	return b, nil
}

func (c *privateCache) close() error {
	if c == nil {
		return nil
	}
	return c.cache.Close()
}

// homeHint ends err, the failure of a baseline, with a hint when its tests ran with an empty home.
func homeHint(err error, env runner.Environment) error {
	if !env.EmptyHome {
		return err
	}
	return fmt.Errorf("%w\n%s", err, emptyHomeHint)
}
