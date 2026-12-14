//go:build unix && !aix && !solaris

package gocache_test

import (
	"bufio"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/gocache"
)

// holdEnv, when set, makes this test binary open a cache below the directory it names, print the cache's Dir
// and wait to be killed: a run of the tool that is alive, until it is killed without a chance to clean up.
const holdEnv = "GOCACHE_TEST_HOLD_BELOW"

func TestMain(m *testing.M) {
	if parent := os.Getenv(holdEnv); parent != "" {
		c, err := gocache.Open(parent, func(err error) { panic(err) })
		if err != nil {
			panic(err)
		}
		fmt.Println(c.Dir)
		select {}
	}
	os.Exit(m.Run())
}

// holder starts a process that holds a cache below parent and returns the process and the cache's directory.
func holder(t *testing.T, parent string) (*exec.Cmd, string) {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), holdEnv+"="+parent)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
	})
	dir, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("the holder printed no cache directory: %v", err)
	}
	return cmd, strings.TrimSpace(dir)
}

func TestOpenRemovesOnlyTheCachesOfDeadRuns(t *testing.T) {
	tests := []struct {
		name   string
		killed bool
	}{
		{name: "a run that was killed", killed: true},
		{name: "a run that is alive", killed: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			parent := t.TempDir()
			other, otherDir := holder(t, parent)
			if tt.killed {
				if err := other.Process.Kill(); err != nil {
					t.Fatal(err)
				}
				_ = other.Wait()
			}

			c, err := gocache.Open(parent, func(err error) { t.Error(err) })
			if err != nil {
				t.Fatal(err)
			}
			defer c.Close()

			_, err = os.Stat(otherDir)
			if gone := errors.Is(err, fs.ErrNotExist); gone != tt.killed {
				t.Errorf("the other run's cache is gone: %t (%v), want %t", gone, err, tt.killed)
			}
			if _, err := os.Stat(c.Dir); err != nil {
				t.Errorf("the new cache: %v", err)
			}
		})
	}
}
