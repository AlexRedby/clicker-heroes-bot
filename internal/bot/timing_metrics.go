package bot

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// Only the OCR execution budget sets this cause. A parent deadline may stop
// the whole run while Tesseract is waiting or executing.
var errOCRBudget = errors.New("OCR execution budget exceeded")

type responseMetrics struct {
	fishSource time.Time
	fish, hero timingSamples
}

// A cached fish may be dispatched against a newer frame after a dialog closes.
func (m *responseMetrics) fishCompleted(now time.Time) {
	if !m.fishSource.IsZero() {
		m.fish.Record(now.Sub(m.fishSource))
		m.fishSource = time.Time{}
	}
}

func (m *responseMetrics) String() string {
	return fmt.Sprintf("fish-frame-to-input={%s} hero-buy-frame-to-input={%s}", m.fish.Snapshot(), m.hero.Snapshot())
}

type timingCollectorKey struct{}

func withTimingCollector(ctx context.Context, wait, execution *timingSamples) context.Context {
	return context.WithValue(ctx, timingCollectorKey{}, [2]*timingSamples{wait, execution})
}

func timingCollector(ctx context.Context) (*timingSamples, *timingSamples) {
	v, _ := ctx.Value(timingCollectorKey{}).([2]*timingSamples)
	return v[0], v[1]
}

const timingSampleWindow = 256

// timingSamples keeps total observations while quantiles use only the latest 256 samples.
type timingSamples struct {
	mu       sync.Mutex
	data     [timingSampleWindow]time.Duration
	start    int
	size     int
	total    uint64
	timeouts uint64
}

func (s *timingSamples) Record(d time.Duration) {
	s.record(d, false)
}

func (s *timingSamples) recordOCR(ctx context.Context, d time.Duration, err error) {
	s.record(d, err != nil && context.Cause(ctx) == errOCRBudget)
}

func (s *timingSamples) record(d time.Duration, timedOut bool) {
	if d < 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.size < timingSampleWindow {
		s.data[(s.start+s.size)%timingSampleWindow] = d
		s.size++
	} else {
		s.data[s.start] = d
		s.start = (s.start + 1) % timingSampleWindow
	}
	s.total++
	if timedOut {
		s.timeouts++
	}
}

func (s *timingSamples) timeoutRate() string {
	s.mu.Lock()
	timeouts, total := s.timeouts, s.total
	s.mu.Unlock()
	if total == 0 {
		return "ocr-timeouts=0/0"
	}
	return fmt.Sprintf("ocr-timeouts=%d/%d (%.2f%%)", timeouts, total, 100*float64(timeouts)/float64(total))
}

type timingSummary struct {
	Count  uint64
	Window int
	P50    time.Duration
	P95    time.Duration
	Min    time.Duration
	Max    time.Duration
}

func (s *timingSamples) Snapshot() timingSummary {
	s.mu.Lock()
	values := make([]time.Duration, s.size)
	for i := range values {
		values[i] = s.data[(s.start+i)%timingSampleWindow]
	}
	total := s.total
	s.mu.Unlock()

	if len(values) == 0 {
		return timingSummary{Count: total}
	}
	sort.Slice(values, func(i, j int) bool { return values[i] < values[j] })
	nearestRank := func(percent int) time.Duration {
		rank := (percent*len(values) + 99) / 100
		return values[rank-1]
	}
	return timingSummary{
		Count:  total,
		Window: len(values),
		P50:    nearestRank(50),
		P95:    nearestRank(95),
		Min:    values[0],
		Max:    values[len(values)-1],
	}
}

func (s timingSummary) String() string {
	return fmt.Sprintf("count=%d window=%d p50=%s p95=%s", s.Count, s.Window, s.P50, s.P95)
}

type actionWaitReason uint8

const (
	waitPaused actionWaitReason = iota
	waitInputBusy
	waitSettling
	waitUnknownContext
	waitCoveringModal
	waitAwaitingConfirmation
	waitNoDueAction
	waitReasonCount
)

var waitReasonNames = [...]string{
	"paused",
	"input-busy",
	"settling",
	"unknown-context",
	"covering-modal",
	"awaiting-confirmation",
	"no-due-action",
}

// waitReasonCounters counts timer poll observations; it does not imply duration or causality.
type waitReasonCounters struct {
	mu     sync.Mutex
	counts [waitReasonCount]uint64
}

func (c *waitReasonCounters) Record(reason actionWaitReason) {
	if reason >= waitReasonCount {
		return
	}
	c.mu.Lock()
	c.counts[reason]++
	c.mu.Unlock()
}

func (c *waitReasonCounters) String() string {
	c.mu.Lock()
	counts := c.counts
	c.mu.Unlock()
	parts := make([]string, len(waitReasonNames))
	for i, name := range waitReasonNames {
		parts[i] = fmt.Sprintf("%s=%d", name, counts[i])
	}
	return strings.Join(parts, " ")
}
