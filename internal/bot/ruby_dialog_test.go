package bot

import (
	"context"
	"errors"
	"image"
	"image/draw"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	"clicker-heroes-bot/internal/planfile"
	"clicker-heroes-bot/internal/textmask"
	"clicker-heroes-bot/internal/vision"
)

func TestRubyDialogQuickAscension(t *testing.T) {
	confirm := []string{
		"Spend 500 Rubies?",
		"You have 1,200 Rubies.",
		"Note: Quick Ascensions do not grant Hero Souls",
		"for bosses after zone 1,000.",
		"Yes",
		"No",
	}
	ui, err := parseRubyDialog(&rubyQuickConfirmSpec, confirm)
	if err != nil || ui.Dialog != rubyConfirm || ui.Kind != rubyQuick || ui.Price != 500 || ui.Rubies == nil || *ui.Rubies != 1200 {
		t.Fatalf("confirmation: %+v, %v", ui, err)
	}
	for i := range confirm {
		broken := slices.Clone(confirm)
		broken[i] = "?"
		if ui, err := parseRubyDialog(&rubyQuickConfirmSpec, broken); !errors.Is(err, errUnrecognizedRubyDialog) || ui != (rubyDialogObservation{}) {
			t.Fatalf("accepted unclear confirmation line %d: %+v, %v", i, ui, err)
		}
	}
	for _, tc := range []struct {
		index int
		text  string
	}{
		{0, "Spend 100 Rubies?"},
		{1, "You have 499 Rubies."},
		{2, "Note: Ascensions do not grant Hero Souls"},
		{3, "for bosses after zone 1,00."},
	} {
		broken := slices.Clone(confirm)
		broken[tc.index] = tc.text
		if ui, err := parseRubyDialog(&rubyQuickConfirmSpec, broken); !errors.Is(err, errUnrecognizedRubyDialog) || ui != (rubyDialogObservation{}) {
			t.Fatalf("accepted invalid confirmation %q: %+v, %v", tc.text, ui, err)
		}
	}

	result := []string{"Thank you for your purchase.", "You gained: 1.234e12 Hero Souls", "Okay"}
	ui, err = parseRubyDialog(&rubyQuickResultSpec, result)
	if err != nil || ui.Dialog != rubyResult || ui.Kind != rubyQuick || ui.HeroSoulsReward != "1.234e12" {
		t.Fatalf("result: %+v, %v", ui, err)
	}
	for i := range result {
		broken := slices.Clone(result)
		broken[i] = "?"
		if ui, err := parseRubyDialog(&rubyQuickResultSpec, broken); !errors.Is(err, errUnrecognizedRubyDialog) || ui != (rubyDialogObservation{}) {
			t.Fatalf("accepted unclear result line %d: %+v, %v", i, ui, err)
		}
	}
}

func TestRubyDialogTimelapse(t *testing.T) {
	confirm := []string{"Spend 100 Rubies?", "You have 1,200 Rubies.", "Yes", "No"}
	ui, err := parseRubyDialog(&rubyTimelapseConfirmSpec, confirm)
	if err != nil || ui.Dialog != rubyConfirm || ui.Kind != rubyTimelapse || ui.Price != 100 || ui.Rubies == nil || *ui.Rubies != 1200 {
		t.Fatalf("confirmation: %+v, %v", ui, err)
	}
	for i, replacement := range []string{"Spend 200 Rubies?", "You have 99 Rubies.", "?", "?"} {
		broken := slices.Clone(confirm)
		broken[i] = replacement
		if ui, err := parseRubyDialog(&rubyTimelapseConfirmSpec, broken); !errors.Is(err, errUnrecognizedRubyDialog) || ui != (rubyDialogObservation{}) {
			t.Fatalf("accepted unclear or different offer at line %d: %+v, %v", i, ui, err)
		}
	}
	if ui, err := parseRubyDialog(&rubyQuickConfirmSpec, confirm); !errors.Is(err, errUnrecognizedRubyDialog) || ui != (rubyDialogObservation{}) {
		t.Fatalf("accepted Timelapse confirmation as Quick Ascension: %+v, %v", ui, err)
	}

	result := []string{"Thank you for your purchase.", "20 Zones Beaten!", "You gained: 0 Hero Souls", "You gained: 2.345e19 Gold!", "Okay", "1,100"}
	ui, err = parseRubyDialog(&rubyTimelapseResultSpec, result)
	if err != nil || ui.Dialog != rubyResult || ui.Kind != rubyTimelapse || ui.ZonesBeaten == nil || *ui.ZonesBeaten != 20 ||
		ui.HeroSoulsReward != "0" || ui.GoldReward != "2.345e19" || ui.Rubies == nil || *ui.Rubies != 1100 {
		t.Fatalf("result: %+v, %v", ui, err)
	}
	for i := range result {
		broken := slices.Clone(result)
		broken[i] = "?"
		if ui, err := parseRubyDialog(&rubyTimelapseResultSpec, broken); !errors.Is(err, errUnrecognizedRubyDialog) || ui != (rubyDialogObservation{}) {
			t.Fatalf("accepted unclear result line %d: %+v, %v", i, ui, err)
		}
	}
	if ui, err := parseRubyDialog(&rubyQuickResultSpec, result); !errors.Is(err, errUnrecognizedRubyDialog) || ui != (rubyDialogObservation{}) {
		t.Fatalf("accepted Timelapse result as Quick Ascension: %+v, %v", ui, err)
	}
}

