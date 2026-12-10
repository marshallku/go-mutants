// Package meter turns usage samples into billable figures.
package meter

const (
	bulkUnits  = 1000
	spikeUnits = 500
)

const (
	FlagTrial uint8 = 1
	FlagBurst uint8 = 2
)

// Tier names the price tier for a monthly unit count.
func Tier(units int) string {
	if units >= bulkUnits {
		return "bulk"
	}
	return "standard"
}

func Exceeded(used, quota int) bool {
	return used > quota
}

// Total sums the non-negative samples and counts the negative ones it ignored.
func Total(samples []int) (total, ignored int) {
	for _, s := range samples {
		if s < 0 {
			ignored++
			continue
		}
		total += s
	}
	return total, ignored
}

// Active reports whether a plan may record usage.
func Active(paid, trial bool) bool {
	return paid || trial
}

// Throttled reports whether requests must slow down.
func Throttled(overQuota, burst bool) bool {
	return overQuota && !burst
}

// Credit returns the ledger entry for a refund: a negative charge.
func Credit(amount int) int {
	return -amount
}

// Cost prices units at rate cents each.
func Cost(units, rate int) int {
	return units * rate
}

// Peaks returns how far each sample is above limit, stopping at the first negative sample.
func Peaks(samples []int, limit int) []int {
	peaks := make([]int, 0, len(samples)/2)
	for _, s := range samples {
		if s < 0 {
			break
		}
		if s > limit {
			peaks = append(peaks, s-limit)
		}
	}
	return peaks
}

// Grant adds flag to a plan's flags.
func Grant(flags, flag uint8) uint8 {
	return flags | flag
}

func Has(flags, flag uint8) bool {
	return flags&flag != 0
}

// Meter accumulates the usage of one plan.
type Meter struct {
	used   int
	spikes int
}

// Add records units and counts the call as a spike when it alone is above the spike threshold.
func (m *Meter) Add(units int) {
	m.used += units
	if units > spikeUnits {
		m.spikes++
	}
}

// Settle zeroes the meter and returns the ledger entry that offsets what was used.
func (m *Meter) Settle() int {
	offset := -m.used
	m.used = 0
	return offset
}
