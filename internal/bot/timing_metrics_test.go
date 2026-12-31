package bot

import (
	"strings"
	"sync"
	"testing"
	"time"

	"clicker-heroes-bot/internal/timing"
)

func TestOCRTimeoutRateIncludesOlderExecutions(t *testing.T) {
	var samples timing.Samples
	if got := ocrTimeoutRate(samples.Snapshot()); got != "ocr-timeouts=0/0" {
		t.Fatal(got)
	}
	samples.RecordExecution(time.Millisecond, false)
	samples.RecordExecution(time.Second, true)
	for range 256 {
		samples.Record(time.Millisecond)
	}
	if got := ocrTimeoutRate(samples.Snapshot()); got != "ocr-timeouts=1/258 (0.39%)" {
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
	var waitA, execA, waitB, execB timing.Samples
	ctxA := withTimingCollector(withTestTesseract(t.Context(), "a"), &waitA, &execA)
	ctxB := withTimingCollector(withTestTesseract(t.Context(), "b"), &waitB, &execB)
	a, b := ocrFor(ctxA), ocrFor(ctxB)
	a.RecordWait(time.Millisecond)
	a.RecordExecution(2*time.Millisecond, true)
	b.RecordWait(3 * time.Millisecond)
	b.RecordExecution(4*time.Millisecond, false)
	if a.Executable != "a" || b.Executable != "b" || waitA.Snapshot().P50 != time.Millisecond || waitB.Snapshot().P50 != 3*time.Millisecond ||
		ocrTimeoutRate(execA.Snapshot()) != "ocr-timeouts=1/1 (100.00%)" || ocrTimeoutRate(execB.Snapshot()) != "ocr-timeouts=0/1 (0.00%)" {
		t.Fatal("OCR configuration or measurements crossed contexts")
	}
	if base := ocrFor(t.Context()); base.RecordWait != nil || base.RecordExecution != nil || base.Executable != "" {
		t.Fatal("child settings affected the parent")
	}
}

func TestWaitReasonsConcurrent(t *testing.T) {
	var counters waitReasonCounters
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 100; j++ {
				counters.Record(waitPaused)
				_ = counters.String()
			}
		}()
	}
	wg.Wait()
	text := counters.String()
	if !strings.HasPrefix(text, "paused=800 input-busy=0 settling=0") {
		t.Fatalf("unstable or incorrect counter string: %q", text)
	}
}
