package bot

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"os"
	"path/filepath"
	"testing"
	"testing/synctest"
	"time"

	"clicker-heroes-bot/internal/planfile"
)

func TestViewportRecognitionTimingSurvivesRejection(t *testing.T) {
	hud := exportFixture(t, "hero-panel-max.png", 640)
	window := hud.Bounds().Add(image.Pt(20, 40))
	screen := image.NewRGBA(window)
	draw.Draw(screen, window, hud, hud.Bounds().Min, draw.Src)
	blank := image.NewRGBA(window)
	desktop := image.Rect(0, 0, 1280, 720)
	scene := nativeScene{Window: "game", Display: 1, Bounds: window, Desktop: desktop, Pixels: desktop.Size()}
	// With a fixed clock, successful and rejected reads both take zero ticks.
	synctest.Test(t, func(t *testing.T) {
		v := captureSession{windowed: true, epoch: 1}
		var metrics pipelineMetrics
		taken := time.Now()
		for _, cached := range []bool{false, true} {
			if cached {
				shot := v.windowFrame(screen, scene, taken)
				if !shot.verifiedContext() || shot.taken != taken || shot.geometry.ROI != window {
					t.Fatal("HUD did not establish the viewport")
				}
				metrics.recordCapture(0, shot)
			}
			missing := v.windowFrame(blank, scene, taken)
			if missing.reason == "" || !missing.taken.IsZero() ||
				missing.recognized.known || v.geometry != (viewportGeometry{}) || missing.verifiedContext() {
				t.Fatalf("cached=%t: failed recognition retained actionable pixels", cached)
			}
			metrics.recordCapture(0, missing)
		}
		wrongSize := v.windowFrame(hud, scene, taken)
		if wrongSize.reason == "" || wrongSize.contextChecked {
			t.Fatal("inconsistent geometry must be rejected before HUD recognition")
		}
		metrics.recordCapture(0, wrongSize)
		requirePipelineStats(t, metrics.String(), "captures=1 ", "context=count=3 window=3 p50=0s p95=0s", "viewport-unavailable={count=3 ")
	})
}

func TestViewportNativeGuardAndRelease(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var calls int
	base := heroInput{keyTap: func(string) error { calls++; return nil }, keyToggle: func(string, string) error { calls++; return nil }, typeText: func(string) error { calls++; return nil }}
	// Incomplete geometry must fail before any native query or input.
	input := bindViewportInput(ctx, base, viewportGeometry{Scene: nativeScene{Window: "fixture-only"}, ROI: image.Rect(0, 0, 100, 100)})
	for _, action := range []func() error{
		func() error { return input.move(image.Pt(5, 5)) }, func() error { return input.click(image.Pt(5, 5)) },
		func() error { return input.drag(image.Pt(5, 5), image.Pt(10, 10)) }, func() error { return input.keyTap("a") },
		func() error { return input.scroll(image.Pt(5, 5), 1) },
		func() error { return input.keyToggle("q", "down") }, func() error { return input.typeText("1") },
	} {
		if err := action(); !errors.Is(err, errInputContext) {
			t.Fatalf("unknown geometry error=%v", err)
		}
	}
	if calls != 0 {
		t.Fatal("unknown geometry reached native input")
	}
	cancel()
	if err := input.keyToggle("q", "down"); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled input=%v", err)
	}
	if err := input.keyToggle("q", "up"); err != nil || calls != 1 {
		t.Fatal("cancellation suppressed held-key release")
	}
}

