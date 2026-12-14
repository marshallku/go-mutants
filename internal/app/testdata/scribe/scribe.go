// Package scribe places files in a directory.
package scribe

import "path/filepath"

// Place returns where name goes in dir, or name itself when dir is empty.
func Place(dir, name string) string {
	if dir != "" {
		return filepath.Join(dir, name)
	}
	return name
}
