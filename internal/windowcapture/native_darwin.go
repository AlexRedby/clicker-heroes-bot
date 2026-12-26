//go:build darwin && cgo

package windowcapture

/*
#cgo CFLAGS: -x objective-c -fobjc-arc -fblocks
#cgo LDFLAGS: -framework ScreenCaptureKit -framework Foundation -framework CoreVideo -framework CoreMedia -framework CoreGraphics
#include "native_darwin.h"
*/
import "C"

import (
	"context"
	"errors"
	"fmt"
	"image"
	"math"
	"time"
	"unsafe"
)

const (
	firstFrameTimeout = 3 * time.Second
	idleRefreshDelay  = 150 * time.Millisecond
	maxDisplayLead    = 50 * time.Millisecond
	maxFrameBytes     = 128 << 20
)

func NativeAvailable() error {
	if !C.ch_supported() {
		return errors.New("in-process capture requires macOS 14+")
	}
	return nil
}

// The native side keeps just the latest surface. The Go caller owns every
// returned image and is the sole owner of the stream handle.
type macStream struct {
	handle   unsafe.Pointer
	size     image.Point
	sequence uint64
	source   float64
	barrier  float64
}

// OpenWindow selects a window by process, ID and bounds in desktop points.
// Size is the window's backing size in pixels.
func OpenWindow(ctx context.Context, pid uint32, windowID int64, bounds image.Rectangle, size image.Point) (Stream, error) {
	if pid == 0 || pid > math.MaxInt32 || windowID <= 0 || windowID > math.MaxUint32 {
		return nil, errors.New("invalid ScreenCaptureKit window ID or process")
	}
	return open(ctx, int32(pid), uint32(windowID), bounds, size)
}

// OpenDisplay selects a display by ID and bounds in desktop points.
// Size is the display mode's backing size in pixels.
func OpenDisplay(ctx context.Context, displayID int, bounds image.Rectangle, size image.Point) (Stream, error) {
	if displayID <= 0 || displayID > math.MaxUint32 {
		return nil, errors.New("invalid ScreenCaptureKit display ID")
	}
	return open(ctx, 0, uint32(displayID), bounds, size)
}

func open(ctx context.Context, pid int32, id uint32, bounds image.Rectangle, size image.Point) (Stream, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if bounds.Empty() || bounds.Min.X < math.MinInt32 || bounds.Min.Y < math.MinInt32 ||
		bounds.Max.X > math.MaxInt32 || bounds.Max.Y > math.MaxInt32 ||
		bounds.Dx() > math.MaxInt32 || bounds.Dy() > math.MaxInt32 ||
		size.X <= 0 || size.Y <= 0 || size.X > maxFrameBytes/4/size.Y {
		return nil, errors.New("invalid ScreenCaptureKit bounds or backing size")
	}
	if err := NativeAvailable(); err != nil {
		return nil, err
	}
	handle := C.ch_open(C.int32_t(pid), C.uint32_t(id), C.int(bounds.Min.X), C.int(bounds.Min.Y),
		C.int(bounds.Dx()), C.int(bounds.Dy()), C.int(size.X), C.int(size.Y))
	if err := context.Cause(ctx); err != nil {
		if handle != nil {
			C.ch_close(handle)
		}
		return nil, err
	}
	if handle == nil {
		return nil, errors.New("could not initialize ScreenCaptureKit")
	}
	return &macStream{handle: handle, size: size}, nil
}

func (s *macStream) Close() {
	if s != nil && s.handle != nil {
		C.ch_close(s.handle)
		s.handle = nil
	}
}

func (s *macStream) Capture(ctx context.Context, afterInput bool) (_ Frame, err error) {
	if s.handle == nil {
		return Frame{}, errors.New("native stream closed")
	}
	defer func() {
		if err != nil && !errors.Is(err, ErrNoFreshFrame) {
			s.Close()
		}
	}()

	timeout, cause := maxFrameAge, ErrNoFreshFrame
	if s.sequence == 0 {
		timeout, cause = firstFrameTimeout, errors.New("ScreenCaptureKit timed out waiting for the first frame")
	}
	wait, cancel := context.WithTimeoutCause(ctx, timeout, cause)
	defer cancel()
	if err := context.Cause(wait); err != nil {
		return Frame{}, err
	}

	start := float64(C.ch_now())
	if afterInput {
		s.barrier = start
	}
	refreshAt := time.Now().Add(idleRefreshDelay)
	if s.source > 0 && !frameAgeOK(start, s.source) {
		refreshAt = time.Now()
	}
	polls := time.NewTicker(5 * time.Millisecond)
	defer polls.Stop()
	refreshed := false
	for {
		if err := context.Cause(wait); err != nil {
			return Frame{}, err
		}
		img, captureErr := s.poll(wait)
		if captureErr == nil {
			observed := time.Now()
			var taken time.Time
			taken, captureErr = frameTimeAfterCopy(wait, observed, float64(C.ch_now()), s.source)
			if captureErr == nil {
				return Frame{Image: img, Taken: taken}, nil
			}
		}
		if !errors.Is(captureErr, ErrNoFreshFrame) {
			return Frame{}, captureErr
		}
		// Prefer the regular stream. For idle content ask ScreenCaptureKit
		// for a fresh snapshot of the same target.
		if !refreshed && !time.Now().Before(refreshAt) && context.Cause(wait) == nil {
			refreshed = bool(C.ch_refresh(s.handle))
		}
		select {
		case <-wait.Done():
		case <-polls.C:
		}
	}
}

func (s *macStream) poll(ctx context.Context) (*image.RGBA, error) {
	var raw C.CHSample
	var message [256]C.char
	status := C.ch_poll(s.handle, &raw, &message[0], C.int(len(message)))
	if status == 1 {
		defer C.ch_release(raw)
	}
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	switch status {
	case -1:
		return nil, fmt.Errorf("ScreenCaptureKit: %s", C.GoString(&message[0]))
	case 0:
		return nil, ErrNoFreshFrame
	}

	if err := s.accept(uint64(raw.sequence), float64(raw.source), float64(raw.arrived), float64(C.ch_now())); err != nil {
		return nil, err
	}

	img := image.NewRGBA(image.Rectangle{Max: s.size})
	if !C.ch_copy(raw, (*C.uchar)(&img.Pix[0]), C.int(s.size.X), C.int(s.size.Y)) {
		return nil, errors.New("failed to copy ScreenCaptureKit pixels")
	}
	return img, nil
}

func (s *macStream) accept(sequence uint64, source, arrived, now float64) error {
	sameSequence, sameSource := sequence == s.sequence, source == s.source
	if sequence == 0 || sequence < s.sequence || !(source > 0 && source-arrived <= maxDisplayLead.Seconds()) ||
		!(arrived > 0 && arrived <= now) ||
		source < s.source || sameSequence != sameSource {
		return fmt.Errorf("invalid ScreenCaptureKit time or sequence (sequence %d, previous %d, source-now %+.3f ms, source-previous %+.3f ms, arrival-now %+.3f ms)",
			sequence, s.sequence, 1000*(source-now), 1000*(source-s.source), 1000*(arrived-now))
	}
	// WindowServer can deliver the surface shortly before its display time.
	// Leave its sequence pending until the host clock reaches that time.
	if source > now {
		return ErrNoFreshFrame
	}
	fresh := freshPixels(sequence, s.sequence, source, s.source, arrived, s.barrier, now)
	s.sequence, s.source = sequence, source
	if !fresh {
		return ErrNoFreshFrame
	}
	return nil
}
