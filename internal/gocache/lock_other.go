//go:build !unix || aix || solaris

package gocache

import "os"

// Without flock the cache of a dead run cannot be told from the cache of a live one, so no run takes a lock and
// none removes another's cache.
func lockParent(string) (unlock func() error, err error) {
	return func() error { return nil }, nil
}

func holdLock(string) (*os.File, error) {
	return nil, nil
}

func removeStale(string) error {
	return nil
}
