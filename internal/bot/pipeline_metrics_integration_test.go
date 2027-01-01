package bot

import (
	"context"
	"errors"
	"image"
	"math"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"clicker-heroes-bot/internal/ocr"
	"clicker-heroes-bot/internal/timing"
	"clicker-heroes-bot/internal/vision"
	"clicker-heroes-bot/internal/windowcapture"
)

func requirePipelineStats(t *testing.T, report string, fields ...string) {
	t.Helper()
	for _, field := range fields {
		if !strings.Contains(report, field) {
			t.Fatalf("missing %q in %s", field, report)
		}
	}
}

func TestPipelineStatsOptional(t *testing.T) {
	for _, mode := range []string{"off", "on"} {
		t.Run(mode, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				args := []string{"-mode", "run", "-fish-interval=450ms", "-ocr-timeout=7s"}
				if mode == "on" {
					args = append(args, "-stats")
				}
				cmd, err := parseTestCommand(args...)
				if err != nil {
					t.Fatal(err)
				}
				ctx := withOCR(t.Context(), ocr.Engine{Timeout: cmd.ocrTimeout})
				ctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond)
				defer cancel()
				f := testPipelineFrame()
				target := image.Pt(20, 30)
				var clicked image.Point
				p := newGamePipeline(&pauseControl{}, heroInput{
					capture: func() (image.Image, error) { return f.image, nil },
					click:   func(pt image.Point) error { clicked = pt; time.Sleep(70 * time.Millisecond); return nil },
				}, pipelineReaders{
					context: func(image.Image) (gameContext, error) { return f.context, nil },
					pickups: func(image.Image, vision.FishScan) (vision.Pickups, error) {
						time.Sleep(45 * time.Millisecond)
						return vision.Pickups{Fish: &target}, nil
					},
				}, cmd.run)
				if err := p.run(ctx); err != nil {
					t.Fatal(err)
				}
				if p.actions != 1 || clicked != target || p.fishTarget != nil || p.frame.id != 1 {
					t.Fatalf("actions=%d click=%v pending=%v frame=%d", p.actions, clicked, p.fishTarget, p.frame.id)
				}
				// Timelapse uses the rate even when the report is off.
				for i := 0; i <= 2; i++ {
					f.at = time.Unix(int64(30*i), 0)
					p.acceptProgressionRead(observation{kind: progressionAnalysis, frame: f, progression: progressionState{Known: true, Enabled: true, Zone: 10 + i}}, f.at)
				}
				if got := p.returnRate.zonesPerHour(); got != 120 {
					t.Fatalf("observed rate=%v", got)
				}
				if mode == "off" {
					if p.metrics != nil {
						t.Fatal("allocated optional measurements without -stats")
					}
					return
				}
				requirePipelineStats(t, p.statsSummary(ctx), "windowed=false fish-interval=450ms ocr-timeout=7s",
					"active-zones-per-hour=120.0", "actions=1 input=70ms", "fish=1/45ms",
					"fish-frame-to-input={count=1 window=1 p50=115ms")
			})
		})
	}
}

func TestPipelineStatsFishWithoutSIFT(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hasColor := false
		p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{
			pickups: func(_ image.Image, scan vision.FishScan) (vision.Pickups, error) {
				if scan == vision.ColorFilteredFishScan && !hasColor {
					time.Sleep(10 * time.Millisecond)
					return vision.Pickups{SIFTSkipped: true}, nil
				}
				time.Sleep(100 * time.Millisecond)
				return vision.Pickups{}, nil
			},
		}, pipelineOptions{stats: true})
		job := analysisJob{frame: testPipelineFrame()}
		p.analyze(t.Context(), fishAnalysis, job)
		job.fishScan = vision.ColorFilteredFishScan
		job.nextFullFish = time.Now().Add(time.Second)
		p.analyze(t.Context(), fishAnalysis, job)
		hasColor = true
		p.analyze(t.Context(), fishAnalysis, job)
		// A job that reaches the worker at the deadline must run full SIFT
		// even on a frame without a color cue.
		hasColor = false
		time.Sleep(time.Until(job.nextFullFish))
		if out := p.analyze(t.Context(), fishAnalysis, job); out.siftSkipped {
			t.Fatal("late pickup job kept permission to skip SIFT")
		}
		requirePipelineStats(t, p.metrics.String(), "fish=4/310ms",
			"fish-without-sift={count=1 window=1 p50=10ms p95=10ms total=10ms}")
	})
}

