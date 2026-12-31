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
	"time"
)

func TestMercenaryDeadPortraitOnRealFrames(t *testing.T) {
	for _, divisor := range []int{1, 2, 4} {
		dead := mercenaryScaled(t, "../../testdata/mercenary-dead.png", divisor)
		rows := mercenaryRows(dead)
		if len(rows) != 4 {
			t.Fatalf("scale 1/%d rows=%v", divisor, rows)
		}
		for i, row := range rows {
			if got := mercenaryDead(dead, row); got != (i == 1) {
				t.Fatalf("scale 1/%d row %d dead=%t", divisor, i, got)
			}
		}
		for _, path := range []string{"../../testdata/mercenary-idle.png", "../../testdata/mercenary-mixed-roster.png", "../../testdata/mercenary-bottom-idle.png"} {
			living := mercenaryScaled(t, path, divisor)
			for _, row := range mercenaryRows(living) {
				if mercenaryDead(living, row) {
					t.Fatalf("living row marked dead: %s scale 1/%d row=%v", path, divisor, row)
				}
			}
		}
	}
}

func allDeadMercenaryScreen(t *testing.T) image.Image {
	t.Helper()
	im := loadTestImage(t, "../../testdata/mercenary-dead.png")
	rows := mercenaryRows(im)
	screen := image.NewRGBA(im.Bounds())
	draw.Draw(screen, screen.Bounds(), im, im.Bounds().Min, draw.Src)
	portrait := image.Rect(115, 755, 242, 906)
	for _, row := range rows {
		target := portrait.Add(image.Pt(0, row.Y-rows[1].Y))
		draw.Draw(screen, target, im, portrait.Min, draw.Src)
	}
	return screen
}

func TestMercenaryAllDeadRosterWithUnreadableRecoveryTraits(t *testing.T) {
	screen := allDeadMercenaryScreen(t)
	rows := mercenaryRows(screen)
	ctx := withTestTesseract(t.Context(), filepath.Join(t.TempDir(), "missing-ocr"))
	o, err := readMercenaryObservation(ctx, gameFrame{image: screen})
	if err != nil || !o.readable || len(o.dead) != len(rows) || len(o.collect)+len(o.start)+len(o.running) != 0 {
		t.Fatalf("unreadable recovery traits blocked all-dead roster or exposed a target: %+v err=%v", o, err)
	}
}

func TestMercenaryCancellationStopsOptionalReads(t *testing.T) {
	for _, name := range []string{"revival prompt", "all dead"} {
		t.Run(name, func(t *testing.T) {
			var screen image.Image
			if name == "all dead" {
				screen = allDeadMercenaryScreen(t)
			} else {
				screen = loadTestImage(t, "../../testdata/mercenary-revive.png")
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			engine := ocrFor(ctx)
			engine.Executable = filepath.Join(t.TempDir(), "missing-ocr")
			calls := 0
			engine.RecordExecution = func(time.Duration, bool) {
				calls++
				cancel()
			}
			o, err := readMercenaryObservation(withOCR(ctx, engine), gameFrame{image: screen})
			if !errors.Is(err, context.Canceled) || calls != 1 || o.readable || o.recovery != nil || len(o.deadCards) != 0 {
				t.Fatalf("canceled read returned a decision: err=%v calls=%d readable=%t cards=%d", err, calls, o.readable, len(o.deadCards))
			}
		})
	}
}

func TestMercenaryDeadRowSkipsTimerOCR(t *testing.T) {
	if os.Getenv("REQUIRE_OCR_TESTS") == "" {
		t.Skip("set REQUIRE_OCR_TESTS=1")
	}
	for _, divisor := range []int{1, 2, 4} {
		im := mercenaryScaled(t, "../../testdata/mercenary-dead.png", divisor)
		rows := mercenaryRows(im)
		// Obscure the dead timer and recovery controls. Its portrait is sufficient;
		// this row must not generate an OCR error or shift the living labels.
		obscured := image.NewRGBA(im.Bounds())
		draw.Draw(obscured, obscured.Bounds(), im, im.Bounds().Min, draw.Src)
		w, h := im.Bounds().Dx(), im.Bounds().Dy()
		region := image.Rect(w*220/1000, rows[1].Y-h*30/1000, w*390/1000, rows[1].Y+h*60/1000)
		draw.Draw(obscured, region, image.NewUniform(color.Black), image.Point{}, draw.Src)
		for _, screen := range []image.Image{im, obscured} {
			o, err := readMercenaryObservation(t.Context(), gameFrame{image: screen})
			if err != nil || !o.readable {
				t.Fatalf("scale 1/%d: readable=%t err=%v", divisor, o.readable, err)
			}
			if len(o.dead) != 1 || o.dead[0] != rows[1] || len(o.collect) != 2 || o.collect[0] != rows[0] || o.collect[1] != rows[3] || len(o.running) != 1 || o.running[0] != rows[2] || len(o.start) != 0 {
				t.Fatalf("scale 1/%d wrong row association: dead=%v collect=%v running=%v start=%v", divisor, o.dead, o.collect, o.running, o.start)
			}
		}
	}
}

func TestMercenaryRosterRetriesUnreadableBatchLabel(t *testing.T) {
	if os.Getenv("REQUIRE_OCR_TESTS") == "" {
		t.Skip("set REQUIRE_OCR_TESTS=1")
	}
	// At this resolution, batch OCR can read the last Collect as Coliect.
	im := exportFixture(t, "mercenary-dead.png", 3408)
	rows := mercenaryRows(im)
	if len(rows) != 4 {
		t.Fatalf("roster rows=%v", rows)
	}
	o, err := readMercenaryObservation(t.Context(), gameFrame{image: im})
	if err != nil || !o.readable {
		t.Fatalf("roster unreadable: %v", err)
	}
	if len(o.collect) != 2 || o.collect[0] != rows[0] || o.collect[1] != rows[3] ||
		len(o.dead) != 1 || o.dead[0] != rows[1] || len(o.running) != 1 || o.running[0] != rows[2] ||
		len(o.start) != 0 || o.recruitReward != (image.Point{}) || o.recovery != nil {
		t.Fatalf("wrong row association: %+v", o)
	}
}
