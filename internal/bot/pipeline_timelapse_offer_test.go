package bot

import (
	"errors"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"testing"
	"time"

	"clicker-heroes-bot/internal/timelapse"
	"clicker-heroes-bot/internal/vision"
)

func TestTimelapseOfferNativeReplay(t *testing.T) {
	dir := os.Getenv("CH_OFFER_SCREEN_DIR")
	if dir == "" {
		t.Skip("set CH_OFFER_SCREEN_DIR to replay local Timelapse shop captures")
	}
	requireAncientOCR(t)
	now := time.Now()
	var screen image.Image
	var clicks []image.Point
	tl := &timelapseRun{jobs: make(chan analysisJob, 1)}
	p := newGamePipeline(&pauseControl{}, heroInput{
		capture: func() (image.Image, error) { return screen, nil },
		click:   func(point image.Point) error { clicks = append(clicks, point); return nil },
	}, pipelineReaders{context: recognizedGame, window: func() string { return "game" }}, pipelineOptions{timelapse: tl, fishInterval: time.Second})
	load := func(name string) {
		t.Helper()
		raw, err := readPreviewScreenshot(filepath.Join(dir, name+".png"))
		if err != nil {
			t.Fatal(err)
		}
		roi, err := findViewport(raw, raw.Bounds())
		if err != nil {
			t.Fatal(err)
		}
		screen = compactCrop(raw, roi)
		now = time.Now()
		if err := p.capture(t.Context(), now, mercenaryRecoveryJobs()); err != nil {
			t.Fatal(err)
		}
	}
	submit := func(want actionKind, r image.Rectangle) {
		t.Helper()
		p.plan(now)
		a, ok := p.nextAction(now)
		if !ok || a.kind != want || !a.point.In(vision.Rect(screen, r)) {
			t.Fatalf("expected %d in %v, got %+v (queued %t)", want, r, a, ok)
		}
		if acted, err := p.execute(t.Context(), a); err != nil || !acted {
			t.Fatalf("input refused %t %v", acted, err)
		}
		p.actionCompleted(actionResult{action: a, acted: true}, now)
		p.settleUntil = time.Time{}
		p.navigation.nextAction = time.Time{}
	}
	accept := func() observation {
		t.Helper()
		select {
		case job := <-tl.jobs:
			out := p.analyze(t.Context(), timelapseAnalysis, job)
			if out.err != nil {
				t.Fatal(out.err)
			}
			if err := p.accept(t.Context(), out, time.Now()); err != nil {
				t.Fatal(err)
			}
			return out
		default:
			t.Fatal("visit failed to schedule OCR")
			return observation{}
		}
	}
	load("offer-before")
	wallet := rubyBudgetState("1/1", 2109)
	wallet.Rubies, wallet.AutoClickers = 5679, 3
	row := timelapse.Row{Hours: 8, StartZone: 2109, Zone: 23000, Rubies: 100}
	tl.check = &timelapseCheck{source: p.frame, wallet: wallet, exportedAt: now, deadline: now.Add(30 * time.Second),
		visit: &timelapseOfferVisit{preview: &timelapsePreview{Strategy: timelapse.Strategy{State: wallet}}, row: row, free: 3}}
	load("offer-before")
	accept()
	submit(inspectTimelapseOffer, image.Rect(891, 651, 1028, 686))
	load("offer-shop")
	covered := p.frame
	modified := compactCrop(covered.image, covered.image.Bounds())
	marker := vision.Rect(modified, image.Rect(351, 389, 371, 404))
	draw.Draw(modified, marker, image.NewUniform(color.RGBA{R: 86, G: 218, B: 38, A: 255}), image.Point{}, draw.Src)
	covered.image = modified
	if _, ok := timelapseOfferPoint(covered, openTimelapseChooser); ok {
		t.Fatal("accepted a Timelapse button with no free-entry marker")
	}
	submit(inspectTimelapseOffer, image.Rect(218, 383, 423, 420))
	load("offer-durations")
	if out := accept(); out.rubyShop.Rubies != 5679 || out.rubyShop.TimelapsePrices[8] != 100 {
		t.Fatal("wrong wallet or price", out.rubyShop)
	}
	submit(navigateGame, image.Rect(927, 51, 951, 75))
	load("offer-shop-restored")
	submit(navigateGame, image.Rect(1153, 36, 1177, 60))
	load("offer-return")
	if tl.check != nil || !gameScreenVisible(p.frame.context) || len(clicks) != 4 || p.export.requested || p.controls.isPaused() {
		t.Fatal("shop visit did not return to ordinary play", clicks)
	}
}