func TestViewportHUDAndDecorations(t *testing.T) {
	game := exportFixture(t, "hero-panel-max.png", 1280)
	if _, err := findViewport(game, image.Rect(0, -22, 1280, 720)); err == nil {
		t.Fatal("visible HUD inside a clipped window established a viewport")
	}
	for _, frame := range []image.Rectangle{image.Rect(40, 60, 1320, 780), image.Rect(40, 38, 1320, 780), image.Rect(40, 38, 1320, 802)} {
		desktop := image.NewRGBA(image.Rect(0, 0, 1500, 900))
		draw.Draw(desktop, desktop.Bounds(), image.NewUniform(color.RGBA{30, 30, 30, 255}), image.Point{}, draw.Src)
		roi := image.Rect(40, 60, 1320, 780)
		draw.Draw(desktop, roi, game, game.Bounds().Min, draw.Src)
		got, observed, err := locateViewport(desktop, frame)
		if err != nil || got != roi {
			t.Fatalf("frame=%v viewport=%v want=%v err=%v", frame, got, roi, err)
		}
		crop := compactCrop(desktop, got)
		old, _ := findHeroLevelButton(game)
		fresh, _ := findHeroLevelButton(crop)
		if old != fresh {
			t.Fatalf("hero coordinate shifted: %v vs %v", old, fresh)
		}
		known, err := recognizedGame(crop)
		if err != nil || !known.heroes || observed != known {
			t.Fatalf("crop HUD=%+v observed=%+v err=%v", known, observed, err)
		}
	}
	unknown := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	if _, err := findViewport(unknown, unknown.Bounds()); err == nil {
		t.Fatal("unknown desktop accepted")
	}
	if _, err := findViewport(unknown, image.Rect(10, 10, 11, 710)); err == nil {
		t.Fatal("one-pixel-wide window accepted")
	}
	modal := exportFixture(t, "ancient-quantity.png", 1280)
	if got, err := findViewport(modal, modal.Bounds()); err != nil || got != modal.Bounds() {
		t.Fatal("verified modal failed to establish a recovery viewport", got, err)
	}
}

func TestViewportRecoveryDialogs(t *testing.T) {
	for _, tc := range []struct {
		file string
		step navigationStep
		want image.Point
	}{
		{"ancient-summon-offers.png", navigationSummon, image.Pt(1049, 53)},
		{"transcension-confirm.png", navigationTranscension, image.Pt(816, 540)},
	} {
		t.Run(tc.file, func(t *testing.T) {
			for _, width := range []int{1280, 2560} {
				im := exportFixture(t, tc.file, width)
				c, err := recognizedGame(im)
				if err != nil || !c.known || gameScreenVisible(c) {
					t.Fatalf("unexpected dialog context %+v, %v", c, err)
				}
				p, found, err := navigationControl(gameFrame{image: im, context: c}, tc.step)
				if err != nil || !found {
					t.Fatal("missing cancel control", err)
				}
				roi, err := findViewport(im, im.Bounds())
				if err != nil || roi != im.Bounds() {
					t.Fatalf("width %d: %v, %v", width, roi, err)
				}
				desktop := image.Rect(-1280, -720, 0, 0)
				g := viewportGeometry{Scene: nativeScene{Window: "game", Display: 2, Pixels: im.Bounds().Size(),
					Desktop: desktop, Bounds: desktop}, Capture: im.Bounds(), ROI: roi}
				if got, err := g.point(p); err != nil || got != desktop.Min.Add(tc.want) {
					t.Fatalf("width %d: cancel mapped to %v, %v", width, got, err)
				}
				covered := compactCrop(im, im.Bounds())
				r := image.Rectangle{Min: p, Max: p}.Inset(-width / 20)
				draw.Draw(covered, r, image.NewUniform(color.Black), image.Point{}, draw.Src)
				if _, err := findViewport(covered, covered.Bounds()); err == nil {
					t.Fatal("dialog title alone established a viewport")
				}
			}
		})
	}
}

