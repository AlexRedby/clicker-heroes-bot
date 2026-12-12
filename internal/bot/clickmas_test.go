package bot

import (
	"context"
	"image"
	"image/draw"
	"testing"
	"time"

	"clicker-heroes-bot/internal/vision"

	xdraw "golang.org/x/image/draw"
)

func TestClickmasPresentArtwork(t *testing.T) {
	right := loadTestImage(t, "../../testdata/clickmas-right.png")
	panel := loadTestImage(t, "../../testdata/clickmas-panel.png")
	for _, w := range []int{640, 1280, 1920, 2560, 2774} {
		img := image.NewRGBA(image.Rect(0, 0, w, w*9/16))
		place := func(src image.Image, region image.Rectangle) {
			xdraw.CatmullRom.Scale(img, vision.Rect(img, region), src, src.Bounds(), draw.Src, nil)
		}
		place(right, image.Rect(1180, 437, 1280, 570))
		frame := gameFrame{image: img, context: gameContext{known: true, bounds: img.Bounds()}}
		if !clickmasPresentVisible(frame) {
			t.Errorf("width %d: missed the present on the HUD", w)
		}
		frame.context.saveMenu = true
		if clickmasPresentVisible(frame) {
			t.Error("gift behind menu was actionable")
		}
		place(panel, image.Rect(278, 124, 1002, 596))
		c, err := recognizedGame(img)
		if err != nil || !c.known || c.modal != clickmasPresentModal || gameScreenVisible(c) {
			t.Errorf("width %d: missed the Clickmas dialog", w)
		}
		for _, missing := range []image.Rectangle{image.Rect(600, 164, 851, 216), image.Rect(550, 265, 735, 445)} {
			place(panel, image.Rect(278, 124, 1002, 596))
			draw.Draw(img, vision.Rect(img, missing), image.White, image.Point{}, draw.Src)
			partial, err := recognizedGame(img)
			if err != nil || partial.known || partial.modal != unknownGiftModal {
				t.Errorf("width %d: partial Clickmas dialog routed to %v", w, partial.modal)
			}
		}
	}
	for _, name := range []string{"gild-hud.png", "gild-chest.png", "gild-reward.png", "save-menu.png", "fish-over-scrollbar.png"} {
		img := loadTestImage(t, "../../testdata/"+name)
		if c, err := recognizedGame(img); err != nil || clickmasPresentVisible(gameFrame{image: img, context: gameContext{known: true}}) || c.modal == clickmasPresentModal {
			t.Errorf("%s matched Clickmas", name)
		}
	}
}

func clickmasScreen(t *testing.T, name string, width int) image.Image {
	t.Helper()
	hud := exportFixture(t, "gild-hud.png", width)
	img := compactCrop(hud, hud.Bounds())
	region := map[string]image.Rectangle{
		"right":         image.Rect(1180, 437, 1280, 570),
		"right-shifted": image.Rect(1180, 437, 1280, 570),
		"panel":         image.Rect(278, 124, 1002, 596),
		"reward":        image.Rect(278, 100, 1022, 596),
	}[name]
	if !region.Empty() {
		src := loadTestImage(t, "../../testdata/clickmas-"+name+".png")
		xdraw.CatmullRom.Scale(img, vision.Rect(img, region), src, src.Bounds(), draw.Src, nil)
	}
	return img
}