func TestPipelineStatsInputWorker(t *testing.T) {
	for _, scenario := range []string{"delayed acknowledgement", "F8", "stop"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				p := newGamePipeline(&pauseControl{}, heroInput{
					click: func(image.Point) error { time.Sleep(70 * time.Millisecond); return nil },
				}, pipelineReaders{}, pipelineOptions{stats: true})
				frame := testPipelineFrame()
				p.frame, p.layout = frame, frame.layout
				p.observePickups(observation{frame: frame, found: true, point: image.Pt(10, 20)})
				// The click uses a new frame after a modal hid the original fish.
				time.Sleep(time.Second)
				p.frame.id++
				p.frame.at = time.Now()
				a, ok := p.nextAction(time.Now())
				if !ok || a.kind != collectFish || a.bauble {
					t.Fatal("expected a fish")
				}
				actions, results := make(chan gameAction), make(chan actionResult)
				go p.runInput(ctx, actions, results)
				time.Sleep(40 * time.Millisecond)
				actions <- a
				// Hold the receipt until well after the click has completed.
				time.Sleep(900 * time.Millisecond)
				if scenario == "stop" {
					cancel()
					synctest.Wait()
				} else {
					if scenario == "F8" {
						p.controls.toggle()
					}
					done := <-results
					p.acknowledgeInput(ctx, done, time.Now())
				}
				accepted := !p.settleUntil.IsZero()
				if p.actions != 1 || accepted != (scenario == "delayed acknowledgement") {
					t.Fatal("receipt changed a revoked planner or failed to settle")
				}
				requirePipelineStats(t, p.metrics.String(),
					"actions=1 input=70ms queue=40ms",
					"action-queue=count=1 window=1 p50=40ms p95=40ms",
					"fish-frame-to-input={count=1 window=1 p50=1.11s p95=1.11s}")
			})
		})
	}
}

func TestPipelineStatsAnalyzerDelivery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{
			pickups: func(image.Image, vision.FishScan) (vision.Pickups, error) {
				time.Sleep(75 * time.Millisecond)
				return vision.Pickups{}, nil
			},
		}, pipelineOptions{stats: true})
		p.frame = testPipelineFrame()
		jobs := p.reads.jobs[fishAnalysis]
		replaceJob(jobs, analysisJob{frame: p.frame})
		time.Sleep(10 * time.Millisecond)
		results := make(chan observation)
		go p.analyzeFrames(ctx, fishAnalysis, jobs, results)
		time.Sleep(215 * time.Millisecond)
		out := <-results
		// A run may stop here. Completed work must still match its percentiles.
		requirePipelineStats(t, p.metrics.String(), "fish=1/75ms", "fish-time=count=1 window=1 p50=75ms")
		if err := p.accept(ctx, out, time.Now()); err != nil {
			t.Fatal(err)
		}
		requirePipelineStats(t, p.metrics.String(), "fish=1/75ms", "analyzer-queue=count=1 window=1 p50=10ms",
			"result-wait=count=1 window=1 p50=140ms")
	})
}

func TestPipelineStatsCaptureOutcomes(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		var shot image.Image
		var failure error
		p := newGamePipeline(&pauseControl{}, heroInput{
			capture: func() (image.Image, error) {
				time.Sleep(50 * time.Millisecond)
				return shot, failure
			},
		}, pipelineReaders{
			context: func(img image.Image) (gameContext, error) {
				return gameContext{known: true, bounds: img.Bounds()}, nil
			},
		}, pipelineOptions{fishInterval: time.Second, stats: true})
		capture := func(img image.Image, err error) {
			t.Helper()
			shot, failure = img, err
			want := err
			if errors.Is(err, windowcapture.ErrNoFreshFrame) {
				want = nil
			}
			if got := p.capture(t.Context(), time.Now()); !errors.Is(got, want) {
				t.Fatalf("capture returned %v for %v", got, err)
			}
		}
		capture(nil, windowcapture.ErrNoFreshFrame)
		capture(nil, errors.New("reader disconnected"))
		start := time.Now()
		capture(image.NewRGBA(image.Rect(0, 0, 1280, 720)), nil)
		if !p.frame.at.Equal(start) || p.metrics.sourceAge.Snapshot().Count != 0 {
			t.Fatal("a frame without a native timestamp must use capture start without reporting a source age")
		}
		placeholder := &viewportImage{Image: image.NewRGBA(image.Rect(0, 0, 1, 1)), reason: "fixture unavailable"}
		capture(placeholder, nil)
		requirePipelineStats(t, p.metrics.String(), "captures=1 capture=50ms", "stream-idle={count=1",
			"capture-error={count=1", "viewport-unavailable={count=1", "resolution=1280x720 resizes=0")
		// Native recognition ran during the capture call. Its cost belongs
		// to context once, while source age starts at the native timestamp.
		bounds := image.Rect(0, 0, 800, 450)
		window := "private-window-name"
		p.readers.window = func() string { t.Fatal("repeated focus lookup"); return "" }
		native := &viewportImage{Image: image.NewRGBA(bounds), focus: &window,
			recognized: gameContext{known: true, bounds: bounds}, contextChecked: true, recognitionTime: 15 * time.Millisecond,
			taken: time.Now().Add(-30 * time.Millisecond)}
		capture(native, nil)
		p.readers.window = nil
		placeholder.contextChecked, placeholder.recognitionTime = true, 25*time.Millisecond
		capture(placeholder, nil)
		report := p.statsSummary(t.Context())
		requirePipelineStats(t, report, "captures=2 capture=85ms", "context=count=3 window=3 p50=15ms p95=25ms",
			"viewport-unavailable={count=2 window=2 p50=25ms p95=50ms}",
			"source-age={count=1 window=1 p50=80ms", "resolution=800x450 resizes=1", "ocr-timeout="+ocr.DefaultTimeout.String())
		if strings.Contains(report, window) || strings.Contains(report, placeholder.reason) {
			t.Fatal("run summary included window identity or native diagnostics")
		}
	})
}

