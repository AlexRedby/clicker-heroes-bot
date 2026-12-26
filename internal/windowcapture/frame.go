// Package windowcapture provides single-owner streams of native screen pixels.
package windowcapture

import (
	"context"
	"errors"
	"image"
	"time"
)

// ErrNoFreshFrame leaves the stream usable while waiting for new pixels.
var ErrNoFreshFrame = errors.New("waiting for fresh game pixels")

const maxFrameAge = 250 * time.Millisecond

// Frame owns its packed, zero-origin pixels. Taken is the source timestamp.
type Frame struct {
	Image *image.RGBA
	Taken time.Time
}

// Stream produces owned frames. After input, Capture requires a frame newer
// than the start of the call. The caller serializes Capture and Close.
type Stream interface {
	Capture(ctx context.Context, afterInput bool) (Frame, error)
	Close()
}

// Native host time is independent of callback and copy latency.
func freshPixels(sequence, previous uint64, source, previousSource, arrived, barrier, now float64) bool {
	return sequence > previous && source > previousSource && source > barrier && arrived > barrier &&
		frameAgeOK(now, source)
}

func frameAgeOK(now, source float64) bool {
	return source > 0 && source <= now && now-source <= maxFrameAge.Seconds()
}

// Check again after copying, since either deadline may have expired while
// accessing or copying the surface.
func frameTimeAfterCopy(ctx context.Context, observed time.Time, now, source float64) (time.Time, error) {
	if err := context.Cause(ctx); err != nil {
		return time.Time{}, err
	}
	if !frameAgeOK(now, source) {
		return time.Time{}, ErrNoFreshFrame
	}
	return observed.Add(-time.Duration((now - source) * float64(time.Second))), nil
}
