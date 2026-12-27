package windowcapture

import (
	"context"
	"errors"
	"fmt"
	"image"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	kernel32       = windows.NewLazySystemDLL("kernel32.dll")
	queryFrequency = kernel32.NewProc("QueryPerformanceFrequency")
	queryCounter   = kernel32.NewProc("QueryPerformanceCounter")
)

type wgcStream struct {
	hwnd                         windows.HWND
	process                      windows.Handle
	layout                       wgcLayout
	size                         sizeInt32
	factory, item, pool, session *comObject
	gpu                          readback
	frequency                    float64
	timing                       wgcTiming
	colorChecked                 time.Time
	closed                       bool
}

// OpenWindow streams a single HWND, cropping away non-client pixels on the
// GPU. Its owner calls Capture and Close on the same goroutine.
func OpenWindow(ctx context.Context, pid uint32, windowID int64, bounds image.Rectangle, size image.Point) (Stream, error) {
	if pid == 0 || windowID <= 0 {
		return nil, errors.New("invalid capture window or process")
	}
	return openWGC(ctx, windows.HWND(windowID), pid, 0, bounds, size)
}

// OpenDisplay selects the supplied HMONITOR in physical desktop pixels.
func OpenDisplay(ctx context.Context, displayID int, bounds image.Rectangle, size image.Point) (Stream, error) {
	if displayID == 0 {
		return nil, errors.New("invalid capture monitor")
	}
	return openWGC(ctx, 0, 0, displayID, bounds, size)
}

func openWGC(ctx context.Context, hwnd windows.HWND, pid uint32, monitor int, bounds image.Rectangle, size image.Point) (Stream, error) {
	if err := context.Cause(ctx); err != nil {
		return nil, err
	}
	if bounds.Empty() || bounds.Size() != size {
		return nil, fmt.Errorf("%w: expected physical bounds %v, got %v pixels", errTargetChanged, bounds, size)
	}
	if err := enterWinRT(); err != nil {
		return nil, err
	}
	s := &wgcStream{hwnd: hwnd}
	if err := s.start(ctx, pid, monitor, bounds); err != nil {
		s.Close()
		return nil, err
	}
	return s, nil
}

func (s *wgcStream) start(ctx context.Context, pid uint32, monitor int, bounds image.Rectangle) error {
	var freq int64
	if ok, _, _ := queryFrequency.Call(uintptr(unsafe.Pointer(&freq))); ok == 0 || freq <= 0 {
		return errors.New("performance counter unavailable")
	}
	s.frequency = float64(freq)
	id := uintptr(monitor)
	if s.hwnd != 0 {
		// Hold a handle to the original owner. A reused PID cannot make a
		// signalled process live again, even if the HWND is reused too.
		process, err := windows.OpenProcess(windows.SYNCHRONIZE, false, pid)
		if err != nil {
			return fmt.Errorf("open window owner: %w", err)
		}
		s.process = process
		id = uintptr(s.hwnd)
	}
	layout, err := targetLayout(s.hwnd, monitor)
	if err != nil {
		return err
	}
	if layout.PID != pid || layout.Bounds != bounds {
		return errTargetChanged
	}
	s.layout = layout
	s.item, err = createCaptureItem(s.hwnd != 0, id)
	if err != nil {
		return err
	}
	s.size, err = s.item.size(itemSize)
	if err != nil {
		return err
	}
	crop, err := wgcCrop(layout.surface, bounds, image.Pt(int(s.size.width), int(s.size.height)))
	if err != nil {
		return err
	}
	if err := context.Cause(ctx); err != nil {
		return err
	}
	factory, adapter, format := displayAdapter(layout.Monitor)
	s.factory = factory
	defer adapter.release()
	if err := s.gpu.init(adapter, crop, format); err != nil {
		return err
	}
	return s.startSession(ctx)
}

func (s *wgcStream) startSession(ctx context.Context) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	var err error
	s.pool, err = createPool(s.gpu.winRT, s.gpu.format, s.size)
	if err != nil {
		return err
	}
	s.session, err = s.pool.createSession(s.item)
	if err != nil {
		return err
	}
	if err := s.validate(ctx); err != nil {
		return err
	}
	s.timing.barrier = max(s.timing.barrier, s.now())
	hr, _, _ := syscall.SyscallN(s.session.vt[sessionStart], s.session.ptr())
	if err := checkHR("StartCapture", hr); err != nil {
		return err
	}
	return context.Cause(ctx)
}

func (s *wgcStream) now() float64 {
	var count int64
	queryCounter.Call(uintptr(unsafe.Pointer(&count)))
	return float64(count) / s.frequency
}

func (s *wgcStream) validate(ctx context.Context) error {
	if err := context.Cause(ctx); err != nil {
		return err
	}
	if s.process != 0 {
		status, err := windows.WaitForSingleObject(s.process, 0)
		if err != nil {
			return err
		}
		if status != uint32(windows.WAIT_TIMEOUT) {
			return errTargetChanged
		}
	}
	live, err := targetLayout(s.hwnd, s.layout.Monitor)
	if err != nil {
		return err
	}
	if live != s.layout || !s.factory.current() {
		return errTargetChanged
	}
	return s.gpu.deviceStatus()
}

