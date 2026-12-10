// Package testmod writes throwaway Go modules for tests that need real, type-checked packages.
package testmod

import (
	"os"
	"path/filepath"
	"testing"
)

const (
	// ModulePath is the module path of every module Write creates.
	ModulePath = "example.com/fixture"

	goMod = "module " + ModulePath + "\n\ngo 1.24\n"
)

// Write creates a module in a temporary directory from files, keyed by slash-separated path relative to the
// module root, and returns the root.
func Write(t testing.TB, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	writeFile(t, filepath.Join(root, "go.mod"), goMod)
	for name, content := range files {
		writeFile(t, filepath.Join(root, filepath.FromSlash(name)), content)
	}
	return root
}

func writeFile(t testing.TB, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}
