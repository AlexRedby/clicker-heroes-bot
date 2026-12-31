// Package timing collects lifetime totals and recent latency percentiles.
package timing

import (
	"fmt"
	"slices"
	"sync"
	"time"
)

const sampleWindow = 256

// Samples records durations and timeouts. Its zero value is ready to use.
// A Samples must not be copied after first use.
type Samples struct {
	mu       sync.Mutex
	data     *[sampleWindow]time.Duration
	count    uint64
	timeouts uint64
	total    time.Duration
}

// Record adds a duration without a timeout. It ignores negative durations.
func (s *Samples) Record(d time.Duration) {
	s.RecordExecution(d, false)
}

// RecordExecution adds a duration and its timeout status. It ignores negative durations.
func (s *Samples) RecordExecution(d time.Duration, timedOut bool) {
	if d < 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.data == nil {
		s.data = new([sampleWindow]time.Duration)
	}
	s.data[s.count%sampleWindow] = d
	s.count++
	s.total += d
	if timedOut {
		s.timeouts++
	}
}

// Summary contains lifetime totals and statistics for the most recent observations.
type Summary struct {
	Count    uint64
	Timeouts uint64
	Window   int
	Total    time.Duration
	P50      time.Duration
	P95      time.Duration
	Min      time.Duration
	Max      time.Duration
}

// Snapshot summarizes all observations and ranks durations in the latest 256.
func (s *Samples) Snapshot() Summary {
	var data [sampleWindow]time.Duration
	s.mu.Lock()
	summary := Summary{
		Count:    s.count,
		Timeouts: s.timeouts,
		Window:   int(min(s.count, sampleWindow)),
		Total:    s.total,
	}
	if summary.Window == 0 {
		s.mu.Unlock()
		return summary
	}
	values := data[:summary.Window]
	copy(values, s.data[:])
	s.mu.Unlock()

	slices.Sort(values)
	summary.P50 = values[nearestRank(50, len(values))-1]
	summary.P95 = values[nearestRank(95, len(values))-1]
	summary.Min = values[0]
	summary.Max = values[len(values)-1]
	return summary
}

func nearestRank(percent, size int) int {
	return (percent*size + 99) / 100
}

func (s Summary) String() string {
	return fmt.Sprintf("count=%d window=%d p50=%s p95=%s", s.Count, s.Window, s.P50, s.P95)
}
