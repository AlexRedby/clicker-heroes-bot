package windowcapture

import (
	"context"
	"errors"
	"math"
	"testing"
	"time"
)

func TestFreshPixels(t *testing.T) {
	const previous, barrier, now = 9.5, 9.75, 10.0
	for _, tc := range []struct {
		name     string
		sequence uint64
		source   float64
		arrived  float64
		fresh    bool
	}{
		{"new sample", 2, 9.875, 9.875, true},
		{"same sequence", 1, 9.875, 9.875, false},
		{"same source time", 2, previous, 9.875, false},
		{"source at input barrier", 2, barrier, 9.875, false},
		{"source before input barrier", 2, 9.625, 9.875, false},
		{"arrival at input barrier", 2, 9.875, barrier, false},
		{"arrival before input barrier", 2, 9.875, 9.625, false},
		{"future source time", 2, 10.125, 9.875, false},
		{"invalid source time", 2, math.NaN(), 9.875, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := freshPixels(tc.sequence, 1, tc.source, previous, tc.arrived, barrier, now); got != tc.fresh {
				t.Fatalf("freshness = %v, want %v", got, tc.fresh)
			}
		})
	}
	if !freshPixels(2, 1, 9.75, previous, now, previous, now) || freshPixels(2, 1, 9.625, previous, now, previous, now) {
		t.Fatal("freshness must include the upper age limit only")
	}
}

func TestFrameTimeAfterCopy(t *testing.T) {
	captureTime := time.Now()
	const source, now = 9.875, 10.0
	got, err := frameTimeAfterCopy(t.Context(), captureTime, now, source)
	if err != nil || !got.Equal(captureTime.Add(-125*time.Millisecond)) {
		t.Fatalf("returned an invalid source timestamp: %v, %v", got, err)
	}

	got, err = frameTimeAfterCopy(t.Context(), captureTime, now+maxFrameAge.Seconds(), source)
	if !errors.Is(err, ErrNoFreshFrame) || !got.IsZero() {
		t.Fatalf("accepted pixels that expired during copy: %v, %v", got, err)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	got, err = frameTimeAfterCopy(ctx, captureTime, now, source)
	if !errors.Is(err, context.Canceled) || !got.IsZero() {
		t.Fatalf("accepted canceled copy: %v, %v", got, err)
	}

	timeout := errors.New("first frame timed out")
	ctx, cancel = context.WithTimeoutCause(t.Context(), 0, timeout)
	defer cancel()
	got, err = frameTimeAfterCopy(ctx, captureTime, now, source)
	if !errors.Is(err, timeout) || !got.IsZero() {
		t.Fatalf("accepted copy after first-frame deadline: %v, %v", got, err)
	}
}
