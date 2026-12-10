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
	Elapsed  time.Duration
	// Detail explains an ERROR, a NOT_COVERED or a kill by the memory limit, or holds the configured reason of a
	// SKIPPED mutant.
	Detail string
}
