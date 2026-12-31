package bot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/planfile"
	"clicker-heroes-bot/internal/timelapse"
	"clicker-heroes-bot/internal/vision"
)

func TestCompactAutoClickerPool(t *testing.T) {
	requireOCR(t)
	for _, tc := range []struct {
		file string
		free int
	}{
		{"hero-startup-zero.png", 3},
		{"hero-post-transcension-start.png", 2},
	} {
		for _, width := range []int{640, 960, 1024} {
			im := exportFixture(t, tc.file, width)
			want := autoClickerPool{known: true, available: tc.free, total: 3}
			f := gameFrame{image: im, context: gameContext{known: true, heroes: true, bounds: im.Bounds()}}
			if pool, err := readAutoClickerPool(t.Context(), f); err != nil || pool != want {
				t.Errorf("%s width=%d HUD pool: %+v, %v", tc.file, width, pool, err)
			}
			// The duration chooser dims the hand and the counter behind it.
			dim := compactCrop(im, im.Bounds())
			shade := image.NewUniform(color.RGBA{A: 100})
			draw.Draw(dim, dim.Bounds(), shade, image.Point{}, draw.Over)
			if got := readTimelapsePool(t.Context(), dim); got != want {
				t.Errorf("%s width=%d dimmed pool: %+v", tc.file, width, got)
			}
			draw.Draw(dim, autoClickerCountRegion(dim), image.Black, image.Point{}, draw.Src)
			if got := readTimelapsePool(t.Context(), dim); got.known {
				t.Errorf("%s width=%d accepted obscured count: %+v", tc.file, width, got)
			}
		}
	}
}

func TestCompactAutoClickerPoolStability(t *testing.T) {
	hud := exportFixture(t, "hero-startup-zero.png", 960)
	if !autoClickerPoolStable(hud, hud) {
		t.Fatal("visible compact pool was rejected")
	}
	covered := compactCrop(hud, hud.Bounds())
	icon := vision.Rect(hud, poolIconRegion)
	draw.Draw(covered, icon, image.Black, image.Point{}, draw.Src)
	if autoClickerPoolStable(hud, covered) {
		t.Fatal("changed compact icon was accepted")
	}
	draw.Draw(covered, icon, hud, icon.Min, draw.Src)
	draw.Draw(covered, autoClickerCountRegion(covered), image.Black, image.Point{}, draw.Src)
	if autoClickerPoolStable(hud, covered) {
		t.Fatal("covered compact count was accepted")
	}
	if autoClickerPoolStable(covered, covered) {
		t.Fatal("identical blank compact counts were accepted")
	}
}

func TestTimelapsePoolRejectsUnknown(t *testing.T) {
	for _, screen := range []image.Image{nil, image.NewRGBA(image.Rect(0, 0, 1280, 720))} {
		if got := readTimelapsePool(t.Context(), screen); got.known {
			t.Fatalf("empty frame yielded a pool: %+v", got)
		}
	}
}

func TestTimelapsePoolNative(t *testing.T) {
	dir := os.Getenv("CH_OFFER_SCREEN_DIR")
	if dir == "" {
		t.Skip("set CH_OFFER_SCREEN_DIR to replay local Timelapse shop captures")
	}
	requireOCR(t)
	path := filepath.Join(dir, "offer-durations.png")
	raw, err := planfile.ReadScreenshot(path)
	if err != nil {
		t.Fatal(err)
	}
	roi, err := findViewport(raw, raw.Bounds())
	if err != nil {
		t.Fatal(err)
	}
	screen := compactCrop(raw, roi)
	if ui, ok := rubyShopControls(screen); !ok || ui.Dialog != "timelapse" {
		t.Fatalf("expected duration chooser, got %+v", ui)
	}
	if got := readTimelapsePool(t.Context(), screen); got != (autoClickerPool{known: true, available: 3, total: 3}) {
		t.Fatalf("duration chooser pool = %+v, want 3/3", got)
	}

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if got := readTimelapsePool(ctx, screen); got.known {
		t.Fatalf("canceled read yielded a pool: %+v", got)
	}

	for _, region := range []image.Rectangle{
		vision.Rect(screen, image.Rect(1197, 368, 1257, 409)),
		autoClickerCountRegion(screen),
	} {
		covered := compactCrop(screen, screen.Bounds())
		draw.Draw(covered, region, image.Black, image.Point{}, draw.Src)
		if got := readTimelapsePool(t.Context(), covered); got.known {
			t.Fatalf("covered pool area %v yielded a pool: %+v", region, got)
		}
	}

	t.Run("preview without save", func(t *testing.T) {
		checkPoolOutcome(t, path, true)
		got := previewTimelapsePool(t, path)
		var clickers map[string]int
		if err := json.Unmarshal(got, &clickers); err != nil {
			t.Fatalf("decode clickers from %q: %v", got, err)
		}
		if want := (map[string]int{"free": 3, "owned": 3}); !maps.Equal(clickers, want) {
			t.Fatalf("clickers = %v, want %v", clickers, want)
		}
	})

	t.Run("preview with covered count", func(t *testing.T) {
		covered := compactCrop(raw, raw.Bounds())
		region := autoClickerCountRegion(screen).Add(roi.Min.Sub(raw.Bounds().Min))
		draw.Draw(covered, region, image.Black, image.Point{}, draw.Src)
		var encoded bytes.Buffer
		if err := png.Encode(&encoded, covered); err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(t.TempDir(), "covered.png")
		if err := os.WriteFile(path, encoded.Bytes(), 0600); err != nil {
			t.Fatal(err)
		}
		checkPoolOutcome(t, path, false)
		if got := previewTimelapsePool(t, path); got != nil {
			t.Fatalf("clickers field present with covered count: %s", got)
		}
	})
}

