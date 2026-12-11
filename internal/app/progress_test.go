package app

import (
	"strings"
	"testing"
	"time"
)

func TestHeartbeat(t *testing.T) {
	start := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	var out strings.Builder
	var elapsed time.Duration
	shown := progress{w: &out, total: 5, started: start, shown: start, now: func() time.Time { return start.Add(elapsed) }}
	steps := []struct {
		at   time.Duration
		want string
	}{
		{29 * time.Second, ""},
		{30 * time.Second, "go-mutants: 2/5 mutants done, 30s elapsed\n"},
		{59 * time.Second, ""},
		{95*time.Second + 400*time.Millisecond, "go-mutants: 4/5 mutants done, 1m35s elapsed\n"},
		{96 * time.Second, ""},
	}
	for _, s := range steps {
		out.Reset()
		elapsed = s.at
		shown.step()
		if out.String() != s.want {
			t.Errorf("verdict after %s wrote %q, want %q", s.at, out.String(), s.want)
		}
	}
	out.Reset()
	if shown.finish(); out.Len() > 0 {
		t.Errorf("the end wrote %q, want nothing where no line is kept up to date", out.String())
	}
}
