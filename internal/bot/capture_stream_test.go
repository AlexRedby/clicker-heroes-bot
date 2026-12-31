package bot

import (
	"bytes"
	"context"
	"errors"
	"image"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"clicker-heroes-bot/internal/windowcapture"
)

func TestViewportTrim(t *testing.T) {
	screen := image.NewRGBA(image.Rect(0, 0, 20, 10))
	for i := range screen.Pix {
		screen.Pix[i] = byte(i)
	}
	for _, roi := range []image.Rectangle{screen.Bounds(), image.Rect(0, 3, 20, 9), image.Rect(3, 0, 17, 8)} {
		got := viewportCrop(screen, viewportGeometry{ROI: roi})
		if got.Bounds() != (image.Rectangle{Max: roi.Size()}) || got.Stride != 4*roi.Dx() || len(got.Pix) != 4*roi.Dx()*roi.Dy() || cap(got.Pix) != len(got.Pix) {
			t.Fatalf("noncompact crop %v", roi)
		}
		if roi.Dx() == 20 && &got.Pix[0] != &screen.Pix[roi.Min.Y*screen.Stride] {
			t.Fatal("copied complete capture rows")
		}
		if !bytes.Equal(got.Pix, compactCrop(screen, roi).Pix) {
			t.Fatalf("incorrect pixels for %v", roi)
		}
	}
}

func TestPauseInterruptsReadAndPreservesInGenerationStream(t *testing.T) {
	c := pauseControl{}
	gen := c.snapshot()
	read := c.captureContext(t.Context(), gen)
	analysis, ok := c.analysisContext(t.Context(), gen)
	if !ok {
		t.Fatal("initial analysis refused")
	}
	reset := 0
	p := newGamePipeline(&c, heroInput{resetCapture: func(uint64) { reset++ }}, pipelineReaders{}, pipelineOptions{})
	p.reset(p.generation) // Ascension and Gild hold pending receipts
	if reset != 0 || read.Err() != nil || analysis.Err() != nil {
		t.Fatal("in-generation reset interrupted active reads")
	}
	c.toggle()
	if !errors.Is(read.Err(), context.Canceled) || !errors.Is(analysis.Err(), context.Canceled) {
		t.Fatal("F8 left a read active")
	}
	if _, ok := c.analysisContext(t.Context(), c.snapshot()); ok {
		t.Fatal("analysis allowed while paused")
	}
	if paused := c.captureContext(t.Context(), c.snapshot()); paused.Err() == nil {
		t.Fatal("capture allowed while paused")
	}
	c.toggle()
	p.reset(c.snapshot())
	if reset != 1 || !p.awaitingFrame || p.waitReason(time.Now()) != waitAwaitingConfirmation {
		t.Fatal("pause/resume did not require a new frame")
	}
	next := c.captureContext(t.Context(), c.snapshot())
	resumed, ok := c.analysisContext(t.Context(), c.snapshot())
	if !ok || next.Err() != nil || resumed.Err() != nil {
		t.Fatal("fresh session still cancelled")
	}
	if _, ok := c.analysisContext(t.Context(), gen); ok || resumed.Err() != nil {
		t.Fatal("stale frame affected the resumed analysis")
	}
	c.pause("fixture")
	if !errors.Is(next.Err(), context.Canceled) || !errors.Is(resumed.Err(), context.Canceled) {
		t.Fatal("internal pause left a read active")
	}
}