func TestClickmasPresentsAfterTree(t *testing.T) {
	ctx := context.Background()
	var screen image.Image
	var hits []image.Point
	now := time.Now()
	p := newGamePipeline(&pauseControl{}, heroInput{
		capture: func() (image.Image, error) { return screen, nil },
		click:   func(pt image.Point) error { hits = append(hits, pt); return nil },
	}, pipelineReaders{context: recognizedGame}, pipelineOptions{fishInterval: time.Second})
	jobs := make([]chan analysisJob, analysisCount)
	for i := range jobs {
		jobs[i] = make(chan analysisJob, 1)
	}
	frame := func(name string, wait time.Duration) (gameAction, bool) {
		t.Helper()
		now = now.Add(wait)
		screen = clickmasScreen(t, name, 1280)
		if err := p.capture(ctx, now, jobs); err != nil {
			t.Fatal(err)
		}
		p.plan(now)
		return p.nextAction(now)
	}
	submit := func(a gameAction, want image.Point) {
		t.Helper()
		acted, err := p.execute(ctx, a)
		if err != nil || !acted || len(hits) == 0 || hits[len(hits)-1] != want {
			t.Fatalf("expected click %v, got %v, acted=%t err=%v", want, hits, acted, err)
		}
		p.actionCompleted(actionResult{action: a, acted: true}, now)
	}
	if _, ok := frame("", time.Second); ok || !p.presents.nextCheck.After(now) {
		t.Fatal("empty HUD triggered a gift action or continuous polling")
	}
	p.treeActive = true
	p.bauble.lastClickAt = now.Add(-16 * time.Second)
	if a, ok := frame("", time.Second); ok {
		t.Fatalf("clicked before the present appeared kind=%v pt=%v tree=%v", a.kind, a.point, p.treeActive)
	}
	a, ok := frame("right-shifted", time.Second)
	if !ok || a.kind != collectPresents {
		t.Fatal("missed delayed present after tree")
	}
	submit(a, image.Pt(1238, 501))
	if _, ok := frame("right", time.Second); ok {
		t.Fatal("repeated click during transition")
	}
	if acted, _ := p.execute(ctx, a); acted {
		t.Fatal("replayed stale icon click")
	}
	a, ok = frame("right", 2*time.Second)
	if !ok || a.kind != collectPresents {
		t.Fatal("missed icon click never retried")
	}
	submit(a, image.Pt(1238, 501))
	target := image.Pt(10, 10)
	p.fishTarget = &target
	a, ok = frame("panel", time.Second)
	if !ok || a.kind != collectPresents {
		t.Fatal("covered fish took priority over present")
	}
	if acted, _ := p.execute(ctx, gameAction{kind: collectGilds, frame: p.frame}); acted {
		t.Fatal("gild action reached Clickmas")
	}
	p.controls.toggle()
	if acted, _ := p.execute(ctx, a); acted {
		t.Fatal("clicked while paused")
	}
	p.controls.toggle()
	p.reset(p.controls.snapshot())
	if acted, _ := p.execute(ctx, a); acted {
		t.Fatal("replayed stale dialog click after F8")
	}
	a, ok = frame("panel", time.Second)
	if !ok || a.kind != collectPresents {
		t.Fatal("could not resume in the dialog")
	}
	p.options.timelapse = &timelapseRun{check: &timelapseCheck{waitingForPool: true}}
	p.clickers.reserveIdle = true
	p.save.relicAlertHandled = true
	p.ascension.relicsChecked = true
	submit(a, image.Pt(640, 372))
	if !p.save.rewardDirty || !p.save.relicsDirty || p.save.relicAlertHandled || p.ascension.relicsChecked || p.clickers.reserveIdle || p.options.timelapse.check != nil {
		t.Fatal("opening retained stale reward, inventory or wallet state")
	}
	if _, ok := frame("panel", time.Second); ok {
		t.Fatal("retried while waiting for reward")
	}
	a, ok = frame("reward", time.Second)
	if !ok || a.kind != navigateGame || a.navigation != navigationOverlay {
		t.Fatalf("missing reward close action, kind=%v step=%v", a.kind, a.navigation)
	}
	submit(a, image.Pt(994, 128))
	a, ok = frame("", time.Second)
	if !ok || a.kind != collectFish || a.point != target {
		t.Fatal("pending fish did not resume after closing the dialog")
	}
	if p.gild.active || !p.gildRefreshDue.IsZero() || p.export.requested || len(hits) != 4 {
		t.Fatal("Clickmas affected gilds, requested an export or clicked extra controls")
	}
	p.fishTarget = nil
	if _, ok := frame("", time.Minute); ok {
		t.Fatal("clicked again without a gift")
	}
}

func TestClickmasRewardAndRightIcon(t *testing.T) {
	for _, w := range []int{640, 1280, 1920, 2560} {
		right := clickmasScreen(t, "right-shifted", w)
		c, err := recognizedGame(right)
		if err != nil || !clickmasPresentVisible(gameFrame{image: right, context: c}) {
			t.Errorf("width %d: missed rocking present", w)
		}
		reward := clickmasScreen(t, "reward", w)
		c, err = recognizedGame(reward)
		if err != nil || !c.overlayOpen() || c.modal != noGiftModal || gameScreenVisible(c) {
			_, active := activeClosePoint(reward, 994, 128)
			_, opened, _ := vision.FindControl(reward, image.Rect(660, 169, 865, 216), image.Pt(100, 30), "clickmas/opened.png")
			t.Errorf("width %d: reward not isolated x=%t opened=%t c=%+v", w, active, opened, c)
		}
		for _, missing := range []image.Rectangle{image.Rect(640, 170, 881, 219), image.Rect(962, 90, 1030, 162)} {
			covered := compactCrop(reward, reward.Bounds())
			draw.Draw(covered, vision.Rect(covered, missing), image.White, image.Point{}, draw.Src)
			if _, ok := overlayClosePoint(covered); ok {
				t.Error("partial reward accepted")
			}
		}
	}
}

func TestClickmasDoesNotInterruptBusyHUD(t *testing.T) {
	hud := clickmasScreen(t, "right", 1280)
	c, err := recognizedGame(hud)
	if err != nil || !gameScreenVisible(c) {
		t.Fatal("invalid fixture", err)
	}
	now := time.Now()
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{})
	p.frame = gameFrame{id: 1, context: c, image: hud, at: now}
	p.mercenary.active = true
	if p.planPresents(now) {
		t.Fatal("opened during mercenary visit")
	}
	p.mercenary.active = false
	p.export.requested = true
	if p.planPresents(now) {
		t.Fatal("opened during export")
	}
	p.export.requested = false
	p.fishTarget = &image.Point{X: 82, Y: 90}
	p.plan(now)
	if a, ok := p.nextAction(now); !ok || a.kind != collectFish {
		t.Fatal("fish did not take priority on the HUD")
	}
}
