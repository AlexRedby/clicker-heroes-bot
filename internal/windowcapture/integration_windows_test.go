//go:build windows && (amd64 || arm64)

package windowcapture

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestWindowsGraphicsCapture(t *testing.T) {
	if os.Getenv("CH_WGC_TEST") != "1" {
		t.Skip("set CH_WGC_TEST=1 on an interactive Windows desktop")
	}
	major, _, build := windows.RtlGetNtVersionNumbers()
	// Windows 10 version 2004 added control over cursor capture.
	if major < 10 || major == 10 && build < 19041 {
		t.Skipf("Windows build %d predates WGC cursor capture control", build)
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	pid := windows.GetCurrentProcessId()
	requireWGCDesktop(t, pid)
	restore, err := wgcTestPMv2()
	if err != nil {
		t.Fatal(err)
	}
	defer restore()
	if err := NativeAvailable(); errors.Is(err, errCaptureUnsupported) {
		t.Skip(err)
	} else if err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	fixture, window := startWGCTestFixture(t, ctx)
	open := func(window wgcTestWindow) Stream {
		t.Helper()
		stream, err := OpenWindow(ctx, pid, int64(window.hwnd), window.bounds, window.bounds.Size())
		if err != nil {
			t.Fatalf("open WGC for client %v: %v", window.bounds, err)
		}
		return stream
	}

	stream := open(window)
	defer stream.Close()
	first := awaitWGCTestFrame(t, ctx, stream, window.bounds.Size(), 0, false)
	saved := bytes.Clone(first.Image.Pix)

	// Stop painting longer than the frame-age budget. Even a completely
	// static window must eventually supply a newly dated compositor sample.
	fixture.frozen.Store(true)
	time.Sleep(maxFrameAge + 100*time.Millisecond)
	static := awaitWGCTestFrame(t, ctx, stream, window.bounds.Size(), 0, true)
	fixture.palette.Store(1)
	fixture.frozen.Store(false)
	changed := awaitWGCTestFrame(t, ctx, stream, window.bounds.Size(), 1, true)
	if !changed.Taken.After(static.Taken) || !bytes.Equal(first.Image.Pix, saved) {
		t.Fatal("the updated frame has an old timestamp or overwrote the first frame")
	}

	stream.Close()
	stream.Close()
	if _, err := stream.Capture(ctx, false); err == nil || errors.Is(err, ErrNoFreshFrame) {
		t.Fatalf("capture after closing = %v, want a terminal error", err)
	}
	// Reopening on pause/resume must also work if the source hasn't
	// painted since the last session.
	fixture.frozen.Store(true)
	time.Sleep(maxFrameAge + 100*time.Millisecond)
	// The pipeline's replacement reader can run on a different OS thread.
	// This parent is still pinned, so a subtest exercises that handoff.
	t.Run("replacement", func(t *testing.T) {
		runtime.LockOSThread()
		defer runtime.UnlockOSThread()
		restore, err := wgcTestPMv2()
		if err != nil {
			t.Fatal(err)
		}
		defer restore()
		replacement, err := OpenWindow(ctx, pid, int64(window.hwnd), window.bounds, window.bounds.Size())
		if err != nil {
			t.Fatal(err)
		}
		defer replacement.Close()
		awaitWGCTestFrame(t, ctx, replacement, window.bounds.Size(), 1, false)
	})
	active := open(window)
	defer active.Close()
	awaitWGCTestFrame(t, ctx, active, window.bounds.Size(), 1, false)
	fixture.frozen.Store(false)

	resized := fixture.resize(t, ctx)
	if resized.bounds.Size() == window.bounds.Size() {
		t.Fatalf("resizing the fixture left the client size unchanged: %v", resized.bounds)
	}
	if _, err := active.Capture(ctx, false); !errors.Is(err, errTargetChanged) {
		t.Fatalf("capture after resizing = %v, want %v", err, errTargetChanged)
	}
	active.Close()

	reopened := open(resized)
	defer reopened.Close()
	awaitWGCTestFrame(t, ctx, reopened, resized.bounds.Size(), 1, false)
	if !bytes.Equal(first.Image.Pix, saved) {
		t.Fatal("reopening the stream overwrote the first frame")
	}
}

func awaitWGCTestFrame(t *testing.T, ctx context.Context, stream Stream, size image.Point, palette int, afterInput bool) Frame {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var mismatch error
	barrier := time.Now()
	firstPoll := true
	for ctx.Err() == nil {
		frame, err := stream.Capture(ctx, firstPoll && afterInput)
		firstPoll = false
		if errors.Is(err, ErrNoFreshFrame) {
			continue
		}
		if err != nil {
			t.Fatalf("capture fixture: %v (last pixel mismatch: %v)", err, mismatch)
		}
		if frame.Taken.IsZero() || afterInput && !frame.Taken.After(barrier) {
			t.Fatalf("capture accepted frame at %v with barrier %v (afterInput=%t)", frame.Taken, barrier, afterInput)
		}
		want := image.Rectangle{Max: size}
		if frame.Image == nil || frame.Image.Bounds() != want || frame.Image.Stride != size.X*4 || len(frame.Image.Pix) != size.X*size.Y*4 {
			t.Fatalf("capture did not return packed zero-origin pixels for client %v", want)
		}
		mismatch = checkWGCTestPixels(frame.Image, palette)
		if mismatch == nil {
			return frame
		}
	}
	t.Fatalf("fixture pixels did not arrive: %v (last pixel mismatch: %v)", ctx.Err(), mismatch)
	return Frame{}
}

var wgcTestColors = [...]color.RGBA{
	{R: 213, G: 43, B: 21, A: 255},
	{R: 37, G: 193, B: 61, A: 255},
	{R: 15, G: 55, B: 221, A: 255},
	{R: 217, G: 171, B: 67, A: 255},
}

func checkWGCTestPixels(img *image.RGBA, palette int) error {
	w, h := img.Rect.Dx(), img.Rect.Dy()
	for _, sample := range []struct {
		at   image.Point
		tile int
	}{
		{image.Pt(2, h/4), 0}, {image.Pt(w/4, 2), 0},
		{image.Pt(w-3, h/4), 1}, {image.Pt(3*w/4, 2), 1},
		{image.Pt(2, 3*h/4), 2}, {image.Pt(w/4, h-3), 2},
		{image.Pt(w-3, 3*h/4), 3}, {image.Pt(3*w/4, h-3), 3},
		// Adjacent pixels at the seams detect a one-pixel client offset.
		{image.Pt(w/2-1, h/4), 0}, {image.Pt(w/2, h/4), 1},
		{image.Pt(w/4, h/2-1), 0}, {image.Pt(w/4, h/2), 2},
	} {
		got, want := img.RGBAAt(sample.at.X, sample.at.Y), wgcTestColors[(sample.tile+palette)%len(wgcTestColors)]
		if !wgcTestChannelOK(got.R, want.R) || !wgcTestChannelOK(got.G, want.G) || !wgcTestChannelOK(got.B, want.B) || got.A != want.A {
			return fmt.Errorf("pixel %v = %v, want %v", sample.at, got, want)
		}
	}
	return nil
}

func wgcTestChannelOK(got, want uint8) bool {
	delta := int(got) - int(want)
	return delta >= -6 && delta <= 6
}

var (
	wgcTestUser32 = windows.NewLazySystemDLL("user32.dll")
	wgcTestGDI    = windows.NewLazySystemDLL("gdi32.dll")
)

func requireWGCDesktop(t *testing.T, pid uint32) {
	t.Helper()
	var session uint32
	if err := windows.ProcessIdToSessionId(pid, &session); err != nil {
		t.Fatal(err)
	}
	if session == 0 {
		t.Skip("Windows session 0 is non-interactive")
	}

	desktop, _, err := wgcTestUser32.NewProc("GetThreadDesktop").Call(uintptr(windows.GetCurrentThreadId()))
	if desktop == 0 {
		t.Fatalf("GetThreadDesktop: %v", err)
	}
	const uoiIO = 6 // Is this desktop receiving user input?
	var receivesInput int32
	if ok, _, err := wgcTestUser32.NewProc("GetUserObjectInformationW").Call(desktop, uoiIO,
		uintptr(unsafe.Pointer(&receivesInput)), unsafe.Sizeof(receivesInput), 0); ok == 0 {
		t.Fatalf("GetUserObjectInformationW(UOI_IO): %v", err)
	}
	if receivesInput == 0 {
		t.Skip("the runner's thread desktop is inactive")
	}

	const wtsConnectState = 8
	var buffer unsafe.Pointer
	var length uint32
	query := windows.NewLazySystemDLL("wtsapi32.dll").NewProc("WTSQuerySessionInformationW")
	if ok, _, err := query.Call(0, uintptr(session), wtsConnectState, uintptr(unsafe.Pointer(&buffer)), uintptr(unsafe.Pointer(&length))); ok == 0 {
		t.Fatalf("WTSQuerySessionInformationW: %v", err)
	}
	if buffer != nil {
		defer windows.WTSFreeMemory(uintptr(buffer))
	}
	if buffer == nil || length != 4 {
		t.Fatalf("invalid WTS connection state buffer (length %d)", length)
	}
	if *(*uint32)(buffer) == windows.WTSDisconnected {
		t.Skip("the Windows session is disconnected")
	}
}

// The caller owns a locked OS thread for the lifetime of the DPI override.
func wgcTestPMv2() (func(), error) {
	set := wgcTestUser32.NewProc("SetThreadDpiAwarenessContext")
	previous, _, err := set.Call(^uintptr(3)) // DPI_AWARENESS_CONTEXT_PER_MONITOR_AWARE_V2
	if previous == 0 {
		return nil, fmt.Errorf("SetThreadDpiAwarenessContext(PMv2): %w", err)
	}
	return func() { set.Call(previous) }, nil
}

type wgcTestRect struct{ left, top, right, bottom int32 }
type wgcTestPoint struct{ x, y int32 }
type wgcTestMessage struct {
	hwnd           uintptr
	message        uint32
	wParam, lParam uintptr
	time           uint32
	pt             wgcTestPoint
	private        uint32
}

type wgcTestWindow struct {
	hwnd   uintptr
	bounds image.Rectangle
}

type wgcTestFixture struct {
	palette      atomic.Uint32
	frozen       atomic.Bool
	resizeWindow chan struct{}
	resized      chan wgcTestWindow
}

func startWGCTestFixture(t *testing.T, ctx context.Context) (*wgcTestFixture, wgcTestWindow) {
	t.Helper()
	ctx, stop := context.WithCancel(ctx)
	fixture := &wgcTestFixture{resizeWindow: make(chan struct{}), resized: make(chan wgcTestWindow, 1)}
	ready, done := make(chan wgcTestWindow, 1), make(chan error, 1)
	go func() {
		defer close(done)
		done <- fixture.run(ctx, ready)
	}()
	t.Cleanup(func() {
		stop()
		select {
		case err := <-done:
			if err != nil {
				t.Error(err)
			}
		case <-time.After(3 * time.Second):
			t.Error("Win32 fixture did not shut down")
		}
	})
	select {
	case window := <-ready:
		return fixture, window
	case err := <-done:
		t.Fatalf("start Win32 fixture: %v", err)
	case <-ctx.Done():
		t.Fatalf("start Win32 fixture: %v", ctx.Err())
	}
	return nil, wgcTestWindow{}
}

func (f *wgcTestFixture) resize(t *testing.T, ctx context.Context) wgcTestWindow {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	select {
	case f.resizeWindow <- struct{}{}:
	case <-ctx.Done():
		t.Fatalf("send Win32 fixture resize: %v", ctx.Err())
	}
	select {
	case w := <-f.resized:
		return w
	case <-ctx.Done():
		t.Fatalf("wait for Win32 fixture resize: %v", ctx.Err())
	}
	return wgcTestWindow{}
}

func (f *wgcTestFixture) run(ctx context.Context, ready chan<- wgcTestWindow) error {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	restore, err := wgcTestPMv2()
	if err != nil {
		return err
	}
	defer restore()

	// Match a normal game's top-level window. WGC can reject tool windows
	// even when they are visible. SWP_NOACTIVATE below keeps focus intact.
	const (
		wsExAppWindow      = 0x00040000
		wsOverlappedWindow = 0x00cf0000
	)
	class, _ := windows.UTF16PtrFromString("STATIC")
	title, _ := windows.UTF16PtrFromString("Graphics Capture integration fixture")
	hwnd, _, err := wgcTestUser32.NewProc("CreateWindowExW").Call(wsExAppWindow,
		uintptr(unsafe.Pointer(class)), uintptr(unsafe.Pointer(title)), wsOverlappedWindow, 32, 32, 420, 280, 0, 0, 0, 0)
	if hwnd == 0 {
		return fmt.Errorf("CreateWindowExW: %w", err)
	}
	defer wgcTestUser32.NewProc("DestroyWindow").Call(hwnd)

	createBrush := wgcTestGDI.NewProc("CreateSolidBrush")
	deleteObject := wgcTestGDI.NewProc("DeleteObject")
	var brushes [len(wgcTestColors)]uintptr
	for i, c := range wgcTestColors {
		brush, _, err := createBrush.Call(uintptr(c.R) | uintptr(c.G)<<8 | uintptr(c.B)<<16)
		if brush == 0 {
			return fmt.Errorf("CreateSolidBrush: %w", err)
		}
		brushes[i] = brush
		defer deleteObject.Call(brush)
	}

	const (
		swpNoSize     = 0x0001
		swpNoMove     = 0x0002
		swpNoZOrder   = 0x0004
		swpNoActivate = 0x0010
		swpShowWindow = 0x0040
		hwndTopmost   = ^uintptr(0)
		pmRemove      = 1
	)
	pos := wgcTestUser32.NewProc("SetWindowPos")
	if ok, _, err := pos.Call(hwnd, hwndTopmost, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoActivate|swpShowWindow); ok == 0 {
		return fmt.Errorf("show fixture with SetWindowPos: %w", err)
	}
	window, err := wgcTestClient(hwnd)
	if err != nil {
		return err
	}
	if err := paintWGCTestFixture(window, brushes, 0, 0); err != nil {
		return err
	}
	// Cover two of the exact color probes with a separate black window.
	// A desktop crop would now read the obstruction instead of the game.
	const (
		exToolNoActivate = 0x08000080
		popupBlackRect   = 0x80000104 // WS_POPUP | SS_NOTIFY | SS_BLACKRECT for hit testing
	)
	point := wgcTestPoint{int32(window.bounds.Min.X + window.bounds.Dx()/2), int32(window.bounds.Min.Y + window.bounds.Dy()/4)}
	cover, _, err := wgcTestUser32.NewProc("CreateWindowExW").Call(exToolNoActivate,
		uintptr(unsafe.Pointer(class)), 0, popupBlackRect, uintptr(point.x-16), uintptr(point.y-16), 32, 32, 0, 0, 0, 0)
	if cover == 0 {
		return fmt.Errorf("create probe cover: %w", err)
	}
	defer wgcTestUser32.NewProc("DestroyWindow").Call(cover)
	if ok, _, err := pos.Call(cover, hwndTopmost, 0, 0, 0, 0, swpNoSize|swpNoMove|swpNoActivate|swpShowWindow); ok == 0 {
		return fmt.Errorf("show probe cover: %w", err)
	}
	wgcTestUser32.NewProc("UpdateWindow").Call(cover)
	flush := windows.NewLazySystemDLL("dwmapi.dll").NewProc("DwmFlush")
	if hr, _, _ := flush.Call(); int32(hr) < 0 {
		return fmt.Errorf("DwmFlush after show: 0x%08x", uint32(hr))
	}
	hit, _, _ := wgcTestUser32.NewProc("WindowFromPoint").Call(*(*uintptr)(unsafe.Pointer(&point)))
	if hit != cover {
		return fmt.Errorf("test point is not obscured by the probe cover")
	}
	ready <- window

	peek := wgcTestUser32.NewProc("PeekMessageW")
	dispatch := wgcTestUser32.NewProc("DispatchMessageW")
	tick := time.NewTicker(33 * time.Millisecond)
	defer tick.Stop()
	marker := 0
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-f.resizeWindow:
			if ok, _, err := pos.Call(hwnd, 0, 0, 0, 520, 340, swpNoMove|swpNoZOrder|swpNoActivate); ok == 0 {
				return fmt.Errorf("resize fixture with SetWindowPos: %w", err)
			}
			window, err = wgcTestClient(hwnd)
			if err != nil {
				return err
			}
			if hr, _, _ := flush.Call(); int32(hr) < 0 {
				return fmt.Errorf("DwmFlush after resize: 0x%08x", uint32(hr))
			}
			f.resized <- window
		case <-tick.C:
			var msg wgcTestMessage
			for {
				ok, _, _ := peek.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0, pmRemove)
				if ok == 0 {
					break
				}
				dispatch.Call(uintptr(unsafe.Pointer(&msg)))
			}
			if f.frozen.Load() {
				continue
			}
			marker ^= 1
			if err := paintWGCTestFixture(window, brushes, int(f.palette.Load()), marker); err != nil {
				return err
			}
		}
	}
}