func TestPostInputGateAndStreamTransitions(t *testing.T) {
	bounds := image.Rect(0, 0, 100, 100)
	g := viewportGeometry{
		Scene:   nativeScene{Window: "123:456", Display: 1, Desktop: bounds, Bounds: bounds, Pixels: bounds.Size()},
		Capture: bounds, ROI: bounds, Epoch: 1,
	}
	now := time.Now()
	taken := now.Add(-80 * time.Millisecond)
	idle := false
	barriers := 0
	p := newGamePipeline(&pauseControl{}, heroInput{
		capture: func() (image.Image, error) {
			if idle {
				return nil, windowcapture.ErrNoFreshFrame
			}
			shot := &viewportImage{Image: image.NewRGBA(bounds), geometry: g}
			shot.taken = taken
			return shot, nil
		},
		afterInput: func() { barriers++ },
	}, pipelineReaders{
		context: func(img image.Image) (gameContext, error) { return gameContext{known: true, bounds: img.Bounds()}, nil },
		window:  func() string { return g.Scene.Window },
	}, pipelineOptions{windowed: true, fishInterval: time.Second, stats: true})
	capture := func() {
		t.Helper()
		if err := p.capture(t.Context(), now); err != nil {
			t.Fatal(err)
		}
	}
	capture()
	if !p.frame.at.Equal(taken) {
		t.Fatal("used delivery time instead of source time")
	}
	p.requirePostInputFrame(actionResult{acted: true, action: gameAction{kind: clickMonster}})
	if p.awaitingFrame || barriers != 0 {
		t.Fatal("delayed independent monster clicks")
	}
	p.requirePostInputFrame(actionResult{acted: true, action: gameAction{kind: buyHero}})
	p.fishTarget = &image.Point{X: 20, Y: 20}
	before := p.frame
	idle = true
	capture()
	if p.frame != before || barriers != 1 || !p.awaitingFrame {
		t.Fatal("idle poll advanced observation or lost barrier")
	}
	if p.metrics.captureSamples.Snapshot().Count != 1 ||
		p.metrics.streamIdle.Snapshot().Count != 1 || p.metrics.sourceAge.Snapshot().Count != 1 ||
		!strings.Contains(p.metrics.String(), "stream-idle={") {
		t.Fatal("idle poll skewed capture or source age statistics", p.metrics.String())
	}
	if _, ok := p.nextAction(now.Add(time.Second)); ok {
		t.Fatal("late analysis drove stale input")
	}
	idle = false
	taken = now.Add(10 * time.Millisecond)
	capture()
	if _, ok := p.nextAction(now.Add(time.Second)); !ok || p.awaitingFrame {
		t.Fatal("new observation did not release input")
	}
	p.requirePostInputFrame(actionResult{err: errInputContext, action: gameAction{kind: clickTree}})
	if !p.awaitingFrame || barriers != 2 {
		t.Fatal("ignored uncertain input")
	}
	old := p.layout
	p.fishTarget = &image.Point{X: 20, Y: 20}
	p.enqueue(gameAction{kind: collectFish, frame: p.frame})
	g.Epoch++
	capture()
	if p.layout == old || p.fishTarget != nil || len(p.queue) != 0 {
		t.Fatal("old decisions crossed native stream transition")
	}
}

func TestCaptureDeadlineDiscardsLatePixelsAndBoundsReaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var s screenCapture
		late := image.NewRGBA(image.Rect(0, 0, 20, 10))
		blocked := func() (chan struct{}, <-chan struct{}) {
			t.Helper()
			hold := make(chan struct{})
			if err := s.start(t.Context(), func(context.Context, bool) (image.Image, error) {
				<-hold // A driver which ignores its deadline.
				return late, nil
			}, func() {}); err != nil {
				t.Fatal(err)
			}
			start := time.Now()
			got, err := s.capture(t.Context())
			if !errors.Is(err, context.DeadlineExceeded) || got != nil || time.Since(start) != 3*time.Second {
				t.Fatalf("unexpected timeout: img=%v err=%v elapsed=%s", got, err, time.Since(start))
			}
			return hold, s.stopped
		}
		first, firstDone := blocked()
		second, secondDone := blocked()
		if got, err := s.capture(t.Context()); !errors.Is(err, context.DeadlineExceeded) || got != nil || s.requests != nil || s.stopped != secondDone {
			t.Fatal("accumulated a third suspended reader")
		}
		close(second)
		<-secondDone
		// The first native call is still blocked. Its replacement can serve
		// a fresh frame, and the original reply can only reach its own channel.
		fresh := image.NewRGBA(late.Bounds())
		if err := s.start(t.Context(), func(context.Context, bool) (image.Image, error) { return fresh, nil }, func() {}); err != nil {
			t.Fatal(err)
		}
		close(first)
		<-firstDone
		got, err := s.capture(t.Context())
		s.close()
		s.close()
		<-s.stopped
		if err != nil || got != fresh {
			t.Fatalf("old result reached next request: %v", err)
		}
	})
}

func TestCaptureCancellationAndIdleBarrier(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		s := screenCapture{afterInput: true}
		block := make(chan struct{})
		var barriers []bool
		if err := s.start(t.Context(), func(ctx context.Context, after bool) (image.Image, error) {
			barriers = append(barriers, after)
			if len(barriers) == 1 {
				return nil, windowcapture.ErrNoFreshFrame
			}
			<-block
			return image.NewRGBA(image.Rect(0, 0, 1, 1)), nil
		}, func() {}); err != nil {
			t.Fatal(err)
		}
		if img, err := s.capture(t.Context()); !errors.Is(err, windowcapture.ErrNoFreshFrame) || img != nil || s.requests == nil {
			t.Fatalf("idle shutdown or image: %v %v", img, err)
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		done := make(chan error, 1)
		go func() {
			img, err := s.capture(ctx)
			if img != nil {
				t.Error("capture returned pixels after cancellation")
			}
			done <- err
		}()
		synctest.Wait()
		cancel()
		if err := <-done; !errors.Is(err, context.Canceled) {
			t.Fatalf("late or lost cancellation: %v", err)
		}
		close(block)
		<-s.stopped
		if len(barriers) != 2 || !barriers[0] || barriers[1] {
			t.Fatalf("restarted the freshness barrier on an idle poll: %v", barriers)
		}
	})
}

