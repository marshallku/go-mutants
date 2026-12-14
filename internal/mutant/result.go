package mutant

import "time"

type Status string

const (
	StatusKilled     Status = "KILLED"
	StatusLived      Status = "LIVED"
	StatusNotCovered Status = "NOT_COVERED"
	StatusTimedOut   Status = "TIMED_OUT"
	StatusNotViable  Status = "NOT_VIABLE"
	StatusError      Status = "ERROR"
	StatusSkipped    Status = "SKIPPED"
	StatusPending    Status = "PENDING"
)

// Class is what a result asks of its reader, the one grouping behind every report and the exit code.
type Class int

const (
	// ClassSettled needs no attention: the mutant was caught, cannot be built or is suppressed.
	ClassSettled Class = iota
	// ClassGap is a survivor that the tests should have caught.
	ClassGap
	// ClassOutput is a survivor that only drops output, where the run does not count those as gaps.
	ClassOutput
	// ClassUnjudged is a mutant whose run failed before a verdict.
	ClassUnjudged
	ClassPending
)

// Class groups the result. A mutant survives when its tests pass or when none of them executes it;
// outputIsGap makes a survivor with the output hint a gap.
func (r Result) Class(outputIsGap bool) Class {
	switch r.Status {
	case StatusError:
		return ClassUnjudged
	case StatusPending:
		return ClassPending
	case StatusLived, StatusNotCovered:
		if r.Mutant.Hint == HintOutput && !outputIsGap {
			return ClassOutput
		}
		return ClassGap
	}
	return ClassSettled
}

// Result is the verdict on one mutant.
type Result struct {
	Mutant Mutant
	Status Status
	// Tests lists the package patterns, relative to the module root, whose tests ran against the mutant.
	Tests []string
	// KilledBy lists, sorted, the tests that failed against a KILLED mutant: the first one to fail and the tests
	// it is a subtest of, because a mutant run stops at the first failure. It is empty when the test binary died
	// without failing a test. When Tests holds several packages, each name is <pattern>:<test> and every package
	// that failed before the run stopped contributes its own.
	KilledBy []string
	// Failure is set for a KILLED mutant only: the end of the output of the first test that failed or, when the
	// test binary died without one, of the whole output of the package, at most 2 KiB. With several packages it
	// is the one of the first package in Tests that failed a test or died.
	Failure string
	Elapsed time.Duration
	// Detail explains an ERROR, a NOT_COVERED or a kill by the memory limit, or holds the configured reason of a
	// SKIPPED mutant.
	Detail string
}
