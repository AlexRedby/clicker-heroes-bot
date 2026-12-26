package bot

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
)

func timelapseFixture(t *testing.T) map[string]any {
	t.Helper()
	reference, err := os.ReadFile("../ancientcalc/testdata/hybrid-reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var vectors struct{ Cases []struct{ Save string } }
	if err := json.Unmarshal(reference, &vectors); err != nil {
		t.Fatal(err)
	}
	raw, err := base64.StdEncoding.DecodeString(vectors.Cases[0].Save)
	if err != nil {
		t.Fatal(err)
	}
	var save map[string]any
	if err := json.Unmarshal(raw, &save); err != nil {
		t.Fatal(err)
	}
	save["uniqueId"], save["readPatchNumber"] = "synthetic-preview-profile", "1.0e12-6144"
	save["currentZoneHeight"], save["highestFinishedZonePersist"] = 40, 20000
	save["rubies"], save["autoclickers"] = 3303, 3
	save["numWorldResets"], save["numberOfTranscensions"] = 93, 4
	save["stats"] = map[string]any{"currentAscension": map[string]any{"heroSoulsStart": "2.339e58"}}
	return save
}

func TestTimelapsePreviewIsAdvisoryAndProtectsSave(t *testing.T) {
	save := timelapseFixture(t)
	options := ancientcalc.BuildOptions{Mode: ancientcalc.HybridBuild, SkillRate: 1}
	path := filepath.Join(t.TempDir(), "save.txt")
	for _, missingBase := range []bool{false, true} {
		if missingBase {
			save["transcendent"], save["ancientSoulsTotal"] = true, 310
			save["items"] = map[string]any{"equipmentSlots": 4, "items": map[string]any{}, "slots": map[string]any{}}
			delete(save["ancients"].(map[string]any)["ancients"].(map[string]any), "5")
		}
		raw, err := json.Marshal(save)
		if err != nil {
			t.Fatal(err)
		}
		exported := []byte(base64.StdEncoding.EncodeToString(raw))
		if err := os.WriteFile(path, exported, 0600); err != nil {
			t.Fatal(err)
		}
		var stdout bytes.Buffer
		if err := previewTimelapse(context.Background(), timelapseInputs{save: path}, "", &stdout, options, 7200); err != nil {
			t.Fatal(err)
		}
		var preview timelapsePreview
		if err := json.Unmarshal(stdout.Bytes(), &preview); err != nil {
			t.Fatal(err)
		}
		if !preview.PreviewOnly || len(preview.Blocked) < 4 || len(preview.Forecast.Rows) == 0 || len(preview.Hybrid.SaveHash) != 64 || len(preview.State.ProfileID) != 64 || bytes.Contains(stdout.Bytes(), []byte("synthetic-preview-profile")) || (preview.HybridError != "") != missingBase {
			t.Fatalf("invalid advisory report: %+v", preview)
		}
		first := preview.Forecast.Rows[0]
		if first.Hours == 0 {
			if preview.Gilds != nil || preview.Estimate != nil {
				t.Fatal("ordinary progression step suggested preparing a future purchase")
			}
		} else if preview.Estimate == nil || preview.Estimate.ActiveZonesPerHour != 7200 || preview.Estimate.SecondsSaved <= 0 {
			t.Fatal("missing time estimate for the first offer")
		}
		if missingBase {
			q := preview.QuickAscension
			if q == nil || !q.Approximate || q.HighestZone != 20000 || q.RewardZone != 20000 || q.HeroSoulsEstimate == "" || preview.QuickAscensionError != "" {
				t.Fatalf("missing saved-state Quick Ascension forecast: %+v, %s", q, preview.QuickAscensionError)
			}
		} else if preview.QuickAscension != nil || preview.QuickAscensionError == "" {
			t.Fatal("incomplete effects should only suppress the Quick Ascension forecast")
		}
		if err := previewTimelapse(context.Background(), timelapseInputs{save: path}, path, nil, options, 0); err == nil {
			t.Fatal("allowed overwriting the save")
		}
		unchanged, err := os.ReadFile(path)
		if err != nil || !bytes.Equal(exported, unchanged) {
			t.Fatal("preview changed the save")
		}
	}
	t.Run("compare captured wallet", func(t *testing.T) {
		dir := os.Getenv("CH_SCREEN_DIR")
		if dir == "" {
			t.Skip("set CH_SCREEN_DIR to replay local macOS window captures")
		}
		requireAncientOCR(t)
		screenshot := filepath.Join(dir, "shop.png")
		for _, balance := range []int{5639, 5638} {
			save["rubies"] = balance
			raw, err := json.Marshal(save)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(base64.StdEncoding.EncodeToString(raw)), 0600); err != nil {
				t.Fatal(err)
			}
			var stdout bytes.Buffer
			if err := previewTimelapse(t.Context(), timelapseInputs{save: path, screenshot: screenshot}, "", &stdout, options, 0); err != nil {
				t.Fatal(err)
			}
			var report timelapsePreview
			if err := json.Unmarshal(stdout.Bytes(), &report); err != nil {
				t.Fatal(err)
			}
			want := balance == 5639
			if !report.PreviewOnly || report.Shop == nil || report.Shop.Rubies != 5639 || report.BalanceMatches == nil || *report.BalanceMatches != want || slices.Contains(report.Blocked, "screenshot ruby balance differs from the save") == want {
				t.Fatalf("incorrect comparison for %d rubies: match=%v, blocked=%v", balance, report.BalanceMatches, report.Blocked)
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := previewTimelapse(ctx, timelapseInputs{save: path}, "", &bytes.Buffer{}, options, 0); err != context.Canceled {
		t.Fatalf("cancellation lost: %v", err)
	}
}

func TestTimelapsePreviewShopScreenshot(t *testing.T) {
	dir := os.Getenv("CH_SCREEN_DIR")
	if dir == "" {
		t.Skip("set CH_SCREEN_DIR to replay local macOS window captures")
	}
	requireAncientOCR(t)
	path := filepath.Join(dir, "shop.png")
	var stdout bytes.Buffer
	options := ancientcalc.BuildOptions{Mode: ancientcalc.HybridBuild, SkillRate: 1}
	if err := previewTimelapse(t.Context(), timelapseInputs{screenshot: path}, "", &stdout, options, 0); err != nil {
		t.Fatal(err)
	}
	var shop rubyShopObservation
	if err := json.Unmarshal(stdout.Bytes(), &shop); err != nil || shop.Dialog != "shop" || shop.QuickAscensionPrice != 500 {
		t.Fatal(err, shop)
	}
	if err := previewTimelapse(t.Context(), timelapseInputs{screenshot: path}, path, nil, options, 0); err == nil {
		t.Fatal("allowed overwriting the shop input")
	}
	if err := previewTimelapse(t.Context(), timelapseInputs{screenshot: filepath.Join(dir, "heroes.png")}, "", &stdout, options, 0); err == nil {
		t.Fatal("ordinary game mistaken for an offer")
	}
}