func TestPrimaryDisplayFrameCarriesSourceTimeAndInvalidatesLateInput(t *testing.T) {
	bounds := image.Rect(0, 0, 2560, 1440)
	desktop := image.Rect(0, 0, 1280, 720)
	geometry := viewportGeometry{Scene: nativeScene{Display: 1, Desktop: desktop, Bounds: desktop, Pixels: bounds.Size()}, Capture: bounds, ROI: bounds, Epoch: 1}
	now := time.Now()
	shot := &viewportImage{Image: image.NewRGBA(bounds), geometry: geometry, taken: now.Add(-80 * time.Millisecond)}
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return shot, nil }}, pipelineReaders{
		context: func(img image.Image) (gameContext, error) {
			if img != shot.Image {
				t.Fatal("captured primary display was cropped or wrapped for recognition")
			}
			return gameContext{known: true, bounds: img.Bounds()}, nil
		},
	}, pipelineOptions{fishInterval: time.Second, stats: true})
	if err := p.capture(t.Context(), now); err != nil {
		t.Fatal(err)
	}
	if p.frame.at != shot.taken || p.frame.context.geometry != geometry || p.metrics.sourceAge.Snapshot().Count != 1 {
		t.Fatal("lost primary display timestamp or captured display geometry")
	}
	if point, err := desktopPoint(image.Pt(2559, 1439), geometry.Capture, geometry.Scene.Desktop); err != nil || point != image.Pt(1279, 719) {
		t.Fatalf("Retina display edge mapped to %v: %v", point, err)
	}
	p.fishTarget = &image.Point{X: 20, Y: 20}
	shot.geometry.Epoch++
	if err := p.capture(t.Context(), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if p.fishTarget != nil {
		t.Fatal("replacement session inherited a pending click")
	}
}

func TestPrimaryDisplayFocusBarrierAndMidCaptureSwitch(t *testing.T) {
	hud := exportFixture(t, "hero-panel-max.png", 1280)
	focus := "game A"
	changeDuringCapture, idle := false, false
	barriers := 0
	stream := screenCapture{window: func() string { return focus }}
	defer stream.close()
	read := func(ctx context.Context, after bool) (image.Image, error) {
		if after {
			barriers++
		}
		if idle {
			return nil, windowcapture.ErrNoFreshFrame
		}
		if changeDuringCapture {
			focus = "game B"
		}
		return &viewportImage{Image: hud}, nil
	}
	start := func() {
		t.Helper()
		if err := stream.start(t.Context(), read, func() {}); err != nil {
			t.Fatal(err)
		}
	}
	start()
	p := newGamePipeline(&pauseControl{}, heroInput{
		capture: func() (image.Image, error) { return stream.capture(t.Context()) },
	}, pipelineReaders{
		window: func() string { t.Fatal("foreground lookup on coordinator"); return "" },
		context: func(image.Image) (gameContext, error) {
			t.Fatal("duplicate HUD recognition")
			return gameContext{}, nil
		},
	}, pipelineOptions{fishInterval: time.Second, stats: true})
	capture := func() error { return p.capture(t.Context(), time.Now()) }
	if err := capture(); err != nil || p.frame.context.window != "game A" || barriers != 1 {
		t.Fatal("missing initial focus barrier", err, barriers)
	}
	if p.metrics.contextTime.Snapshot().Count != 1 {
		t.Fatal("missing primary display recognition sample")
	}
	before := p.frame
	changeDuringCapture = true
	if err := capture(); !errors.Is(err, errInputContext) || p.frame != before {
		t.Fatal("attributed old pixels to new window", err)
	}
	p.captureFailed(time.Now())
	changeDuringCapture = false
	idle = true
	start()
	for i := 0; i < 2; i++ {
		if err := capture(); err != nil {
			t.Fatal(err)
		}
	}
	if !p.awaitingFrame || p.frame.context.known || barriers != 2 {
		t.Fatalf("lost or repeatedly reset the focus barrier %d", barriers)
	}
	idle = false
	if err := capture(); err != nil || p.frame.context.window != "game B" || !p.frame.context.known || p.awaitingFrame || barriers != 2 {
		t.Fatalf("new foreground frame not usable: err=%v barriers=%d", err, barriers)
	}
}