func wgcTestClient(hwnd uintptr) (wgcTestWindow, error) {
	var client, outer wgcTestRect
	if ok, _, err := wgcTestUser32.NewProc("GetClientRect").Call(hwnd, uintptr(unsafe.Pointer(&client))); ok == 0 {
		return wgcTestWindow{}, fmt.Errorf("GetClientRect: %w", err)
	}
	if ok, _, err := wgcTestUser32.NewProc("GetWindowRect").Call(hwnd, uintptr(unsafe.Pointer(&outer))); ok == 0 {
		return wgcTestWindow{}, fmt.Errorf("GetWindowRect: %w", err)
	}
	origin := wgcTestPoint{}
	if ok, _, err := wgcTestUser32.NewProc("ClientToScreen").Call(hwnd, uintptr(unsafe.Pointer(&origin))); ok == 0 {
		return wgcTestWindow{}, fmt.Errorf("ClientToScreen: %w", err)
	}
	bounds := image.Rect(int(origin.x), int(origin.y), int(origin.x+client.right), int(origin.y+client.bottom))
	frame := image.Rect(int(outer.left), int(outer.top), int(outer.right), int(outer.bottom))
	if !bounds.In(frame) || bounds.Min.X <= frame.Min.X || bounds.Min.Y <= frame.Min.Y ||
		bounds.Dx() < 64 || bounds.Dy() < 64 {
		return wgcTestWindow{}, fmt.Errorf("fixture client %v has no usable non-client frame %v", bounds, frame)
	}
	return wgcTestWindow{hwnd: hwnd, bounds: bounds}, nil
}

