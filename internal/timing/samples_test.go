package timing

import (
	"sync"
	"testing"
	"time"
)

func TestSamplesIgnoresNegativeDurationsAndRecordsZero(t *testing.T) {
	var samples Samples
	samples.Record(-time.Second)
	samples.RecordExecution(-time.Millisecond, true)
	if got := samples.Snapshot(); got != (Summary{}) {
		t.Fatalf("empty summary = %#v", got)
	}
	if samples.data != nil {
		t.Fatal("an unused collector allocated a window")
	}
	samples.Record(0)
	if got, want := samples.Snapshot(), (Summary{Count: 1, Window: 1}); got != want {
		t.Fatalf("summary = %#v, want %#v", got, want)
	}
}

func TestSamplesWindowAndLifetimeTotals(t *testing.T) {
	var samples Samples
	samples.RecordExecution(time.Millisecond, true)
	count := 1
	for _, want := range []struct {
		count, window, min, p50, p95 int
	}{
		{255, 255, 1, 128, 243},
		{256, 256, 1, 128, 244},
		{257, 256, 2, 129, 245},
		{260, 256, 5, 132, 248},
		{513, 256, 258, 385, 501},
	} {
		for count < want.count {
			count++
			samples.Record(time.Duration(count) * time.Millisecond)
		}
		expected := Summary{
			Count:    uint64(want.count),
			Timeouts: 1,
			Window:   want.window,
			Total:    time.Duration(want.count*(want.count+1)/2) * time.Millisecond,
			P50:      time.Duration(want.p50) * time.Millisecond,
			P95:      time.Duration(want.p95) * time.Millisecond,
			Min:      time.Duration(want.min) * time.Millisecond,
			Max:      time.Duration(want.count) * time.Millisecond,
		}
		if got := samples.Snapshot(); got != expected {
			t.Fatalf("summary = %#v, want %#v", got, expected)
		}
	}
}

func TestSummaryString(t *testing.T) {
	summary := Summary{Count: 260, Timeouts: 1, Window: 256, P50: 132 * time.Millisecond, P95: 248 * time.Millisecond}
	if got, want := summary.String(), "count=260 window=256 p50=132ms p95=248ms"; got != want {
		t.Fatalf("formatted summary = %q, want %q", got, want)
	}
}

func TestSamplesRecordDoesNotAllocateAfterFirstObservation(t *testing.T) {
	var samples Samples
	samples.Record(0)
	allocations := testing.AllocsPerRun(10, func() {
		for range sampleWindow {
			samples.Record(time.Millisecond)
			samples.RecordExecution(time.Millisecond, true)
		}
	})
	if allocations != 0 {
		t.Fatalf("allocations after first observation = %g, want zero", allocations)
	}
}

func TestSamplesConcurrentSnapshots(t *testing.T) {
	const workers = 8
	const observations = 100
	const duration = 3 * time.Millisecond
	var samples Samples
	var wg sync.WaitGroup
	start := make(chan struct{})
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for range observations {
				samples.RecordExecution(duration, true)
				got := samples.Snapshot()
				if got.Count != got.Timeouts || got.Total != time.Duration(got.Count)*duration || got.Window != int(min(got.Count, sampleWindow)) ||
					got.Min != duration || got.Max != duration || got.P50 != duration || got.P95 != duration {
					t.Errorf("inconsistent concurrent summary = %#v", got)
					return
				}
			}
		}()
	}
	close(start)
	wg.Wait()
	if got := samples.Snapshot(); got.Count != workers*observations || got.Window != sampleWindow {
		t.Fatalf("final concurrent summary = %#v", got)
	}
}