func TestViewportHUDAt640(t *testing.T) {
	for _, path := range []string{"../../testdata/hero-panel-max.png", "../../testdata/mercenary-collect.png"} {
		im := mercenaryScaled(t, path, 4)
		roi, err := findViewport(im, im.Bounds())
		if err != nil || roi != im.Bounds() {
			t.Fatalf("%s: viewport=%v err=%v", path, roi, err)
		}
		c, err := recognizedGame(im)
		if err != nil || !c.known || c.heroes != (path == "../../testdata/hero-panel-max.png") || c.mercenaries != (path == "../../testdata/mercenary-collect.png") {
			t.Fatalf("%s: context=%+v err=%v", path, c, err)
		}
		for _, size := range []image.Point{{639, 360}, {640, 359}} {
			clipped := compactCrop(im, image.Rectangle{Max: size})
			if _, err := findViewport(clipped, clipped.Bounds()); err == nil {
				t.Fatalf("undersized viewport accepted: %v", size)
			}
		}
		covered := image.NewRGBA(im.Bounds())
		draw.Draw(covered, covered.Bounds(), im, im.Bounds().Min, draw.Src)
		draw.Draw(covered, image.Rect(614, 6, 630, 22), image.NewUniform(color.Black), image.Point{}, draw.Src)
		if viewportContext(covered).known {
			t.Fatal("HUD with missing Settings anchor accepted")
		}
	}
	for _, size := range []image.Point{{639, 360}, {640, 359}, {640, 360}} {
		blank := image.NewRGBA(image.Rectangle{Max: size})
		if _, err := findViewport(blank, blank.Bounds()); err == nil {
			t.Fatalf("unknown viewport accepted: %v", size)
		}
	}
	source := mercenaryScaled(t, "../../testdata/mercenary-revive.png", 4)
	modal := image.NewRGBA(source.Bounds())
	region := image.Rect(160, 120, 480, 230)
	draw.Draw(modal, region, source, region.Min, draw.Src)
	if got, err := findViewport(modal, modal.Bounds()); err != nil || got != modal.Bounds() {
		t.Fatal("verified recovery modal did not establish a viewport", got, err)
	}
}

func TestViewportContextFollowsOnlyTheVerifiedFrame(t *testing.T) {
	hud := exportFixture(t, "hero-panel-max.png", 1280)
	modal := exportFixture(t, "ancient-quantity.png", 1280)
	bounds := hud.Bounds()
	g := viewportGeometry{
		Scene: nativeScene{Window: "game", Display: 1, Bounds: bounds, Desktop: bounds, Pixels: bounds.Size()},
		Epoch: 1, Capture: bounds, ROI: bounds,
	}
	window := "game"
	var shot *viewportImage
	p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) {
		return shot, nil
	}}, pipelineReaders{
		context: func(image.Image) (gameContext, error) {
			t.Fatal("window observation was evaluated twice")
			return gameContext{}, nil
		},
		window: func() string { return window },
	}, pipelineOptions{windowed: true, fishInterval: time.Second})
	now := time.Now()
	capture := func() gameContext {
		t.Helper()
		if err := p.capture(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		now = now.Add(time.Second)
		return p.frame.context
	}
	roi, first, err := locateViewport(hud, bounds)
	if err != nil || roi != bounds || !first.heroes {
		t.Fatalf("HUD discovery failed: %v %+v %v", roi, first, err)
	}
	shot = &viewportImage{Image: hud, geometry: g, recognized: first, contextChecked: true, recognitionTime: time.Millisecond, taken: now}
	if c := capture(); !c.heroes || c.geometry != g || c.window != window || p.frame.at != shot.taken {
		t.Fatalf("lost frame identity: %+v", c)
	}
	old := p.frame
	p.enqueue(gameAction{kind: collectFish, frame: old, point: image.Pt(5, 5)})
	shot = &viewportImage{Image: modal, geometry: g, recognized: viewportContext(modal)}
	if c := capture(); !c.ancientDialog || c.heroes || p.layout == old.layout || len(p.queue) != 0 {
		t.Fatalf("modal retained the previous HUD or pending input: %+v", c)
	}
	window = "other"
	if c := capture(); c.known || c.window != "!outside-game" {
		t.Fatalf("cached classification bypassed foreground check: %+v", c)
	}
	window = "game"
	shot.geometry.ROI = bounds.Inset(1)
	if c := capture(); c.known {
		t.Fatal("accepted a recognition from a different crop")
	}
	shot.geometry, shot.reason = g, "unavailable"
	if c := capture(); c.known {
		t.Fatal("accepted a rejected frame")
	}
}