func paintWGCTestFixture(window wgcTestWindow, brushes [len(wgcTestColors)]uintptr, palette, marker int) error {
	dc, _, err := wgcTestUser32.NewProc("GetDC").Call(window.hwnd)
	if dc == 0 {
		return fmt.Errorf("GetDC: %w", err)
	}
	defer wgcTestUser32.NewProc("ReleaseDC").Call(window.hwnd, dc)
	w, h := int32(window.bounds.Dx()), int32(window.bounds.Dy())
	tiles := [...]wgcTestRect{
		{0, 0, w / 2, h / 2}, {w / 2, 0, w, h / 2},
		{0, h / 2, w / 2, h}, {w / 2, h / 2, w, h},
	}
	fill := wgcTestUser32.NewProc("FillRect")
	for i := range tiles {
		if ok, _, err := fill.Call(dc, uintptr(unsafe.Pointer(&tiles[i])), brushes[(i+palette)%len(brushes)]); ok == 0 {
			return fmt.Errorf("FillRect: %w", err)
		}
	}
	// WGC can stop producing frames while the target is visually idle.
	pulse := wgcTestRect{w/2 - 4, h/2 - 4, w/2 + 4, h/2 + 4}
	if ok, _, err := fill.Call(dc, uintptr(unsafe.Pointer(&pulse)), brushes[marker]); ok == 0 {
		return fmt.Errorf("FillRect marker: %w", err)
	}
	if ok, _, err := wgcTestGDI.NewProc("GdiFlush").Call(); ok == 0 {
		return fmt.Errorf("GdiFlush: %w", err)
	}
	return nil
}
