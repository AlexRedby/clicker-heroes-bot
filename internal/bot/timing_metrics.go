package bot

import (
	"context"
	"fmt"
	"image"
	"strings"
	"sync"
	"time"

	"clicker-heroes-bot/internal/ocr"
	"clicker-heroes-bot/internal/timing"
)

type responseMetrics struct {
	fishSource time.Time
	fish, hero timing.Samples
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

func withTimingCollector(ctx context.Context, wait, execution *timing.Samples) context.Context {
	engine := ocrFor(ctx)
	engine.RecordWait = wait.Record
	engine.RecordExecution = execution.RecordExecution
	return withOCR(ctx, engine)
}

func ocrTimeoutRate(s timing.Summary) string {
	if s.Count == 0 {
		return "ocr-timeouts=0/0"
	}
	return fmt.Sprintf("ocr-timeouts=%d/%d (%.2f%%)", s.Timeouts, s.Count, 100*float64(s.Timeouts)/float64(s.Count))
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

// A worker can finish while the coordinator is dispatching input. Measure
// both queues independently of the work itself, including discarded reads.
type analyzerTimings struct {
	queue, work, delivery timing.Samples
}

// Optional diagnostics. Only the coordinator writes frame and polling data.
// Workers finish their own measurements before returning results.
type pipelineMetrics struct {
	response                               responseMetrics
	analyzers                              [analysisCount]analyzerTimings
	fishWithoutSIFT                        timing.Samples
	dropped                                uint64
	resolution                             image.Point
	resizes                                uint64
	captureSamples, contextTime, sourceAge timing.Samples
	streamIdle, captureErrors, unavailable timing.Samples
	actionQueueTime, inputTime             timing.Samples
	ocrWaitTime, ocrExecutionTime          timing.Samples
	waitReasons                            waitReasonCounters
}

func (m *pipelineMetrics) drop() {
	if m != nil {
		m.dropped++
	}
}

func (m *pipelineMetrics) wait(reason actionWaitReason) {
	if m != nil {
		m.waitReasons.Record(reason)
	}
}

func (m *pipelineMetrics) recordInput(a *gameAction, start, end time.Time, completed bool) {
	if !a.queuedAt.IsZero() {
		m.actionQueueTime.Record(start.Sub(a.queuedAt))
	}
	if !completed {
		return
	}
	m.inputTime.Record(end.Sub(start))
	switch {
	case a.kind == collectFish && !a.bauble:
		m.response.fishCompleted(end)
	case a.kind == buyHero && !a.frame.at.IsZero():
		m.response.hero.Record(end.Sub(a.frame.at))
	}
}

func (m *pipelineMetrics) recordCapture(elapsed time.Duration, shot *viewportImage) {
	if m == nil {
		return
	}
	if shot != nil && shot.contextChecked {
		// Native discovery and recognition are already part of this call.
		m.contextTime.Record(shot.recognitionTime)
		elapsed = max(0, elapsed-shot.recognitionTime)
	}
	if shot != nil && shot.reason != "" {
		// A placeholder clears stale controls but contains no game pixels.
		m.unavailable.Record(elapsed)
		return
	}
	m.captureSamples.Record(elapsed)
}

func (m *pipelineMetrics) observeSize(size image.Point) {
	if size.X <= 0 || size.Y <= 0 || size == m.resolution {
		return
	}
	if m.resolution != (image.Point{}) {
		m.resizes++
	}
	m.resolution = size
}

func (p *gamePipeline) statsSummary(ctx context.Context) string {
	timeout := ocrFor(ctx).Timeout
	if timeout == 0 {
		timeout = ocr.DefaultTimeout
	}
	report := fmt.Sprintf("%s windowed=%t fish-interval=%s ocr-timeout=%s", p.metrics, p.options.windowed, p.options.fishInterval, timeout)
	if rate := p.returnRate.summary(); rate != "" {
		report += " " + rate
	}
	return report
}

func (m *pipelineMetrics) String() string {
	if m == nil {
		return ""
	}
	capture, input, queue := m.captureSamples.Snapshot(), m.inputTime.Snapshot(), m.actionQueueTime.Snapshot()
	exec := m.ocrExecutionTime.Snapshot()
	parts := []string{
		fmt.Sprintf("captures=%d capture=%s actions=%d input=%s queue=%s stale=%d", capture.Count, capture.Total, input.Count, input.Total, queue.Total, m.dropped),
		fmt.Sprintf("timings=capture=%s context=%s action-queue=%s ocr-wait=%s ocr-exec=%s wait-polls={%s}", capture, m.contextTime.Snapshot(), queue, m.ocrWaitTime.Snapshot(), exec, m.waitReasons.String()),
		fmt.Sprintf("input-time={%s}", input),
	}
	if age, idle := m.sourceAge.Snapshot(), m.streamIdle.Snapshot(); age.Count > 0 || idle.Count > 0 {
		parts = append(parts, fmt.Sprintf("source-age={%s} stream-idle={%s}", age, idle))
	}
	if failed := m.captureErrors.Snapshot(); failed.Count > 0 {
		parts = append(parts, fmt.Sprintf("capture-error={%s}", failed))
	}
	if unavailable := m.unavailable.Snapshot(); unavailable.Count > 0 {
		parts = append(parts, fmt.Sprintf("viewport-unavailable={%s}", unavailable))
	}
	parts = append(parts, ocrTimeoutRate(exec), m.response.String())
	var totals []string
	for i, name := range pipelineAnalyzerNames {
		a := &m.analyzers[i]
		work, queued := a.work.Snapshot(), a.queue.Snapshot()
		if work.Count > 0 || queued.Count > 0 {
			parts = append(parts, fmt.Sprintf("%s-time=%s analyzer-queue=%s result-wait=%s", name, work, queued, a.delivery.Snapshot()))
		}
		if i == int(fishAnalysis) && work.Count > 0 {
			fast := m.fishWithoutSIFT.Snapshot()
			parts = append(parts, fmt.Sprintf("fish-without-sift={%s total=%s}", fast, fast.Total))
		}
		totals = append(totals, fmt.Sprintf("%s=%d/%s", name, work.Count, work.Total))
	}
	parts = append(parts, totals...)
	if m.resolution != (image.Point{}) {
		parts = append(parts, fmt.Sprintf("resolution=%dx%d resizes=%d", m.resolution.X, m.resolution.Y, m.resizes))
	}
	return strings.Join(parts, " ")
}

func (p *gamePipeline) waitReason(now time.Time) actionWaitReason {
	if now.Before(p.settleUntil) {
		return waitSettling
	}
	if p.awaitingFrame {
		return waitAwaitingConfirmation
	}
	if !p.frame.context.known {
		return waitUnknownContext
	}
	if p.frame.context.covered() || p.frame.context.overlayOpen() {
		return waitCoveringModal
	}
	if p.hero.pending != nil || p.clickers.pending != nil || p.skill.pending != nil || p.mercenary.pending != nil || p.ascension.active || p.ancient.pending != nil || p.progression.pending != nil {
		return waitAwaitingConfirmation
	}
	return waitNoDueAction
}

var pipelineAnalyzerNames = [...]string{"fish", "skills", "progression", "heroes", "mercenaries", "ascension", "ancients", "export", "outsiders", "clickers", "relics", "transcension", "gild-transfer", "timelapse", "quick-offer"}