func TestViewportRelocationInvalidatesPipeline(t *testing.T) {
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{windowed: true, fishInterval: time.Second})
	screen := image.NewRGBA(image.Rect(0, 0, 100, 100))
	g := viewportGeometry{Scene: nativeScene{Window: "game", Display: 1, DPI: 96, Pixels: image.Pt(500, 500),
		Bounds: image.Rect(20, 30, 120, 130), Desktop: image.Rect(0, 0, 500, 500)},
		Capture: image.Rect(0, 0, 500, 500), ROI: image.Rect(20, 30, 120, 130)}
	p.input.capture = func() (image.Image, error) { return &viewportImage{Image: screen, geometry: g}, nil }
	p.readers.window = func() string { return "game" }
	p.readers.context = func(image.Image) (gameContext, error) { return gameContext{known: true, bounds: screen.Bounds()}, nil }
	now := time.Now()
	if err := p.capture(context.Background(), now); err != nil {
		t.Fatal(err)
	}
	old := p.frame
	p.enqueue(gameAction{kind: collectFish, frame: old, point: image.Pt(5, 5)})
	g.Scene.Bounds = g.Scene.Bounds.Add(image.Pt(20, 0))
	g.ROI = g.ROI.Add(image.Pt(20, 0))
	if err := p.capture(context.Background(), now.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if p.layout == old.layout || len(p.queue) != 0 || p.frame.context.geometry != g {
		t.Fatal("same-size movement retained old decisions")
	}
	if err := p.accept(context.Background(), observation{kind: fishAnalysis, frame: old, found: true, point: image.Pt(5, 5)}, now); err != nil {
		t.Fatal(err)
	}
	if p.reads.latest[fishAnalysis].found {
		t.Fatal("stale fish survived movement")
	}
	old = p.frame
	p.enqueue(gameAction{kind: collectFish, frame: old, point: image.Pt(5, 5)})
	g.Scene.DPI = 144
	if err := p.capture(context.Background(), now.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	if p.layout == old.layout || len(p.queue) != 0 || p.frame.context.geometry != g {
		t.Fatal("DPI change retained old decisions")
	}
	// A second native identity check after capture must reject a focus race.
	p.readers.window = func() string { return "other" }
	if err := p.capture(context.Background(), now.Add(3*time.Second)); err != nil {
		t.Fatal(err)
	}
	if p.controls.isPaused() || p.frame.context.known || len(p.queue) != 0 {
		t.Fatal("capture focus race retained input or stopped observation")
	}
}

func TestViewportInputBinding(t *testing.T) {
	g := viewportGeometry{Scene: nativeScene{Window: "game", Display: 1, Pixels: image.Pt(500, 500),
		Desktop: image.Rect(-500, -300, 0, 200), Bounds: image.Rect(-400, -250, -300, -150)},
		Capture: image.Rect(0, 0, 500, 500), ROI: image.Rect(100, 50, 200, 150)}
	f := testPipelineFrame()
	f.context.geometry = g
	for _, tc := range []struct {
		name   string
		action gameAction
	}{
		{"fish", gameAction{kind: collectFish}},
		{"gild", gameAction{kind: collectGilds}},
		{"ascension", gameAction{kind: handleAscension}},
		{"monster", gameAction{kind: clickMonster}},
		{"park", gameAction{kind: parkPointer}},
		{"hero", gameAction{kind: buyHero}},
		{"scroll", gameAction{kind: scrollHeroes}},
		{"mercenary", gameAction{kind: handleMercenary, mercenary: mercenaryCommand{step: selectMercenaryQuest}}},
		{"ancient", gameAction{kind: handleAncient, ancient: ancientCommand{step: openAncientQuantity}}},
		{"quantity", gameAction{kind: selectQuantity}},
		{"skill", gameAction{kind: castSkill, key: 1}},
		{"progression", gameAction{kind: enableProgression}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls int
			base := heroInput{click: func(image.Point) error { t.Fatal("unbound click"); return nil }, move: func(image.Point) error { t.Fatal("unbound move"); return nil }, keyTap: func(string) error { t.Fatal("unbound key"); return nil }}
			base.bind = func(bound viewportGeometry) heroInput {
				if bound != g {
					t.Fatal("input bound to a different frame")
				}
				pointer := func(point image.Point) error {
					got, err := bound.point(point)
					if err != nil || !got.In(g.Scene.Desktop) {
						t.Fatalf("translation=%v err=%v", got, err)
					}
					calls++
					return nil
				}
				return heroInput{click: pointer, move: pointer, monsterClick: pointer, drag: func(from, to image.Point) error {
					if err := pointer(from); err != nil {
						return err
					}
					return pointer(to)
				}, keyTap: func(string) error { calls++; return nil }, keyToggle: func(string, string) error { calls++; return nil }}
			}
			p := newGamePipeline(&pauseControl{}, base, pipelineReaders{}, pipelineOptions{windowed: true})
			p.frame = f
			a := tc.action
			a.frame = f
			a.point = image.Pt(5, 10)
			a.target = image.Pt(20, 30)
			acted, err := p.execute(context.Background(), a)
			if !acted || err != nil || calls == 0 {
				t.Fatalf("acted=%t calls=%d err=%v", acted, calls, err)
			}
		})
	}
	// Export focus restoration is the sole action allowed without captured game geometry.
	var focused bool
	p := newGamePipeline(&pauseControl{}, heroInput{bind: func(viewportGeometry) heroInput { t.Fatal("bound outside-game focus restoration"); return heroInput{} }, focus: func(string) error { focused = true; return nil }}, pipelineReaders{}, pipelineOptions{windowed: true})
	if acted, err := p.execute(context.Background(), gameAction{kind: handleExport, frame: f, export: &exportCommand{step: exportRestoreGame}}); !acted || err != nil || !focused {
		t.Fatalf("focus restore acted=%t err=%v", acted, err)
	}
}

