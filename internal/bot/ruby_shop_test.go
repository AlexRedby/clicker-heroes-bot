package bot

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"maps"
	"reflect"
	"testing"
	"time"

	"clicker-heroes-bot/internal/vision"
)

func TestRubyShopRejectsUnknown(t *testing.T) {
	for _, im := range []image.Image{nil, image.NewRGBA(image.Rect(0, 0, 1280, 720))} {
		if _, ok := rubyShopControls(im); ok {
			t.Fatal("empty frame identified as a shop")
		}
		if out, err := readRubyShop(t.Context(), im); err == nil || out.Dialog != "" {
			t.Fatalf("unknown screen: %+v %v", out, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := readRubyShop(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled read: %v", err)
	}
}

func rubyShopFrame(t *testing.T) *image.RGBA {
	t.Helper()
	closeIcon, err := vision.Template("ui/menu-close.png")
	if err != nil {
		t.Fatal(err)
	}
	frame := image.NewRGBA(image.Rect(0, 0, 2560, 1440))
	draw.Draw(frame, image.Rect(2302, 68, 2358, 124), closeIcon, image.Point{}, draw.Src)
	frame.SetRGBA(1326, 310, color.RGBA{235, 105, 129, 255})
	frame.SetRGBA(460, 818, color.RGBA{114, 212, 72, 255})
	frame.SetRGBA(1720, 790, color.RGBA{250, 233, 123, 255})
	return frame
}

func TestRubyShopActiveClose(t *testing.T) {
	frame := rubyShopFrame(t)
	if ui, ok := rubyShopControls(frame); !ok || ui.Dialog != "shop" || ui.Hover != "quick-ascension" {
		t.Fatalf("unrecognized controls: %+v", ui)
	}
	c, err := recognizedGame(frame)
	if err != nil || !c.known || !c.overlayOpen() || gameScreenVisible(c) {
		t.Fatalf("shop did not block the HUD: %+v, %v", c, err)
	}
	f := gameFrame{context: c, image: frame}
	if pt, found, err := navigationControl(f, navigationOverlay); err != nil || !found || pt != image.Pt(2330, 96) {
		t.Fatalf("unexpected shop close control %v: %v", pt, err)
	}
	// A dimmed X can still match the template while another modal is on top.
	frame.SetRGBA(2330, 96, color.RGBA{142, 76, 61, 255})
	if _, ok := rubyShopControls(frame); ok {
		t.Fatal("accepted inactive close")
	}
	if _, found, _ := navigationControl(f, navigationOverlay); found {
		t.Fatal("reused a stale shop close")
	}
}

func TestCompactShopRewardAgreement(t *testing.T) {
	rows := []string{"4321", "4.250e13 Hero Souls", "500", "Timelapse", "Quick Ascension", "4.250e13 Hero Souls"}
	got, err := compactShopLines(rows)
	if err != nil || !reflect.DeepEqual(got, rows[:5]) {
		t.Fatalf("matching readings: %v, %v", got, err)
	}
	for _, broken := range [][]string{rows[:5], append(rows, "500"), append(rows[:5:5], "9.250e14 Hero Souls")} {
		if lines, err := compactShopLines(broken); err == nil || lines != nil {
			t.Fatalf("accepted uncertain reward: %v", broken)
		}
	}
}

func TestRubyShopLabels(t *testing.T) {
	for dialog, lines := range map[string][]string{
		"shop":      {"4321", "1.245e12 Hero Souls", "500", "Timelapse", "Quick Ascension"},
		"timelapse": {"4321", "8h", "100", "24h", "200", "48h", "300", "168h", "500"},
	} {
		ui := rubyShopObservation{Dialog: dialog}
		good, err := parseRubyShop(ui, lines)
		if err != nil || good.Rubies != 4321 {
			t.Fatalf("valid %s: %+v %v", dialog, good, err)
		}
		changed := append([]string{}, lines...)
		changed[2] = "400"
		if dialog == "timelapse" {
			actual, err := parseRubyShop(ui, changed)
			if err != nil || actual.TimelapsePrices[8] != 400 {
				t.Fatal("observed Timelapse price lost", actual, err)
			}
			changed[2] = "0"
		}
		if _, err := parseRubyShop(ui, changed); err == nil {
			t.Fatal("unexpected offer price accepted")
		}
		for i := range lines {
			broken := append([]string{}, lines...)
			broken[i] = "?"
			for _, bad := range [][]string{broken, lines[:i]} {
				if out, err := parseRubyShop(ui, bad); err == nil || !reflect.DeepEqual(out, rubyShopObservation{}) {
					t.Fatalf("partial %s observation %+v for %v", dialog, out, bad)
				}
			}
		}
	}
}

func TestRubyShopNative(t *testing.T) {
	for _, tc := range []struct{ name, dialog, hover string }{
		{"shop", "shop", ""}, {"shop-from-bottom", "shop", ""}, {"shop-after-cancel", "shop", ""},
		{"shop-timelapse", "shop", "timelapse"}, {"shop-quick-ascension", "shop", "quick-ascension"},
		{"timelapse-durations", "timelapse", ""}, {"timelapse-8h", "timelapse", "8h"},
		{"timelapse-24h", "timelapse", "24h"}, {"timelapse-48h", "timelapse", "48h"}, {"timelapse-168h", "timelapse", "168h"},
		{"heroes", "", ""}, {"mercenaries", "", ""}, {"startup", "", ""}, {"game-entered", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			im := nativeWindowFrame(t, tc.name)
			roi, err := findViewport(im, im.Bounds())
			if tc.dialog != "" && err != nil {
				t.Fatal(err)
			}
			if err != nil {
				roi = im.Bounds()
			}
			screen := compactCrop(im, roi)
			if tc.dialog == "" {
				if _, ok := rubyShopControls(screen); ok {
					t.Fatal("non-shop recognized")
				}
				return
			}
			requireOCR(t)
			out, err := readRubyShop(t.Context(), screen)
			if err != nil || out.Dialog != tc.dialog || out.Hover != tc.hover || out.Rubies != 5639 {
				t.Fatalf("observation %+v: %v", out, err)
			}
			if tc.name == "shop" || tc.name == "timelapse-durations" {
				// Removing the wallet must invalidate every price in the batch.
				draw.Draw(screen, vision.Rect(screen, image.Rect(661, 143, 785, 180)), image.Black, image.Point{}, draw.Src)
				if bad, err := readRubyShop(t.Context(), screen); err == nil || !reflect.DeepEqual(bad, rubyShopObservation{}) {
					t.Fatalf("obscured wallet accepted: %+v", bad)
				}
			}
			if tc.dialog == "shop" {
				if out.QuickAscensionPrice != 500 || out.QuickAscensionReward != "3.616e13" || !out.Close.In(image.Rect(2510, 90, 2541, 121)) {
					t.Fatalf("shop %+v", out)
				}
			} else if !maps.Equal(out.TimelapsePrices, map[int]int{8: 100, 24: 200, 48: 300, 168: 500}) || !out.Close.In(image.Rect(2020, 122, 2051, 153)) {
				t.Fatalf("selector %+v", out)
			}
		})
	}
}

func TestNativeWelcomeRecovery(t *testing.T) {
	raw := nativeWindowFrame(t, "game-entered")
	roi, err := findViewport(raw, raw.Bounds())
	if err != nil {
		t.Fatal(err)
	}
	screen := compactCrop(raw, roi)
	c, err := recognizedGame(screen)
	if err != nil || !c.known || !c.overlayOpen() || gameScreenVisible(c) {
		t.Fatalf("welcome dialog did not block HUD: %+v %v", c, err)
	}
	f := gameFrame{context: c, image: screen}
	if pt, ok, err := navigationControl(f, navigationOverlay); err != nil || !ok || !pt.In(image.Rect(2170, 190, 2210, 230)) {
		t.Fatalf("welcome control %v: %v", pt, err)
	}
	draw.Draw(screen, vision.Rect(screen, image.Rect(360, 160, 920, 208)), image.White, image.Point{}, draw.Src)
	if _, ok, _ := navigationControl(f, navigationOverlay); ok {
		t.Fatal("accepted welcome close with only the X visible")
	}
}

func TestObscuredOverlaysSuppressInput(t *testing.T) {
	for _, tc := range []struct {
		name  string
		cover image.Rectangle
	}{
		{"game-entered", image.Rect(360, 160, 920, 208)},
		{"game-entered", image.Rect(985, 70, 1040, 125)},
		{"shop", image.Rect(1130, 12, 1200, 85)},
		{"shop", image.Rect(630, 133, 792, 181)},
		{"timelapse-durations", image.Rect(865, 30, 975, 264)},
		{"timelapse-durations", image.Rect(607, 127, 756, 175)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := nativeWindowFrame(t, tc.name)
			roi, err := findViewport(raw, raw.Bounds())
			if err != nil {
				t.Fatal(err)
			}
			screen := compactCrop(raw, roi)
			draw.Draw(screen, vision.Rect(screen, tc.cover), image.Black, image.Point{}, draw.Src)
			now := time.Now()
			p := newGamePipeline(&pauseControl{}, heroInput{capture: func() (image.Image, error) {
				return screen, nil
			}}, pipelineReaders{context: recognizedGame}, pipelineOptions{fishInterval: time.Second})
			if err := p.capture(t.Context(), now); err != nil {
				t.Fatal(err)
			}
			target := vision.Rect(screen, image.Rect(700, 240, 701, 241)).Min
			p.fishTarget = &target
			p.plan(now)
			if a, ok := p.nextAction(now); ok || gameScreenVisible(p.frame.context) {
				t.Fatalf("covered %v allowed HUD=%v input=%v action=%d", tc.cover, gameScreenVisible(p.frame.context), ok, a.kind)
			}
		})
	}
}

func TestRubyShopRecoverySequence(t *testing.T) {
	now := time.Now()
	var screen image.Image
	var clicks []image.Point
	p := newGamePipeline(&pauseControl{}, heroInput{
		capture: func() (image.Image, error) { return screen, nil },
		click:   func(pt image.Point) error { clicks = append(clicks, pt); return nil },
	}, pipelineReaders{context: recognizedGame, window: func() string { return "game" }}, pipelineOptions{heroes: true, progression: true, skills: true, fishInterval: time.Second})
	target := image.Pt(100, 100)
	var last gameAction
	for i, step := range []struct {
		name  string
		close image.Rectangle
	}{
		{"timelapse-durations", image.Rect(2020, 122, 2051, 153)},
		{"shop-after-cancel", image.Rect(2510, 90, 2541, 121)},
		{"heroes-return", image.Rectangle{}},
	} {
		raw := nativeWindowFrame(t, step.name)
		roi, err := findViewport(raw, raw.Bounds())
		if err != nil {
			t.Fatal(err)
		}
		screen = compactCrop(raw, roi)
		now = now.Add(2 * time.Second)
		if err := p.capture(t.Context(), now); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			p.fishTarget = &target
		}
		if i > 0 {
			if acted, err := p.execute(t.Context(), last); err != nil || acted || len(clicks) != i {
				t.Fatalf("stale close after %s: acted=%v clicks=%v err=%v", step.name, acted, clicks, err)
			}
		}
		p.plan(now)
		a, ok := p.nextAction(now)
		if step.close.Empty() {
			if !ok || a.kind != collectFish || a.point != target || len(clicks) != 2 {
				t.Fatalf("did not resume fish after closing shop: %+v, clicks %v", a, clicks)
			}
			return
		}
		if !ok || a.kind != navigateGame || a.navigation != navigationOverlay || !a.point.In(step.close) || gameScreenVisible(p.frame.context) {
			t.Fatalf("unexpected action on %s: %+v", step.name, a)
		}
		if acted, err := p.execute(t.Context(), gameAction{kind: clickMonster, frame: p.frame}); err != nil || acted || len(clicks) != i {
			t.Fatalf("monster input in shop: acted=%v clicks=%v err=%v", acted, clicks, err)
		}
		if acted, err := p.execute(t.Context(), a); err != nil || !acted || len(clicks) != i+1 || clicks[i] != a.point {
			t.Fatalf("unexpected close on %s: clicks=%v err=%v", step.name, clicks, err)
		}
		p.actionCompleted(actionResult{action: a, acted: true}, now)
		last = a
	}
}