func TestCaptureDeadlineIncludesForeground(t *testing.T) {
	for _, tc := range []struct {
		name            string
		windowed, pause bool
	}{
		{"primary timeout", false, false}, {"window F8", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				controls := pauseControl{}
				ctx := controls.captureContext(t.Context(), controls.snapshot())
				hold, entered := make(chan struct{}), make(chan struct{})
				stream := screenCapture{windowed: tc.windowed, window: func() string {
					close(entered)
					<-hold // Simulate a native call that ignores cancellation.
					return "previous"
				}}
				defer stream.close()
				shot := &viewportImage{Image: testPipelineFrame().image}
				var reads int
				if err := stream.start(ctx, func(context.Context, bool) (image.Image, error) {
					reads++
					return shot, nil
				}, func() {}); err != nil {
					t.Fatal(err)
				}
				old := stream.stopped
				if tc.pause {
					go func() { <-entered; controls.toggle() }()
				}
				start := time.Now()
				got, err := stream.capture(ctx)
				want, duration := context.DeadlineExceeded, captureTimeout
				if tc.pause {
					want, duration = context.Canceled, 0
					controls.toggle()
				}
				if !errors.Is(err, want) || got != nil || time.Since(start) != duration {
					t.Fatalf("blocked focus: img=%v err=%v elapsed=%s", got, err, time.Since(start))
				}
				stream.windowed = true
				stream.window = func() string { return "next" }
				ctx = controls.captureContext(t.Context(), controls.snapshot())
				if err := stream.start(ctx, func(context.Context, bool) (image.Image, error) {
					return &viewportImage{Image: shot.Image}, nil
				}, func() {}); err != nil {
					t.Fatal(err)
				}
				fresh, err := stream.capture(ctx)
				close(hold)
				<-old
				if err != nil || fresh == nil || fresh == shot || *fresh.(*viewportImage).focus != "next" {
					t.Fatal("replacement inherited an old identity", err)
				}
				if !tc.windowed && reads != 0 || tc.windowed && reads != 1 {
					t.Fatalf("cancelled request submitted native reads: %d", reads)
				}
			})
		})
	}
}

func TestPrimaryDisplayInputRechecksEachGesture(t *testing.T) {
	desktop := image.Rect(0, 0, 1728, 1117)
	pixels := image.Rect(0, 0, 3456, 2234)
	scene := nativeScene{Display: 1, Desktop: desktop, Bounds: desktop, Pixels: pixels.Size()}
	g := viewportGeometry{Scene: scene, Capture: pixels, ROI: pixels, Epoch: 1}
	if got, err := g.point(image.Pt(3455, 2233)); err != nil || got != image.Pt(1727, 1116) {
		t.Fatal(got, err)
	}
	current := scene
	var calls int
	base := heroInput{
		keyTap:    func(string) error { calls++; return nil },
		keyToggle: func(string, string) error { calls++; return nil },
	}
	input := bindNativeInput(t.Context(), base, g, func() (nativeScene, error) { return current, nil })
	if err := input.keyTap("a"); err != nil || calls != 1 {
		t.Fatal(err, calls)
	}
	current.Display++
	// Changed displays must be rejected before reaching any OS input call.
	for _, action := range []func() error{
		func() error { return input.click(image.Pt(20, 40)) },
		func() error { return input.monsterClick(image.Pt(20, 40)) },
		func() error { return input.keyTap("a") },
		func() error { return input.keyToggle("q", "down") },
	} {
		if err := action(); !errors.Is(err, errInputContext) {
			t.Fatal("display changed", err)
		}
	}
	current = scene
	current.Pixels = current.Desktop.Size()
	if err := input.keyTap("t"); !errors.Is(err, errInputContext) || calls != 1 {
		t.Fatal("old Retina coordinates remained actionable", err, calls)
	}
	if err := input.keyToggle("q", "up"); err != nil || calls != 2 {
		t.Fatal("key release blocked", err, calls)
	}
}

func TestPrimaryDisplayFocusLossSchedulesFreshObservation(t *testing.T) {
	frame := testPipelineFrame()
	frame.context.geometry.Scene.Display = 1
	frame.context.window = "game"
	p := newGamePipeline(&pauseControl{}, heroInput{
		afterInput: func() {},
		keyTap:     func(string) error { t.Fatal("input reached a different window"); return nil },
	}, pipelineReaders{window: func() string { return "other" }}, pipelineOptions{})
	action := gameAction{frame: frame, kind: selectQuantity}
	acted, err := p.execute(t.Context(), action)
	if acted || !errors.Is(err, errInputContext) {
		t.Fatal("focus change suppressed", err)
	}
	p.requirePostInputFrame(actionResult{action: action, acted: acted, err: err})
	if !p.awaitingFrame {
		t.Fatal("next action could reuse the previous window")
	}
}