func (s *wgcStream) Close() {
	if s == nil || s.closed {
		return
	}
	s.closed = true
	s.stopSession()
	s.item.release()
	s.gpu.close()
	s.factory.release()
	if s.process != 0 {
		windows.CloseHandle(s.process)
	}
	leaveWinRT()
}

func (s *wgcStream) stopSession() {
	s.session.close()
	s.pool.close()
	s.session, s.pool = nil, nil
}

func (s *wgcStream) Capture(ctx context.Context, afterInput bool) (_ Frame, err error) {
	if s.closed {
		return Frame{}, errors.New("Windows capture stream closed")
	}
	defer func() {
		if err != nil && !errors.Is(err, ErrNoFreshFrame) {
			s.Close()
		}
	}()
	if afterInput {
		s.timing.barrier = s.now()
	}
	timeout, cause := maxFrameAge, ErrNoFreshFrame
	if s.timing.delivered == 0 {
		timeout, cause = firstFrameTimeout, errors.New("Windows Graphics Capture timed out waiting for the first frame")
	}
	wait, cancel := context.WithTimeoutCause(ctx, timeout, cause)
	defer cancel()
	if err := s.validate(wait); err != nil {
		return Frame{}, err
	}
	if s.gpu.format == dxgiRGBA16F && time.Since(s.colorChecked) >= time.Second {
		s.gpu.updateWhite(sdrWhiteLevel(s.layout.Monitor))
		s.colorChecked = time.Now()
	}
	started := time.Now()
	ticker := time.NewTicker(5 * time.Millisecond)
	defer ticker.Stop()
	for {
		if err := context.Cause(wait); err != nil {
			return Frame{}, err
		}
		frame, err := s.poll(wait)
		if !errors.Is(err, ErrNoFreshFrame) {
			return frame, err
		}
		// Recreating only the pool doesn't request a frame from a window
		// that has stopped repainting. Restart capture on the same item,
		// retaining the device, owner, crop and last delivered timestamp.
		now := time.Now()
		if s.timing.shouldRefresh(started, now) {
			if err := s.validate(wait); err != nil {
				return Frame{}, err
			}
			s.stopSession()
			// The short idle poll may expire during setup. Only the outer
			// request can abort it and invalidate the stream.
			if err := s.startSession(ctx); err != nil {
				return Frame{}, err
			}
			s.timing.lastRefresh = time.Now()
		}
		select {
		case <-wait.Done():
		case <-ticker.C:
		}
	}
}

func (s *wgcStream) poll(ctx context.Context) (Frame, error) {
	source, err := s.stageLatest(ctx)
	if err != nil {
		return Frame{}, err
	}
	if err := s.timing.waitForDisplay(ctx, source, s.now); err != nil {
		return Frame{}, err
	}
	img, err := s.gpu.image()
	if err != nil {
		return Frame{}, err
	}
	if err := s.validate(ctx); err != nil {
		return Frame{}, err
	}
	taken, err := frameTimeAfterCopy(ctx, time.Now(), s.now(), source)
	if err != nil {
		return Frame{}, err
	}
	s.timing.delivered = source
	return Frame{Image: img, Taken: taken}, nil
}

// Drain at most one frame pool. Retain the newest eligible frame only
// until its GPU copy is queued. A slow reader never maps stale backlog.
func (s *wgcStream) stageLatest(ctx context.Context) (float64, error) {
	var latest *comObject
	defer func() { latest.close() }()
	var source float64
	for range poolDepth {
		var frame *comObject
		hr, _, _ := syscall.SyscallN(s.pool.vt[poolTryGetNextFrame], s.pool.ptr(), uintptr(unsafe.Pointer(&frame)))
		if err := checkHR("TryGetNextFrame", hr); err != nil {
			return 0, err
		}
		if frame == nil {
			break
		}
		size, err := frame.size(frameContentSize)
		if err != nil || size != s.size {
			frame.close()
			if err != nil {
				return 0, err
			}
			return 0, errTargetChanged
		}
		var stamp int64
		hr, _, _ = syscall.SyscallN(frame.vt[frameSystemRelativeTime], frame.ptr(), uintptr(unsafe.Pointer(&stamp)))
		if err := checkHR("SystemRelativeTime", hr); err != nil {
			frame.close()
			return 0, err
		}
		seconds := float64(stamp) / 1e7
		if seconds <= source || !s.timing.canStage(seconds, s.now()) {
			frame.close()
			continue
		}
		latest.close()
		latest, source = frame, seconds
	}
	if latest == nil || !s.timing.canStage(source, s.now()) {
		return 0, ErrNoFreshFrame
	}
	if err := context.Cause(ctx); err != nil {
		return 0, err
	}
	return source, s.gpu.stage(latest)
}
