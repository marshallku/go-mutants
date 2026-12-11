package app

import (
	"fmt"
	"io"
	"os"
	"time"
)

const (
	clearLine = "\r\x1b[K"
	// heartbeatInterval is the least time between two progress lines on a stderr that is no terminal.
	heartbeatInterval = 30 * time.Second
)

// progress shows how many of the mutants have a verdict: on a terminal in one "[done/total]" line that it keeps
// up to date, elsewhere in a line of its own per verdict that comes heartbeatInterval or more after the last
// line, so that the log of a long run shows that it goes on.
type progress struct {
	w           io.Writer
	done, total int
	terminal    bool
	now         func() time.Time
	// started is when the run began, shown is when the last line was written.
	started, shown time.Time
}

// newProgress returns nil when opts turn progress off.
func newProgress(w io.Writer, opts options, total int) *progress {
	if opts.noProgress {
		return nil
	}
	start := time.Now()
	return &progress{w: w, total: total, terminal: isTerminal(w), now: time.Now, started: start, shown: start}
}

func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	return err == nil && info.Mode()&os.ModeCharDevice != 0
}

func (p *progress) step() {
	p.done++
	if p.terminal {
		fmt.Fprintf(p.w, "\r[%d/%d]", p.done, p.total)
		return
	}
	at := p.now()
	if at.Sub(p.shown) < heartbeatInterval {
		return
	}
	p.shown = at
	fmt.Fprintf(p.w, "go-mutants: %d/%d mutants done, %s elapsed\n", p.done, p.total, at.Sub(p.started).Round(time.Second))
}

func (p *progress) finish() {
	if p.terminal {
		fmt.Fprint(p.w, clearLine)
	}
}
