//go:build darwin && cgo

package windowcapture

import (
	"context"
	"errors"
	"image"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestNativeFrameCallback(t *testing.T) {
	if err := NativeAvailable(); err != nil {
		t.Skip(err)
	}
	// Go tests cannot import C directly. Compile a standalone fixture that
	// feeds CVPixelBuffers into the production delegate without capturing.
	bin := filepath.Join(t.TempDir(), "frames")
	compile := exec.CommandContext(t.Context(), "xcrun", "clang", "-fobjc-arc", "-fblocks", "-O2",
		"-framework", "ScreenCaptureKit", "-framework", "Foundation", "-framework", "CoreMedia",
		"-framework", "CoreGraphics", "-framework", "CoreVideo", "testdata/native_frames.m", "-o", bin)
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("compile frame test: %v\n%s", err, out)
	}
	if out, err := exec.CommandContext(t.Context(), bin).CombinedOutput(); err != nil {
		t.Fatalf("native frame test: %v\n%s", err, out)
	}
}

func TestNativeRejectsInvalidTargetBeforeDiscovery(t *testing.T) {
	rect := image.Rect(-800, -50, 0, 550)
	for _, tc := range []struct {
		pid    uint32
		window int64
		bounds image.Rectangle
		size   image.Point
	}{
		{0, 33, rect, rect.Size()},
		{1 << 31, 33, rect, rect.Size()},
		{42, 0, rect, rect.Size()},
		{42, 1 << 32, rect, rect.Size()},
		{42, 33, image.Rectangle{}, rect.Size()},
		{42, 33, image.Rect(-1<<31, 0, 1, 600), rect.Size()},
		{42, 33, rect, image.Pt(640, 0)},
		{42, 33, rect, image.Pt(maxFrameBytes/4, 2)},
	} {
		if s, err := OpenWindow(t.Context(), tc.pid, tc.window, tc.bounds, tc.size); err == nil || s != nil {
			t.Fatalf("invalid target accepted %+v", tc)
		}
	}
	for _, tc := range []struct {
		id     int
		bounds image.Rectangle
		size   image.Point
	}{
		{0, rect, rect.Size()},
		{-1, rect, rect.Size()},
		{1 << 32, rect, rect.Size()},
		{33, image.Rectangle{}, rect.Size()},
		{33, rect, image.Pt(0, 800)},
		{33, rect, image.Pt(2, maxFrameBytes/4)},
	} {
		if s, err := OpenDisplay(t.Context(), tc.id, tc.bounds, tc.size); err == nil || s != nil {
			t.Fatalf("invalid display accepted %+v", tc)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := OpenWindow(ctx, 42, 33, rect, rect.Size()); !errors.Is(err, context.Canceled) {
		t.Fatalf("started window discovery after cancellation: %v", err)
	}
	if _, err := OpenDisplay(ctx, 33, rect, rect.Size()); !errors.Is(err, context.Canceled) {
		t.Fatalf("started display discovery after cancellation: %v", err)
	}
	s := &macStream{}
	s.Close()
	s.Close()
	if _, err := s.Capture(t.Context(), false); err == nil {
		t.Fatal("read from a closed stream")
	}
}

func TestNativeWaitsForDisplayTime(t *testing.T) {
	s := &macStream{sequence: 1, source: 9.9, barrier: 10}
	const arrived, source = 10.001, 10.002
	if err := s.accept(2, source, arrived, arrived); !errors.Is(err, ErrNoFreshFrame) || s.sequence != 1 {
		t.Fatalf("premature frame consumed or stream failed: sequence %d, %v", s.sequence, err)
	}
	if err := s.accept(2, source, arrived, source); err != nil || s.sequence != 2 {
		t.Fatalf("valid frame rejected at display time: sequence %d, %v", s.sequence, err)
	}
	if err := s.accept(2, source, arrived, source); !errors.Is(err, ErrNoFreshFrame) {
		t.Fatalf("accepted frame twice: %v", err)
	}
	if err := s.accept(3, 10.9, 10.3, 10.9); err == nil || errors.Is(err, ErrNoFreshFrame) {
		t.Fatalf("accepted implausible display time: %v", err)
	}
}

func TestNativeRejectsFrameArrivingBeforeInputBarrier(t *testing.T) {
	s := &macStream{sequence: 1, source: 9.9, barrier: 10}
	if err := s.accept(2, 10.001, 9.999, 10.003); !errors.Is(err, ErrNoFreshFrame) {
		t.Fatalf("accepted a pre-barrier frame with a post-barrier display time: %v", err)
	}
	if err := s.accept(3, 10.003, 10.002, 10.004); err != nil {
		t.Fatalf("rejected a post-barrier frame: %v", err)
	}
}
