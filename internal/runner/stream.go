package runner

import (
	"bytes"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

const (
	// maxEventLine bounds the bytes kept of one line of go test -json output; the rest of a longer line is dropped.
	maxEventLine = 256 << 10
	// maxOutputTail bounds the bytes kept of each package's test output, of the build output and of stderr.
	maxOutputTail = 64 << 10
	// maxFailedTests bounds the names of failed tests kept per package.
	maxFailedTests = 100
	// maxQuotedLine bounds how much of a line that is not an event an error quotes.
	maxQuotedLine = 200
	// maxEscape is the length of the longest escape sequence in a JSON string, \uXXXX.
	maxEscape = 6

	actionStart  = "start"
	actionRun    = "run"
	actionOutput = "output"
	actionPass   = "pass"
	actionFail   = "fail"
	actionSkip   = "skip"

	timeoutPanic  = "panic: test timed out after "
	fatalError    = "fatal error: "
	signalReport  = "signal: "
	droppedNotice = "[earlier output dropped]\n"
	closedOutput  = `"}`
)

// event is one line of `go test -json` output. Build output lines carry ImportPath instead of Package.
type event struct {
	Action      string
	Package     string
	ImportPath  string
	Test        string
	Output      string
	Elapsed     float64
	FailedBuild string
}

// packageRun is what the events of one package under test add up to.
type packageRun struct {
	// started reports that the test binary was built and started.
	started bool
	ranTest bool
	// end is the event that ended the run, its pass, fail or skip without a test name; nil until it arrives.
	end *event
	// failed holds the names of the tests that failed, subtests included, in the order of their events.
	failed []string
	// timedOut reports the panic of the test binary's own -timeout.
	timedOut bool
	// starved reports a fatal error of a Go runtime that the operating system refused memory.
	starved bool
	// signalled reports that a signal ended the test binary before it could print anything.
	signalled bool
	// limitFailure is the line ExecLimited left when it could not start the test binary, or "".
	limitFailure string
	output       tail
}

// dying reports that the test binary printed the timeout panic or the fatal error it ends with. Nothing it
// prints after that changes its verdict: what follows are the stacks of all its goroutines.
func (r *packageRun) dying() bool {
	return r.timedOut || r.starved
}

func (r *packageRun) observe(e event) {
	switch {
	case e.Action == actionStart:
		r.started = true
	case e.Action == actionRun:
		r.ranTest = true
	case e.Action == actionOutput:
		r.scan(e.Output)
	case e.Test != "":
		if e.Action == actionFail && len(r.failed) < maxFailedTests {
			r.failed = append(r.failed, e.Test)
		}
	case r.end == nil && (e.Action == actionPass || e.Action == actionFail || e.Action == actionSkip):
		r.end = &e
	}
}

// scan keeps the end of the output and the marks a verdict depends on, which may lie anywhere in it. Every
// output event holds one line or, of a long line, one piece.
func (r *packageRun) scan(text string) {
	r.output.WriteString(text)
	r.timedOut = r.timedOut || strings.Contains(text, timeoutPanic)
	r.starved = r.starved || holds(text, fatalError, outOfMemory)
	r.signalled = r.signalled || holds(text, signalReport, killedBySignal)
	if reason, ok := limitFailureIn(text); ok && r.limitFailure == "" {
		r.limitFailure = reason
	}
}

// holds reports whether mark matches text. Every match of mark contains literal, and looking for that first
// keeps a test binary that floods its output from waiting on the reader until its timeout.
func holds(text, literal string, mark *regexp.Regexp) bool {
	return strings.Contains(text, literal) && mark.MatchString(text)
}

// stream consumes `go test -json` output line by line while the process runs and keeps, for each package under
// test, only what a verdict needs: the output of a mutant that spawns goroutines without bound is its timeout
// panic with millions of stacks.
type stream struct {
	packages map[string]*packageRun
	build    tail
	// stop, when set, is called once a test binary is dying.
	stop func()
	// err is the first line that was not an event.
	err error
}

func newStream(packages []string) *stream {
	s := &stream{packages: map[string]*packageRun{}}
	for _, pkg := range packages {
		s.packages[pkg] = &packageRun{}
	}
	return s
}

func (s *stream) observe(line []byte, cut bool) {
	e, err := decode(line, cut)
	if err != nil {
		if s.err == nil {
			s.err = err
		}
		return
	}
	if e.ImportPath != "" {
		s.build.WriteString(e.Output)
		return
	}
	run := s.packages[e.Package]
	if run == nil {
		return
	}
	run.observe(e)
	if s.stop != nil && run.dying() {
		s.stop()
	}
}

func decode(line []byte, cut bool) (event, error) {
	var e event
	if err := json.Unmarshal(line, &e); err == nil {
		return e, nil
	}
	if cut {
		if e, ok := decodeCut(line); ok {
			return e, nil
		}
	}
	return event{}, fmt.Errorf("go test -json printed a line that is not an event: %q", line[:min(len(line), maxQuotedLine)])
}

// decodeCut decodes an event whose line was cut inside its output text, the one field without a bound: it ends
// the string and the object there, after dropping the escape sequence the cut may have split.
func decodeCut(line []byte) (event, bool) {
	for dropped := range min(maxEscape, len(line)) {
		var e event
		kept := line[:len(line)-dropped]
		if json.Unmarshal(append(kept[:len(kept):len(kept)], closedOutput...), &e) == nil {
			return e, true
		}
	}
	return event{}, false
}

// lineWriter passes every line written to it, without its newline, to handle. A line longer than maxEventLine
// is passed cut to that length.
type lineWriter struct {
	handle func(line []byte, cut bool)
	line   []byte
	cut    bool
}

func (w *lineWriter) Write(p []byte) (int, error) {
	written := len(p)
	for len(p) > 0 {
		chunk, rest, ended := bytes.Cut(p, []byte("\n"))
		if room := maxEventLine - len(w.line); len(chunk) > room {
			chunk = chunk[:room]
			w.cut = true
		}
		w.line = append(w.line, chunk...)
		if ended {
			w.flush()
		}
		p = rest
	}
	return written, nil
}

// flush passes on the line gathered so far; after the last Write that is the line a killed process left torn.
func (w *lineWriter) flush() {
	if len(w.line) == 0 {
		return
	}
	w.handle(w.line, w.cut)
	w.line, w.cut = w.line[:0], false
}

// tail keeps the end of what is written to it: the last maxOutputTail bytes at least, twice that at most.
type tail struct {
	buf     []byte
	dropped bool
}

func (t *tail) Write(p []byte) (int, error) {
	t.buf = append(t.buf, p...)
	t.trim()
	return len(p), nil
}

func (t *tail) WriteString(s string) {
	t.buf = append(t.buf, s...)
	t.trim()
}

func (t *tail) trim() {
	if len(t.buf) <= 2*maxOutputTail {
		return
	}
	t.buf = append(t.buf[:0], t.buf[len(t.buf)-maxOutputTail:]...)
	t.dropped = true
}

// String returns the kept end; after a drop it says so and starts at the first whole line.
func (t *tail) String() string {
	if !t.dropped {
		return string(t.buf)
	}
	kept := t.buf
	if _, lines, found := bytes.Cut(kept, []byte("\n")); found {
		kept = lines
	}
	return droppedNotice + string(kept)
}
