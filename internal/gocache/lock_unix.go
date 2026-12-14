//go:build unix && !aix && !solaris

package gocache

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

// lockParent waits for the lock of parent, which keeps the creation of a run directory and the removal of stale
// ones apart: a run directory that is made but not yet locked would look stale.
func lockParent(parent string) (unlock func() error, err error) {
	f, err := holdLock(filepath.Join(parent, lockName))
	if err != nil {
		return nil, err
	}
	return f.Close, nil
}

// holdLock opens path, created when missing, and waits for an exclusive lock on it, which lasts until the file
// is closed or the process ends.
func holdLock(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return nil, errors.Join(err, f.Close())
	}
	return f, nil
}

// removeStale removes every run directory below parent whose lock no process holds. The caller holds the lock of
// parent, so a run directory without a lock file is one whose run died before it took the lock.
func removeStale(parent string) error {
	entries, err := os.ReadDir(parent)
	if err != nil {
		return err
	}
	var errs []error
	for _, entry := range entries {
		if !entry.IsDir() || !strings.HasPrefix(entry.Name(), runPattern) {
			continue
		}
		errs = append(errs, removeIfStale(filepath.Join(parent, entry.Name())))
	}
	return errors.Join(errs...)
}

func removeIfStale(run string) error {
	f, err := os.OpenFile(filepath.Join(run, lockName), os.O_RDWR, 0)
	if errors.Is(err, os.ErrNotExist) {
		return os.RemoveAll(run)
	}
	if err != nil {
		return err
	}
	defer f.Close()
	err = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
	if errors.Is(err, syscall.EWOULDBLOCK) {
		return nil
	}
	if err != nil {
		return err
	}
	return os.RemoveAll(run)
}
