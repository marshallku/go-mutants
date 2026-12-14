package store

import (
	"os"
	"path/filepath"
	"testing"
)

// TestSave writes where Path says, which is the home directory once a mutant flips the check of dir.
func TestSave(t *testing.T) {
	dir := t.TempDir()
	path, err := Path(dir, marker)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(path) != dir {
		t.Errorf("Path(%q) = %q, outside the directory", dir, path)
	}
}

// TestSettings writes into the configuration directory, as a test that sets up a program's settings does.
func TestSettings(t *testing.T) {
	dir, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, marker), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}
