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
	Tests   []string
	Elapsed time.Duration
	// Detail explains an ERROR, or holds the configured reason of a SKIPPED mutant.
	Detail string
}
