package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/marshallku/go-mutants/internal/report"
)

func TestConfigDefaults(t *testing.T) {
	// TestWaitUrgent only waits; the 2 s pause it hits when urgent turns false outlasts the configured timeout.
	// Its one priority is urgent, so the return for the others never runs.
	const config = "mutators = \"return-flip\"\ntimeout = \"500ms\"\n"
	tests := []struct {
		name string
		args []string
		want map[string]verdict
	}{
		{
			name: "from the configuration",
			args: []string{"all"},
			want: map[string]verdict{
				"pacer.go:urgent:RETURN_BOOL_FLIP:1": timedOut,
				"pacer.go:urgent:RETURN_BOOL_FLIP:2": uncovered,
			},
		},
		{
			name: "overridden by flags",
			args: []string{"all", "--timeout", "20s", "--mutators", "return-flip,cond-negate"},
			want: map[string]verdict{
				"pacer.go:urgent:RETURN_BOOL_FLIP:1": lived,
				"pacer.go:urgent:RETURN_BOOL_FLIP:2": uncovered,
				"pacer.go:urgent:COND_NEGATE:1":      lived,
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			copyFixture(t, "pacer", dir)
			writeConfig(t, dir, config)
			runJSON(t, dir, tt.args...).check(t, report.ExitGaps, tt.want)
		})
	}
}

func TestNoProgressWithoutTerminal(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	copyFixture(t, "greeter", dir)
	stderr, err := os.Create(filepath.Join(t.TempDir(), "stderr"))
	if err != nil {
		t.Fatal(err)
	}
	defer stderr.Close()
	var stdout strings.Builder
	code := run(t.Context(), invocation{dir: dir, args: []string{"all"}, stdout: &stdout, stderr: stderr})
	written, err := os.ReadFile(stderr.Name())
	if err != nil {
		t.Fatal(err)
	}
	if code != report.ExitClean || len(written) > 0 {
		t.Errorf("exit %d, stderr %q; want 0 and nothing on a stderr that is a file", code, written)
	}
}