func TestRubyDialogRejectsMissingFrame(t *testing.T) {
	for _, screen := range []image.Image{nil, image.NewRGBA(image.Rect(0, 0, 1280, 720))} {
		if ui, err := readRubyDialog(t.Context(), screen); !errors.Is(err, errUnrecognizedRubyDialog) || ui != (rubyDialogObservation{}) {
			t.Fatalf("accepted unrecognized frame: %+v, %v", ui, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if ui, err := readRubyDialog(ctx, nil); !errors.Is(err, context.Canceled) || ui != (rubyDialogObservation{}) {
		t.Fatalf("accepted canceled read: %+v, %v", ui, err)
	}
}

// Native frames are local evidence. Run this test by supplying the directory
// that holds the recorded viewport images.
func TestRubyDialogLocalFrames(t *testing.T) {
	dir := os.Getenv("RUBY_DIALOG_FIXTURES")
	if dir == "" {
		t.Skip("local Ruby Shop frames unavailable")
	}
	requireOCR(t)
	observed := map[string]rubyDialogObservation{}
	for _, tc := range []struct{ file, dialog, kind string }{
		{"qa1-offer.png", "", ""},
		{"qa-submit.png", rubyConfirm, rubyQuick},
		{"qa-cancelled.png", "", ""},
		{"qa-result.png", rubyResult, rubyQuick},
		{"tl-offer.png", "", ""},
		{"tl-submit.png", rubyConfirm, rubyTimelapse},
		{"tl-price-again.png", rubyConfirm, rubyTimelapse},
		{"tl-cancelled.png", "", ""},
		{"tl-result.png", rubyResult, rubyTimelapse},
		{"tl-after-okay.png", "", ""},
		{"tl-fin-back.png", "", ""},
		{"tl-fin-shop-back.png", "", ""},
	} {
		t.Run(tc.file, func(t *testing.T) {
			im, err := planfile.ReadScreenshot(filepath.Join(dir, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			ui, err := readRubyDialog(t.Context(), im)
			switch tc.dialog {
			case "":
				want := map[string]string{
					"tl-offer.png": "timelapse", "tl-cancelled.png": "timelapse",
					"tl-after-okay.png": "timelapse", "tl-fin-back.png": "shop", "tl-fin-shop-back.png": "",
				}
				if dialog, check := want[tc.file]; check {
					shop, known := rubyShopControls(im)
					if known != (dialog != "") || shop.Dialog != dialog || known && shop.Close == (image.Point{}) {
						t.Fatalf("expected %q controls after transition, got %q", dialog, shop.Dialog)
					}
				}
				if !errors.Is(err, errUnrecognizedRubyDialog) || ui != (rubyDialogObservation{}) {
					t.Fatalf("accepted frame without a purchase dialog")
				}
			default:
				if err != nil || ui.Dialog != tc.dialog || ui.Kind != tc.kind {
					t.Fatalf("purchase dialog unreadable: %v", err)
				}
				if _, ok := rubyShopControls(im); ok {
					t.Fatal("dimmed shop controls under a modal received input")
				}
				observed[tc.file] = ui
				sizes := []image.Point{image.Pt(1280, 720)}
				if tc.kind == rubyTimelapse {
					sizes = append(sizes, image.Pt(1920, 1080), image.Pt(2560, 1440))
				}
				for _, size := range sizes {
					resized, err := readRubyDialog(t.Context(), textmask.ScaleColor(im, im.Bounds(), size))
					if err != nil || !reflect.DeepEqual(resized, ui) {
						t.Fatalf("purchase dialog changed after rescaling to %v: %v", size, err)
					}
				}
				if tc.file == "tl-result.png" {
					if ui.Clickers == nil || ui.Clickers.Free != 3 || ui.Clickers.Owned != 3 {
						t.Fatal("expected the visible 3/3 Auto Clicker count on the result")
					}
					covered := compactCrop(im, im.Bounds())
					draw.Draw(covered, autoClickerCountRegion(covered), image.Black, image.Point{}, draw.Src)
					missing, err := readRubyDialog(t.Context(), covered)
					ui.Clickers = nil
					if err != nil || !reflect.DeepEqual(missing, ui) {
						t.Fatal("covered clickers changed the purchase result", err)
					}
				}
				if tc.file == "tl-submit.png" {
					obscured := compactCrop(im, im.Bounds())
					draw.Draw(obscured, vision.Rect(im, image.Rect(625, 139, 640, 153)), image.Black, image.Point{}, draw.Src)
					missingChooser, err := readRubyDialog(t.Context(), obscured)
					if !errors.Is(err, errUnrecognizedRubyDialog) || missingChooser != (rubyDialogObservation{}) {
						t.Fatal("accepted Timelapse payment prompt without a recognized chooser")
					}
				}
			}
		})
	}
	if first, again := observed["tl-submit.png"], observed["tl-price-again.png"]; first.Rubies != nil && again.Rubies != nil && !reflect.DeepEqual(first, again) {
		t.Fatal("Timelapse confirmation changed after reopening")
	}
	if before, after := observed["tl-price-again.png"], observed["tl-result.png"]; before.Rubies != nil && after.Rubies != nil {
		if *before.Rubies-*after.Rubies != before.Price || after.ZonesBeaten == nil || *after.ZonesBeaten <= 0 {
			t.Fatal("Timelapse result has an unexpected balance change or no zone gain")
		}
	}
}