func TestTimelapseOfferRefusesStaleAndPaidTargets(t *testing.T) {
	now := time.Now()
	hud := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	button, err := vision.Template("ui/ruby-shop-entry.png")
	if err != nil {
		t.Fatal(err)
	}
	draw.Draw(hud, image.Rect(891, 651, 1028, 686), button, button.Bounds().Min, draw.Src)
	base := gameFrame{id: 10, at: now, image: hud, context: gameContext{known: true, heroes: true, window: "game", bounds: hud.Bounds()}}
	point, ok := timelapseOfferPoint(base, openRubyShop)
	if !ok {
		t.Fatal("test Shop entry unavailable")
	}
	for _, name := range []string{"changed HUD", "wrong target", "expired", "F8", "movement", "missing entry"} {
		t.Run(name, func(t *testing.T) {
			c := &timelapseCheck{source: base, deadline: now.Add(time.Minute),
				visit: &timelapseOfferVisit{preview: &timelapsePreview{}, step: openRubyShop, zoneFrame: base}}
			opt := &timelapseRun{check: c}
			p := newGamePipeline(&pauseControl{}, heroInput{click: func(point image.Point) error { t.Fatalf("clicked %v", point); return nil }}, pipelineReaders{}, pipelineOptions{timelapse: opt})
			p.frame = base
			a := gameAction{kind: inspectTimelapseOffer, frame: base, point: point, offer: openRubyShop}
			switch name {
			case "changed HUD":
				p.frame.context.window = "!outside-game"
			case "wrong target":
				a.point = image.Pt(760, 240)
			case "expired":
				c.deadline = now.Add(-time.Second)
			case "F8":
				p.reset(1)
			case "movement":
				changed := image.NewRGBA(hud.Bounds())
				draw.Draw(changed, changed.Bounds(), hud, image.Point{}, draw.Src)
				draw.Draw(changed, image.Rect(925, 95, 948, 105), image.White, image.Point{}, draw.Src)
				p.frame.image = changed
			case "missing entry":
				p.frame.image = image.NewRGBA(hud.Bounds())
			}
			if p.timelapseOfferActionCurrent(a, now) {
				t.Fatal("accepted invalid shop action")
			}
			if acted, err := p.execute(t.Context(), a); acted || err != nil {
				t.Fatalf("stale dispatch %t %v", acted, err)
			}
		})
	}
}

func TestTimelapseOfferExportIsIsolated(t *testing.T) {
	now := time.Now()
	f := testPipelineFrame()
	f.at = now
	f.context.heroes, f.context.window = true, "game"
	opt := &timelapseRun{jobs: make(chan analysisJob, 1), nextOfferExport: now, lastOfferZone: 40}
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{timelapse: opt, export: &saveExportOptions{}})
	p.export.requested = false
	p.frame, p.layout, p.generation = f, f.layout, f.generation
	p.state[progressionAnalysis] = observation{frame: f, progression: progressionState{Zone: 41}}
	if !p.planTimelapseOfferExport(now) || !p.export.offerOnly || !p.export.requested || p.export.reason == "" {
		t.Fatal("fresh proposal did not request a scoped export")
	}
	p.exportFailed(errors.New("simulated failure"))
	if p.export.requested || p.controls.isPaused() || p.planTimelapseOfferExport(now) {
		t.Fatal("failed optional export blocked or retried immediately")
	}
	p.export = saveExporter{offerOnly: true, active: true, step: exportReadFile, window: "game", jobFrame: f.id, requested: true}
	if err := p.accept(t.Context(), observation{kind: exportAnalysis, frame: f, export: exportResult{at: now, forecast: &timelapseSource{
		wallet: rubyBudgetState("1/1", 41), data: []byte("synthetic"), saveHash: "hash",
	}}}, now); err != nil {
		t.Fatal(err)
	}
	if opt.check == nil || len(opt.jobs) != 1 || p.ancient.plan != nil || p.export.requested || p.startup != noStartup || p.save.result.forecast != nil {
		t.Fatal("offer-only export leaked into normal gameplay")
	}
}
