package bot

import (
	"context"
	"fmt"
	"sync"

	hook "github.com/robotn/gohook"
)

type pauseControl struct {
	mu             sync.Mutex
	paused         bool
	resumeBlocked  bool
	pauseReason    string
	generation     uint64
	cancelCapture  context.CancelFunc
	analysisCtx    context.Context
	cancelAnalysis context.CancelFunc
}

// F8 interrupts a pending read. Only the pipeline owns the capture session
// and can start the next request, even if pause and resume happen together.
func (control *pauseControl) captureContext(parent context.Context, generation uint64) context.Context {
	control.mu.Lock()
	defer control.mu.Unlock()
	ctx, cancel := context.WithCancel(parent)
	if !control.validLocked(parent, generation) {
		cancel()
		return ctx
	}
	if control.cancelCapture != nil {
		control.cancelCapture()
	}
	control.cancelCapture = cancel
	return ctx
}

// All analyzers in a run share one parent. Register cancellation atomically
// with checking the frame so a quick pause/resume cannot miss a starting read.
func (control *pauseControl) analysisContext(parent context.Context, generation uint64) (context.Context, bool) {
	control.mu.Lock()
	defer control.mu.Unlock()
	if !control.validLocked(parent, generation) {
		return nil, false
	}
	if control.analysisCtx == nil || control.analysisCtx.Err() != nil {
		control.analysisCtx, control.cancelAnalysis = context.WithCancel(parent)
	}
	return control.analysisCtx, true
}

func (control *pauseControl) changeGenerationLocked() {
	control.generation++
	if control.cancelCapture != nil {
		control.cancelCapture()
		control.cancelCapture = nil
	}
	if control.cancelAnalysis != nil {
		control.cancelAnalysis()
		control.analysisCtx, control.cancelAnalysis = nil, nil
	}
}

func (control *pauseControl) toggle() bool {
	control.mu.Lock()
	defer control.mu.Unlock()
	if control.paused && control.resumeBlocked {
		return true
	}
	control.paused = !control.paused
	control.pauseReason = ""
	if control.paused {
		control.pauseReason = "F8"
	}
	control.changeGenerationLocked()
	return control.paused
}

func (control *pauseControl) pause(reason string) {
	control.mu.Lock()
	defer control.mu.Unlock()
	control.pauseLocked(reason, false)
}

func (control *pauseControl) block(reason string) {
	control.mu.Lock()
	defer control.mu.Unlock()
	control.pauseLocked(reason, true)
}

// Call only while holding the input/pause mutex.
func (control *pauseControl) pauseLocked(reason string, blocked bool) {
	if control.paused && control.pauseReason == reason && control.resumeBlocked == blocked {
		return
	}
	control.paused = true
	control.pauseReason = reason
	control.resumeBlocked = blocked
	control.changeGenerationLocked()
	fmt.Printf("paused: %s\n", reason)
}

func (control *pauseControl) message() string {
	control.mu.Lock()
	defer control.mu.Unlock()
	if control.paused {
		return "paused: " + control.pauseReason
	}
	return "resumed"
}

func (control *pauseControl) snapshot() uint64 {
	control.mu.Lock()
	defer control.mu.Unlock()
	return control.generation
}

func (control *pauseControl) valid(ctx context.Context, generation uint64) bool {
	control.mu.Lock()
	defer control.mu.Unlock()
	return control.validLocked(ctx, generation)
}

func (control *pauseControl) validLocked(ctx context.Context, generation uint64) bool {
	return !control.paused && ctx.Err() == nil && control.generation == generation
}

func (control *pauseControl) isPaused() bool {
	control.mu.Lock()
	defer control.mu.Unlock()
	return control.paused
}

func (control *pauseControl) runClick(ctx context.Context, generation uint64, action func() error) (bool, error) {
	control.mu.Lock()
	defer control.mu.Unlock()
	if !control.validLocked(ctx, generation) {
		return false, nil
	}
	if err := action(); err != nil {
		if ctx.Err() != nil {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

func isPauseKey(event hook.Event) bool {
	return event.Kind == hook.KeyUp && event.Keycode == hook.Keycode["f8"]
}