func TestWaitReasonPrecedence(t *testing.T) {
	now := time.Unix(100, 0)
	p := gamePipeline{settleUntil: now.Add(time.Second)}
	if got := p.waitReason(now); got != waitSettling {
		t.Fatalf("settling reason = %d", got)
	}
	p.settleUntil = time.Time{}
	if got := p.waitReason(now); got != waitUnknownContext {
		t.Fatalf("unknown context reason = %d", got)
	}
	p.frame.context.known = true
	p.frame.context.questDialog = true
	if got := p.waitReason(now); got != waitCoveringModal {
		t.Fatalf("covering dialog reason = %d", got)
	}
	p.frame.context.questDialog = false
	p.frame.context.overlayClose = image.Pt(20, 30)
	if got := p.waitReason(now); got != waitCoveringModal {
		t.Fatalf("overlay reason = %d", got)
	}
	p.frame.context.overlayClose = image.Point{}
	p.hero.pending = &heroAttempt{}
	if got := p.waitReason(now); got != waitAwaitingConfirmation {
		t.Fatalf("hero confirmation reason = %d", got)
	}
	p.hero.pending = nil
	if got := p.waitReason(now); got != waitNoDueAction {
		t.Fatalf("idle reason = %d", got)
	}
}

func TestReplaceJobRefreshesQueueTimestamp(t *testing.T) {
	jobs := make(chan analysisJob, 1)
	stale := analysisJob{frame: gameFrame{id: 1}, queuedAt: time.Now().Add(-time.Hour)}
	jobs <- stale
	before := time.Now()
	replaceJob(jobs, analysisJob{frame: gameFrame{id: 2}})
	second := <-jobs
	if second.frame.id != 2 || second.queuedAt.Before(before) {
		t.Fatalf("replacement did not refresh queue timestamp: %+v", second)
	}
}

func TestOCRTimingCollector(t *testing.T) {
	requireOCR(t)
	var wait, execution timing.Samples
	ctx := withTimingCollector(context.Background(), &wait, &execution)
	gold, err := readHeroGold(ctx, loadTestImage(t, "../../testdata/no-fish-game-screen.jpg"))
	if err != nil || math.Abs(gold-71.1000258) > 0.001 {
		t.Fatalf("gold=%v error=%v", gold, err)
	}
	if wait.Snapshot().Count == 0 || execution.Snapshot().Count == 0 {
		t.Fatalf("OCR timing samples missing: wait=%+v execution=%+v", wait.Snapshot(), execution.Snapshot())
	}
}

func TestActiveRateExcludesGapsAndResets(t *testing.T) {
	var r activeReturnRate
	observe := func(seconds int64, zone int) {
		r.observe(progressionState{Known: true, Enabled: true, Zone: zone, observedAt: time.Unix(seconds, 0)})
	}
	observe(0, 100)
	observe(20, 120)
	observe(30, 0) // Mode-only read.
	observe(40, 140)
	observe(39, 180) // Stale.
	if r.summary() != "" {
		t.Fatal("short sample produced a forecast input")
	}
	observe(100, 300)
	observe(101, 1)
	observe(121, 21)
	r.breakSegment()
	observe(125, 40)
	r.observe(progressionState{Known: true})
	observe(135, 60)
	if got := r.summary(); got != "active-zones-per-hour=3600.0 (60 zones in 1m0s)" {
		t.Fatalf("unexpected return rate %q", got)
	}
}

func TestHeroResponseMeasuresSourceFrameThroughInput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		p := newGamePipeline(&pauseControl{}, heroInput{
			click: func(image.Point) error { time.Sleep(400 * time.Millisecond); return nil },
			move:  func(image.Point) error { time.Sleep(100 * time.Millisecond); return nil },
		}, pipelineReaders{}, pipelineOptions{stats: true})
		p.frame = testPipelineFrame()
		actions, results := make(chan gameAction), make(chan actionResult)
		go p.runInput(ctx, actions, results)
		time.Sleep(time.Second)
		a := gameAction{kind: buyHero, frame: p.frame, queuedAt: time.Now()}
		actions <- a
		if got := <-results; !got.acted || got.err != nil {
			t.Fatal("hero input failed", got.err)
		}
		p.controls.toggle()
		actions <- a
		if got := <-results; got.acted || got.err != nil {
			t.Fatal("stale input reached the game", got.err)
		}
		requirePipelineStats(t, p.metrics.String(), "actions=1 input=500ms", "action-queue=count=2",
			"hero-buy-frame-to-input={count=1 window=1 p50=1.5s")
	})
}
