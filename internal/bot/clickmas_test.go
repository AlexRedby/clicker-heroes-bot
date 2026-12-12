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

func TestClickmasPresentsAfterTree(t *testing.T) {
	now := time.Now()
	p := newGamePipeline(&pauseControl{}, heroInput{}, pipelineReaders{}, pipelineOptions{gilds: true})
	p.frame = testPipelineFrame()
	p.layout = p.frame.layout
	screen := image.NewRGBA(image.Rect(0, 0, 1280, 720))
	p.frame.image, p.frame.context.bounds = screen, screen.Bounds()
	p.observeTree(now)
	if p.presentsVisible || !p.nextPresentCheck.After(now) {
		t.Fatal("expected an empty HUD and a delayed recheck")
	}
	draw.Draw(screen, image.Rect(1180, 437, 1280, 570), loadTestImage(t, "../../testdata/clickmas-right.png"), image.Point{}, draw.Src)
	p.treeActive = true
	p.frame.context.saveMenu = true
	p.observeTree(now.Add(time.Second))
	if p.presentsVisible {
		t.Fatal("reported a present underneath a menu")
	}
	p.frame.context.saveMenu = false
	p.observeTree(now.Add(2 * time.Second))
	if !p.presentsVisible {
		t.Fatal("missed the present on the first visible HUD after the round")
	}
	queued := gameAction{kind: collectGilds, frame: p.frame}
	p.enqueue(queued, now)
	target := image.Pt(10, 10)
	p.fishTarget = &target
	p.frame.context.modal = clickmasPresentModal
	p.plan(now)
	if _, ok := p.nextAction(now); ok {
		t.Fatal("queued an action over the Clickmas dialog")
	}
	if acted, err := p.execute(context.Background(), queued); acted || err != nil {
		t.Fatal("stale gild click reached the Clickmas dialog")
	}
	p.frame.context.modal = noGiftModal
	if a, ok := p.nextAction(now); !ok || a.kind != collectFish || a.point != target {
		t.Fatal("pending fish did not resume after closing the dialog")
	}
}