func previewTimelapsePool(t *testing.T, path string) json.RawMessage {
	t.Helper()
	var stdout bytes.Buffer
	if err := previewTimelapse(t.Context(), timelapseInputs{screenshot: path}, "", &stdout, ancientcalc.BuildOptions{}, 0); err != nil {
		t.Fatal(err)
	}
	var shop struct {
		Dialog   string          `json:"dialog"`
		Prices   map[int]int     `json:"timelapsePrices"`
		Clickers json.RawMessage `json:"clickers"`
	}
	if err := json.Unmarshal(stdout.Bytes(), &shop); err != nil {
		t.Fatal(err)
	}
	if want := (map[int]int{8: 100, 24: 200, 48: 300, 168: 500}); shop.Dialog != "timelapse" || !maps.Equal(shop.Prices, want) {
		t.Fatalf("%s prices = %v, want Timelapse prices %v", shop.Dialog, shop.Prices, want)
	}
	return shop.Clickers
}

// Replay the entire CLI path with synthetic neutral exports. The real offer
// screenshot supplies the pool and price, never an actual purchase outcome.
func checkPoolOutcome(t *testing.T, path string, visible bool) {
	t.Helper()
	tmp := t.TempDir()
	write := func(file string, balance, zone int) string {
		t.Helper()
		encoded := offerTestExport(t, timelapse.SteamBuild, balance, zone, 4, "1000")
		raw, err := base64.StdEncoding.DecodeString(string(encoded))
		if err != nil {
			t.Fatal(err)
		}
		var save map[string]any
		if err := json.Unmarshal(raw, &save); err != nil {
			t.Fatal(err)
		}
		hero := save["heroCollection"].(map[string]any)["heroes"].(map[string]any)["2"].(map[string]any)
		hero["level"], hero["locked"] = 25, false
		a := save["ancients"].(map[string]any)["ancients"].(map[string]any)
		for _, id := range []string{"5", "28", "32"} {
			a[id] = map[string]any{"level": 100, "spentHeroSouls": 1}
		}
		raw, err = json.Marshal(save)
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.Join(tmp, file)
		if err := os.WriteFile(name, []byte(base64.StdEncoding.EncodeToString(raw)), 0600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	in := timelapseInputs{save: write("before", 5679, 40), screenshot: path, afterSave: write("after", 5579, 50), hours: 8}
	preview := func(save string) *timelapse.NogardnitPreview {
		t.Helper()
		var stdout bytes.Buffer
		if err := previewTimelapse(t.Context(), timelapseInputs{save: save, screenshot: path}, "", &stdout, ancientcalc.BuildOptions{}, 0); err != nil {
			t.Fatal(err)
		}
		var plan timelapsePreview
		if err := json.Unmarshal(stdout.Bytes(), &plan); err != nil {
			t.Fatal(err)
		}
		if !plan.PreviewOnly || plan.Outcome != nil || plan.Shop == nil || len(plan.Shop.TimelapsePrices) != len(timelapse.Offers()) {
			t.Fatal("missing shop or unexpected receipt")
		}
		return plan.NogardnitPreview
	}
	projected := preview(in.save)
	if !visible {
		if projected != nil {
			t.Fatal("inferred the observed pool from a covered counter", projected)
		}
	} else {
		if projected == nil || !projected.ReferenceOnly || len(projected.Offers) != len(timelapse.Offers()) {
			t.Fatal("missing Steam reference forecast", projected)
		}
		if got := preview(in.afterSave); got != nil {
			t.Fatal("compared a screenshot with a different ruby balance", got)
		}
	}
	var stdout bytes.Buffer
	if err := previewTimelapse(t.Context(), in, "", &stdout, ancientcalc.BuildOptions{Reserve: "100%"}, 0); err != nil {
		t.Fatal(err)
	}
	var report timelapsePreview
	if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
		t.Fatal(err)
	}
	if !report.PreviewOnly || report.HybridPreparation != nil || report.NogardnitPreview != nil || report.Outcome == nil || report.Outcome.RubyDebit != 100 || report.Outcome.ZoneDelta != 10 {
		t.Fatal("lost offer or mixed pre-purchase recommendations with receipt", report.Outcome)
	}
	comparison := report.Outcome.Nogardnit
	if !visible {
		if comparison != nil {
			t.Fatal("inferred pool from ownership", comparison)
		}
		return
	}
	if comparison == nil || !comparison.ReferenceOnly || len(comparison.Scenarios) != 2 || comparison.Scenarios[0].Free != 0 ||
		comparison.Scenarios[1].Free != 3 || comparison.Scenarios[1].Multiplier != "31" {
		t.Fatal("native offer and saved levels were not compared", comparison)
	}
	row := projected.Offers[0]
	if row.Hours != in.hours || row.Rubies != 100 || row.NoBonusZones != comparison.Scenarios[0].Zones ||
		row.ObservedPoolZones != comparison.Scenarios[1].Zones || row.AllFreeZones != row.ObservedPoolZones || row.DifferentFromAllFree {
		t.Fatal("disagreement between preview and receipt", row, comparison.Scenarios)
	}
}
