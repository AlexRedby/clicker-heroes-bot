package bot

import (
	"context"
	"errors"
	"image"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

func TestOneShotRequiresFreshCapture(t *testing.T) {
	frame := testPipelineFrame()
	pt := image.Pt(20, 40)
	shot := &viewportImage{Image: frame.image, geometry: viewportGeometry{ROI: frame.image.Bounds()}}
	for _, tc := range []struct {
		name, mode           string
		img                  image.Image
		err                  error
		cancel, click, saved bool
	}{
		{name: "windowed click", mode: "click", img: shot, click: true},
		{name: "viewport", mode: "shot", img: shot, saved: true},
		{name: "display", mode: "shot", img: frame.image, saved: true},
		{name: "late click", mode: "click", img: shot, err: context.DeadlineExceeded},
		{name: "late shot", mode: "shot", img: shot, err: context.DeadlineExceeded},
		{name: "cancelled click", mode: "click", img: shot, cancel: true},
		{name: "focus changed", mode: "click", img: &viewportImage{Image: frame.image, reason: "window changed"}},
		{name: "lost viewport", mode: "click", img: frame.image},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out := filepath.Join(t.TempDir(), "shot.png")
			clicked := false
			err := captureOnce(ctx, func(context.Context) (image.Image, error) {
				if tc.cancel {
					cancel()
				}
				return tc.img, tc.err
			}, tc.mode, out, pt, func(g viewportGeometry, p image.Point) error {
				if g != shot.geometry || p != pt || clicked {
					t.Fatalf("unexpected input: %v %v", g, p)
				}
				clicked = true
				return nil
			})
			_, fileErr := os.Stat(out)
			if (err == nil) != (tc.click || tc.saved) || clicked != tc.click || (fileErr == nil) != tc.saved {
				t.Fatalf("clicked=%t file=%v err=%v", clicked, fileErr, err)
			}
			if tc.err != nil && !errors.Is(err, tc.err) {
				t.Fatalf("lost capture error: %v", err)
			}
		})
	}
}

func TestCaptureFailureDiscardsPendingAndLatePickups(t *testing.T) {
	frame := testPipelineFrame()
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) { return frame.image, nil }}, pipelineReaders{
		context: func(image.Image) (gameContext, error) { return frame.context, nil },
	}, pipelineOptions{fishInterval: time.Second})
	p.frame, p.layout = frame, frame.layout
	fish, bauble := image.Pt(30, 40), image.Pt(70, 80)
	p.fishTarget, p.baubleTarget = &fish, &bauble
	p.nextFish = frame.at.Add(time.Hour)
	p.queue[collectFish] = gameAction{kind: collectFish, frame: frame, point: fish}
	failed := frame.at.Add(3 * time.Second)
	p.captureFailed(failed)
	if p.frame.context.known || len(p.queue) != 0 || p.fishTarget != nil || p.baubleTarget != nil || p.nextCapture != failed.Add(time.Second) {
		t.Fatal("failed capture left a pending action or a missing retry delay")
	}
	jobs := make([]chan analysisJob, analysisCount)
	for i := range jobs {
		jobs[i] = make(chan analysisJob, 1)
	}
	now := p.nextCapture
	if err := p.capture(t.Context(), now, jobs); err != nil {
		t.Fatal(err)
	}
	if len(jobs[fishAnalysis]) != 1 {
		t.Fatal("no scan of fresh frame")
	}
	out := observation{kind: fishAnalysis, frame: frame, found: true, point: fish, bauble: &bauble}
	if err := p.accept(t.Context(), out, now); err != nil {
		t.Fatal(err)
	}
	if _, ok := p.nextAction(now); ok || p.fishTarget != nil || p.baubleTarget != nil {
		t.Fatal("late pickup result restored a stale click")
	}
	out.frame = (<-jobs[fishAnalysis]).frame
	if err := p.accept(t.Context(), out, now); err != nil {
		t.Fatal(err)
	}
	if a, ok := p.nextAction(now); !ok || a.kind != collectFish || a.point != fish {
		t.Fatalf("fresh pickup was not actionable: %+v", a)
	}
}

func TestCapturePauseResumeAndStop(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	control := &pauseControl{paused: true}
	var calls atomic.Int32
	started := make(chan uint64, 2)
	captureCtx := control.captureContext(ctx, 0)
	if !errors.Is(captureCtx.Err(), context.Canceled) {
		t.Fatal("initial pause allowed capture")
	}
	input := heroInput{
		resetCapture: func(g uint64) { captureCtx = control.captureContext(ctx, g) },
		capture: func() (image.Image, error) {
			calls.Add(1)
			started <- control.snapshot()
			<-captureCtx.Done()
			return nil, captureCtx.Err()
		},
	}
	p := newGamePipeline(control, input, pipelineReaders{}, pipelineOptions{fishInterval: time.Second})
	p.fishTarget, p.baubleTarget = &image.Point{X: 10}, &image.Point{X: 20}
	done := make(chan error, 1)
	go func() { done <- p.run(ctx) }()
	await := func(want uint64) {
		t.Helper()
		select {
		case got := <-started:
			if got != want {
				t.Fatalf("wrong generation %d, want %d", got, want)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("capture did not start")
		}
	}
	control.toggle()
	await(1)
	control.toggle()
	control.toggle()
	await(3)
	if old := control.captureContext(ctx, 1); !errors.Is(old.Err(), context.Canceled) {
		t.Fatal("stale generation reopened capture")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("stopping did not interrupt the capture")
	}
	if p.fishTarget != nil || p.baubleTarget != nil {
		t.Fatal("resuming after capture cancellation retained old pickup coordinates")
	}
	if calls.Load() != 2 || p.frame.id != 0 || p.metrics.actions != 0 {
		t.Fatal("cancelled capture was used or retried")
	}
}
