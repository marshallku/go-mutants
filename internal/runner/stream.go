package runner

import (
	"bytes"
	"cmp"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	// maxEventLine bounds the bytes kept of one line of go test -json output; the rest of a longer line is dropped.
	maxEventLine = 256 << 10
	// maxOutputTail bounds the bytes kept of each package's test output, of the build output and of stderr.
	maxOutputTail = 64 << 10
	// maxFailedTests bounds the names of failed tests kept per package.
	maxFailedTests = 100
	// maxFailureExcerpt bounds the bytes of a failure excerpt, the notice of dropped output included.
	maxFailureExcerpt = 2 << 10
	// maxTrackedTests bounds the running tests of a package whose output is kept for a failure excerpt. A test
	// that starts while that many run has none; a failure of it falls back to the end of the package output.
	maxTrackedTests = 128
	// maxQuotedLine bounds how much of a line that is not an event an error quotes.
	maxQuotedLine = 200
	// maxEscape is the length of the longest escape sequence in a JSON string, \uXXXX.
	maxEscape = 6

	actionStart  = "start"
	actionOutput = "output"
	actionPass   = "pass"
	actionFail   = "fail"
	actionSkip   = "skip"

	timeoutPanicFormat = "panic: test timed out after %s\n"
	fatalError         = "fatal error: "
	signalReport       = "signal: "
	droppedNotice      = "[earlier output dropped]\n"
	closedOutput       = `"}`
)

// outOfMemory matches the fatal error of a Go runtime that the operating system refused memory.
var outOfMemory = regexp.MustCompile(
	`^fatal error: .*(out of memory|cannot allocate memory|cannot map pages|failed to reserve page summary memory)`)

// event is one line of `go test -json` output. Build output lines carry ImportPath instead of Package.
type event struct {
	Time        time.Time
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
	// startedAt is go test's time for the start of the test binary; zero when the event carried none.
	startedAt time.Time
	ranTest   bool
	// end is the event that ended the run, its pass, fail or skip without a test name; nil until it arrives.
	end *event
	// failed holds the names of the tests that failed, subtests included, in the order of their events.
	failed []string
	// timeoutPanic is the line the testing package ends the test binary with at its -timeout; "" looks for none.
	timeoutPanic string
	timeout      time.Duration
	// timedOut reports that line, no sooner after the start than the timeout allows it.
	timedOut bool
	death    death
	// addressError reports output with the error of a connect that found no local port.
	addressError bool
	// midLine reports that the output so far ends inside a line.
	midLine bool
	output  tail
	// running holds, by test name, the end of the output of each test that neither passed nor was skipped, until
	// the first test fails.
	running map[string]*tail
	// excerpt is the end of the output of the first test that failed.
	excerpt string
}

// death is what the last lines of a test binary's output say about its end. Any test event after them takes it
// back: a test binary that still reports on its tests did not die there.
type death struct {
	// starved reports a fatal error of a Go runtime that the operating system refused memory.
	starved bool
	// signalled reports that a signal ended the test binary while no test was running.
	signalled bool
	// limitFailure is the line ExecLimited left when it could not start the test binary, or "".
	limitFailure string
}

func (r *packageRun) observe(e event) {
	switch {
	case e.Action == actionStart:
		r.started = true
		r.startedAt = e.Time
	case e.Action == actionOutput:
		r.scan(e)
		r.track(e)
		r.addressError = r.addressError || addressError(e.Output)
	case e.Test != "":
		r.ranTest = true
		r.death = death{}
		r.settle(e)
	case r.end == nil && (e.Action == actionPass || e.Action == actionFail || e.Action == actionSkip):
		r.end = &e
	}
}

// track keeps the end of the output of the test that e belongs to, while no test has failed yet.
func (r *packageRun) track(e event) {
	if e.Test == "" || len(r.failed) > 0 {
		return
	}
	out := r.running[e.Test]
	if out == nil {
		if len(r.running) >= maxTrackedTests {
			return
		}
		if r.running == nil {
			r.running = map[string]*tail{}
		}
		out = &tail{limit: maxFailureExcerpt}
		r.running[e.Test] = out
	}
	out.WriteString(e.Output)
}

