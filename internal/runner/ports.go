package runner

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/marshallku/go-mutants/internal/mutant"
)

const (
	// LocalPortWait is how long a run waits for a local port, and how long the runs stay apart after one that
	// may have run out of them: a closed connection holds its port 30 s on macOS and 60 s on Linux.
	LocalPortWait = 75 * time.Second
	// maxAttempts bounds the runs of a mutant whose KILLED verdict the lack of local ports may have caused.
	maxAttempts   = 3
	probeInterval = time.Second

	// macAddressError and linuxAddressError are how the two systems word EADDRNOTAVAIL, which a connect returns
	// when no local port is left.
	macAddressError   = "can't assign requested address"
	linuxAddressError = "cannot assign requested address"
)

// ProbeLocalPort connects to a listener on 127.0.0.1 and returns an error only when the system has no local
// address or port to give, EADDRNOTAVAIL or EADDRINUSE. Any other failure, such as a missing loopback
// interface, returns nil: the probe cannot tell, and a broken probe must not hold up the run.
func ProbeLocalPort() error {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return portError(err)
	}
	conn, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		return portError(errors.Join(err, ln.Close()))
	}
	// A reset leaves no TIME_WAIT behind, so probing does not use up the ports it looks for.
	if tcp, ok := conn.(*net.TCPConn); ok {
		if err := tcp.SetLinger(0); err != nil {
			return portError(errors.Join(err, conn.Close(), ln.Close()))
		}
	}
	return portError(errors.Join(conn.Close(), ln.Close()))
}

func portError(err error) error {
	if errors.Is(err, syscall.EADDRNOTAVAIL) || errors.Is(err, syscall.EADDRINUSE) {
		return err
	}
	return nil
}

// addressError reports output with the error of a connect that found no local port. It usually arrives
// indented inside a test's log line, so it counts anywhere in the line.
func addressError(output string) bool {
	return strings.Contains(output, linuxAddressError) || strings.Contains(output, macAddressError)
}

// portGate keeps the mutant runs of one Run from judging a mutant by tests that failed for lack of local ports.
type portGate struct {
	probe func() error
	wait  time.Duration
	// runs is the lock of schedule.runs: the gate holds it for reading in the first run of a mutant and for
	// writing in the later ones.
	runs *sync.RWMutex
	mu   sync.Mutex
	// quietUntil is when the ports that a suspect run may have used up are free again.
	quietUntil time.Time
	// sharedEnd is when the last first run of a mutant ended.
	sharedEnd time.Time
}

// newPortGate returns nil when cfg has no probe.
func newPortGate(cfg Config, runs *sync.RWMutex) *portGate {
	if cfg.PortProbe == nil {
		return nil
	}
	return &portGate{probe: cfg.PortProbe, wait: cfg.PortWait, runs: runs}
}

// judge runs a mutant up to maxAttempts times through run: once alongside the other mutants, again on its own
// for as long as a KILLED verdict is suspect.
func (g *portGate) judge(ctx context.Context, run func() verdict) verdict {
	v, suspect := g.shared(ctx, run)
	if !suspect {
		return v
	}
	g.quietAfter(time.Now())
	v, suspect = g.alone(ctx, run)
	if !suspect {
		return v
	}
	if err := g.probe(); err != nil {
		return verdict{status: mutant.StatusError, detail: fmt.Sprintf(
			"local ports ran out in all %d runs, so the verdict is unknown: %v", maxAttempts, err)}
	}
	v.detail = fmt.Sprintf("the tests failed with an address error, as when local ports run out, in all %d runs, "+
		"the last %d with no other mutant running", maxAttempts, maxAttempts-1)
	return v
}

// shared runs once the ports are free, alongside the other first runs, and reports whether the verdict is suspect.
func (g *portGate) shared(ctx context.Context, run func() verdict) (verdict, bool) {
	for {
		if err := g.ready(ctx); err != nil {
			return errorVerdict(err), false
		}
		g.runs.RLock()
		if g.quietLeft() <= 0 {
			break
		}
		g.runs.RUnlock()
	}
	defer g.runs.RUnlock()
	v := run()
	g.sharedEnded(time.Now())
	return v, g.suspect(v)
}

// alone runs the re-runs of a suspect mutant, as long as the verdict stays suspect, with no other run going on.
// Each starts g.wait after the run before it ended at the soonest: the first after the last first run of any
// mutant, the next after the one before. It reports whether the last verdict is suspect.
func (g *portGate) alone(ctx context.Context, run func() verdict) (verdict, bool) {
	g.runs.Lock()
	defer g.runs.Unlock()
	g.quietAfter(g.lastSharedEnd())
	for range maxAttempts - 2 {
		v, suspect := g.rerun(ctx, run)
		if !suspect {
			return v, false
		}
		g.quietAfter(time.Now())
	}
	return g.rerun(ctx, run)
}

func (g *portGate) rerun(ctx context.Context, run func() verdict) (verdict, bool) {
	if err := g.ready(ctx); err != nil {
		return errorVerdict(err), false
	}
	v := run()
	return v, g.suspect(v)
}

// suspect reports a KILLED verdict that the lack of local ports may have caused.
func (g *portGate) suspect(v verdict) bool {
	return v.status == mutant.StatusKilled && (v.addressError || g.probe() != nil)
}

// quietAfter keeps the next runs from starting until g.wait after end, when the ports that a run ending then
// may have used up are free again.
func (g *portGate) quietAfter(end time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if until := end.Add(g.wait); until.After(g.quietUntil) {
		g.quietUntil = until
	}
}

func (g *portGate) sharedEnded(at time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if at.After(g.sharedEnd) {
		g.sharedEnd = at
	}
}

func (g *portGate) lastSharedEnd() time.Time {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.sharedEnd
}

func (g *portGate) quietLeft() time.Duration {
	g.mu.Lock()
	defer g.mu.Unlock()
	return time.Until(g.quietUntil)
}

// ready waits until the runs no longer have to stay apart and the probe finds a local port. It fails when the
// probe has found none for g.wait, or when ctx is cancelled.
func (g *portGate) ready(ctx context.Context) error {
	var failingSince time.Time
	for {
		if left := g.quietLeft(); left > 0 {
			if err := sleep(ctx, left); err != nil {
				return err
			}
			continue
		}
		err := g.probe()
		if err == nil {
			return nil
		}
		if failingSince.IsZero() {
			failingSince = time.Now()
		}
		left := g.wait - time.Since(failingSince)
		if left <= 0 {
			return fmt.Errorf("no free local port for %s: %w", g.wait, err)
		}
		if err := sleep(ctx, min(probeInterval, left)); err != nil {
			return err
		}
	}
}

func sleep(ctx context.Context, d time.Duration) error {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func errorVerdict(err error) verdict {
	return verdict{status: mutant.StatusError, detail: err.Error()}
}
