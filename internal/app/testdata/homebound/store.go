// Package store decides where files are saved.
package store

import (
	"os"
	"path/filepath"
)

// Path returns where name is saved: in dir, or in the home directory when dir is empty.
func Path(dir, name string) (string, error) {
	if dir != "" {
		return filepath.Join(dir, name), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, name), nil
}