// settle records the end of test e. The first failure freezes the excerpt: with subtests that is the innermost
// one, whose parents fail after it.
func (r *packageRun) settle(e event) {
	switch e.Action {
	case actionPass, actionSkip:
		delete(r.running, e.Test)
	case actionFail:
		if len(r.failed) == 0 {
			r.excerpt = r.running[e.Test].excerpt()
			r.running = nil
		}
		if len(r.failed) < maxFailedTests {
			r.failed = append(r.failed, e.Test)
		}
	}
}

// failureOutput returns the end of the output of the first failed test of the package or, without one, the end
// of the whole output of the package; at most maxFailureExcerpt bytes.
func (r *packageRun) failureOutput() string {
	if r.excerpt != "" {
		return r.excerpt
	}
	return r.output.excerpt()
}

// scan keeps the end of the output and reads the lines that only the testing package, the Go runtime, go test
// and ExecLimited write: each starts a line of output, where a test that logs or quotes the same text indents
// it. Every output event holds one line or, of a long line, one piece.
func (r *packageRun) scan(e event) {
	r.output.WriteString(e.Output)
	startsLine := !r.midLine
	r.midLine = !strings.HasSuffix(e.Output, "\n")
	if !startsLine {
		return
	}
	switch {
	case r.timeoutPanic != "" && strings.HasPrefix(e.Output, r.timeoutPanic):
		r.timedOut = r.timedOut || r.overdue(e.Time)
	case strings.HasPrefix(e.Output, fatalError):
		r.death.starved = r.death.starved || outOfMemory.MatchString(e.Output)
	case e.Test != "":
	case strings.HasPrefix(e.Output, signalReport):
		r.death.signalled = true
	case strings.HasPrefix(e.Output, limitFailureLine):
		r.death.limitFailure = strings.TrimSpace(strings.TrimPrefix(e.Output, toolPrefix))
	}
}

// overdue reports whether at, go test's time for a line of output, lies a whole timeout after the start of the
// test binary. Sooner than that the timeout panic is not the testing package's.
func (r *packageRun) overdue(at time.Time) bool {
	return !r.startedAt.IsZero() && at.Sub(r.startedAt) >= r.timeout
}

// stream consumes `go test -json` output line by line while the process runs and keeps, for each package under
// test, only what a verdict needs: the output of a mutant that spawns goroutines without bound is its timeout
// panic with millions of stacks.
type stream struct {
	packages map[string]*packageRun
	build    tail
	// stop is called once a test binary timed out: what follows are the stacks of all its goroutines.
	stop func()
	// err is the first line that was not an event.
	err error
}

// newStream reads the events of packages, whose test binaries run with timeout; zero looks for no timeout panic.
func newStream(packages []string, timeout time.Duration, stop func()) *stream {
	s := &stream{packages: map[string]*packageRun{}, stop: stop}
	for _, pkg := range packages {
		run := &packageRun{timeout: timeout}
		if timeout > 0 {
			run.timeoutPanic = fmt.Sprintf(timeoutPanicFormat, timeout)
		}
		s.packages[pkg] = run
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
	if run.timedOut {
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

// tail keeps the end of what is written to it: the last limit bytes at least, twice that at most.
type tail struct {
	// limit is zero for maxOutputTail.
	limit   int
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
	limit := cmp.Or(t.limit, maxOutputTail)
	if len(t.buf) <= 2*limit {
		return
	}
	t.buf = append(t.buf[:0], t.buf[len(t.buf)-limit:]...)
	t.dropped = true
}

// excerpt returns the last maxFailureExcerpt bytes at most of the kept end, "" for a nil tail. When that is not
// all that was written, it says so and starts at a whole line if the end holds one.
func (t *tail) excerpt() string {
	if t == nil {
		return ""
	}
	if !t.dropped && len(t.buf) <= maxFailureExcerpt {
		return string(t.buf)
	}
	start := max(len(t.buf)-(maxFailureExcerpt-len(droppedNotice)), 0)
	kept := t.buf[start:]
	if start == 0 || t.buf[start-1] != '\n' {
		kept = fromLineStart(kept)
	}
	return droppedNotice + string(kept)
}

// fromLineStart drops the partial line that b starts with, unless b holds no other line; then it drops at most
// the partial character.
func fromLineStart(b []byte) []byte {
	if _, rest, found := bytes.Cut(b, []byte("\n")); found && len(rest) > 0 {
		return rest
	}
	for len(b) > 0 && !utf8.RuneStart(b[0]) {
		b = b[1:]
	}
	return b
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
