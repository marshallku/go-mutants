package scribe

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPlace writes and removes through Place, so a mutant that loses dir does both in the package directory.
func TestPlace(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(Place(dir, "out.txt"), []byte("out\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(Place(dir, "old.txt")); err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "out.txt")); err != nil {
		t.Fatal(err)
	}
}