// nativeWindowFrame loads a private, unmodified macOS window capture, including its title bar.
func nativeWindowFrame(t *testing.T, name string) image.Image {
	t.Helper()
	dir := os.Getenv("CH_SCREEN_DIR")
	if dir == "" {
		t.Skip("set CH_SCREEN_DIR to replay local macOS window captures")
	}
	screen, err := planfile.ReadScreenshot(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	return screen
}

func TestNativeWindowFrames(t *testing.T) {
	for _, name := range []string{"heroes", "heroes-bottom", "mercenaries", "mercenaries-bottom", "shop", "timelapse-durations", "startup", "game-entered"} {
		t.Run(name, func(t *testing.T) {
			im := nativeWindowFrame(t, name)
			roi, err := findViewport(im, im.Bounds())
			if name == "startup" {
				if err == nil {
					t.Errorf("start screen recognized as playable: %v", roi)
				}
				return
			}
			if err != nil || roi != image.Rect(0, 54, 2774, 1614) {
				t.Errorf("client area %v: %v", roi, err)
			}
		})
	}
}

func TestViewportWithTitleAndLetterbox(t *testing.T) {
	desktop := image.NewRGBA(image.Rect(0, 0, 1450, 900))
	window := image.Rect(50, 40, 1330, 838)
	roi := image.Rect(50, 90, 1330, 810)
	draw.Draw(desktop, window, image.NewUniform(color.RGBA{230, 50, 245, 255}), image.Point{}, draw.Src)
	draw.Draw(desktop, image.Rect(50, 40, 1330, 62), image.Black, image.Point{}, draw.Src)
	if _, err := findViewport(desktop, window); err == nil {
		t.Fatal("unverified plain bands established a viewport")
	}
	for _, name := range []string{"right-shifted", "panel", "reward", ""} {
		s := clickmasScreen(t, name, 1280)
		draw.Draw(desktop, roi, s, s.Bounds().Min, draw.Src)
		if got, err := findViewport(desktop, window); err != nil || got != roi {
			t.Errorf("%s: got %v want %v err %v", name, got, roi, err)
		}
	}
}
