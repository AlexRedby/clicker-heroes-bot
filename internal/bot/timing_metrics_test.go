package bot

import (
	"strings"
	"sync"
	"testing"
	"time"
)

func TestOCRTimeoutRateIncludesOlderExecutions(t *testing.T) {
	var samples timingSamples
	if got := samples.timeoutRate(); got != "ocr-timeouts=0/0" {
		t.Fatal(got)
	}
	samples.record(time.Millisecond, false)
	samples.record(time.Second, true)
	for range timingSampleWindow {
		samples.Record(time.Millisecond)
	}
	if got := samples.timeoutRate(); got != "ocr-timeouts=1/258 (0.39%)" {
		t.Fatal(got)
	}
}

func TestCachedFishResponseUsesOriginalFrameOnce(t *testing.T) {
	now := time.Now()
	m := responseMetrics{fishSource: now.Add(-time.Second)}
	m.fishCompleted(now)
	m.fishCompleted(now.Add(time.Second))
	if got := m.fish.Snapshot(); got.Count != 1 || got.P50 != time.Second {
		t.Fatal(got)
	}
}

func TestTimingCollectorIsolatedByContext(t *testing.T) {
	var waitA, execA, waitB, execB timingSamples
	ctxA := withTimingCollector(withTestTesseract(t.Context(), "a"), &waitA, &execA)
	ctxB := withTimingCollector(withTestTesseract(t.Context(), "b"), &waitB, &execB)
	a, b := ocrFor(ctxA), ocrFor(ctxB)
	a.RecordWait(time.Millisecond)
	a.RecordExecution(2*time.Millisecond, true)
	b.RecordWait(3 * time.Millisecond)
	b.RecordExecution(4*time.Millisecond, false)
	if a.Executable != "a" || b.Executable != "b" || waitA.Snapshot().P50 != time.Millisecond || waitB.Snapshot().P50 != 3*time.Millisecond ||
		execA.timeoutRate() != "ocr-timeouts=1/1 (100.00%)" || execB.timeoutRate() != "ocr-timeouts=0/1 (0.00%)" {
		t.Fatal("OCR configuration or measurements crossed contexts")
	}
	if base := ocrFor(t.Context()); base.RecordWait != nil || base.RecordExecution != nil || base.Executable != "" {
		t.Fatal("child settings affected the parent")
	}
}

func TestTimingSamplesNearestRankAndRollover(t *testing.T) {
	var samples timingSamples
	for i := 1; i <= timingSampleWindow+4; i++ {
		samples.Record(time.Duration(i) * time.Millisecond)
	}
	got := samples.Snapshot()
	if got.Count != timingSampleWindow+4 || got.Window != timingSampleWindow || got.P50 != 132*time.Millisecond || got.P95 != 248*time.Millisecond || got.Min != 5*time.Millisecond || got.Max != 260*time.Millisecond {
		t.Fatalf("unexpected summary: %+v", got)
	}
	if got.String() != "count=260 window=256 p50=132ms p95=248ms" {
		t.Fatalf("unexpected string: %q", got.String())
	}
}

func TestTimingSamplesEmptyNegativeAndConcurrent(t *testing.T) {
	var samples timingSamples
	samples.Record(-time.Second)
	if got := samples.Snapshot(); got != (timingSummary{}) {
		t.Fatalf("negative duration was recorded: %+v", got)
	}
	var counters waitReasonCounters
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				samples.Record(time.Duration(j) * time.Millisecond)
				counters.Record(waitPaused)
				_ = samples.Snapshot()
				_ = counters.String()
			}
		}()
	}
	wg.Wait()
	if got := samples.Snapshot(); got.Count != 800 || got.Window != 256 {
		t.Fatalf("unexpected concurrent summary: %+v", got)
	}
	text := counters.String()
	if !strings.HasPrefix(text, "paused=800 input-busy=0 settling=0") {
		t.Fatalf("unstable or incorrect counter string: %q", text)
	}
}
