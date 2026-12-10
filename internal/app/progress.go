package app

import (
	"fmt"
	"io"
	"os"
)

const clearLine = "\r\x1b[K"

// progress keeps one "[done/total]" line up to date on a terminal.
type progress struct {
	w           io.Writer
	done, total int
}

// newProgress returns nil when opts turn progress off or w is not a terminal.
func newProgress(w io.Writer, opts options, total int) *progress {
	if opts.noProgress || !isTerminal(w) {
		return nil
	}
	return &progress{w: w, total: total}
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
	fmt.Fprintf(p.w, "\r[%d/%d]", p.done, p.total)
}

func (p *progress) clear() {
	fmt.Fprint(p.w, clearLine)
}
