package bot

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/timelapse"
)

func offerTestExport(t *testing.T, build string, rubies, zone, resets int, souls string) []byte {
	t.Helper()
	return editedOfferExport(t, build, rubies, zone, resets, souls, nil)
}

func editedOfferExport(t *testing.T, build string, rubies, zone, resets int, souls string, edit func(map[string]any)) []byte {
	t.Helper()
	save := timelapseFixture(t)
	save["readPatchNumber"], save["transcensionTimestamp"] = build, 10
	save["numAscensionsThisTranscension"], save["timelapses"] = resets, 0
	save["stats"] = map[string]any{"currentAscension": map[string]any{"id": 1, "transcensionId": 4, "startTime": 2000, "heroSoulsStart": "2.339e58"}, "currentTranscension": map[string]any{"id": 4}}
	save["rubies"], save["currentZoneHeight"], save["numWorldResets"] = rubies, zone, resets
	save["heroSouls"], save["transcendent"], save["ancientSoulsTotal"] = souls, true, 310
	save["ancients"].(map[string]any)["ancients"].(map[string]any)["32"] = map[string]any{"level": 1, "spentHeroSouls": 1}
	save["outsiders"].(map[string]any)["outsiders"].(map[string]any)["1"] = map[string]any{"level": 0}
	save["items"] = map[string]any{"equipmentSlots": 4, "items": map[string]any{}, "slots": map[string]any{}}
	heroes := map[string]any{}
	for id := 1; id <= 54; id++ {
		level := 0
		if id == 1 {
			level = 1000
		}
		heroes[strconv.Itoa(id)] = map[string]any{"id": id, "uid": id, "level": level, "locked": level == 0, "epicLevel": 0}
	}
	save["heroCollection"], save["upgrades"] = map[string]any{"heroes": heroes}, map[string]bool{}
	if edit != nil {
		edit(save)
	}
	raw, err := json.Marshal(save)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(base64.StdEncoding.EncodeToString(raw))
}

func steamOfferSave(t *testing.T, rubies int) []byte {
	t.Helper()
	encoded := offerTestExport(t, timelapse.SteamBuild, rubies, 40, 4, "1000")
	raw, err := base64.StdEncoding.DecodeString(string(encoded))
	if err != nil {
		t.Fatal(err)
	}
	var save map[string]any
	if err := json.Unmarshal(raw, &save); err != nil {
		t.Fatal(err)
	}
	save["stats"].(map[string]any)["currentAscension"].(map[string]any)["heroSoulsStart"] = "1e400"
	save["highestFinishedZone"] = 40
	// Cid alone deals no passive damage during a Timelapse.
	treebeast := save["heroCollection"].(map[string]any)["heroes"].(map[string]any)["2"].(map[string]any)
	treebeast["level"], treebeast["locked"] = 5, false
	raw, err = json.Marshal(save)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(base64.StdEncoding.EncodeToString(raw))
}

func TestSteamHeroRequirementsPreviewAndLiveReports(t *testing.T) {
	path := filepath.Join(t.TempDir(), "steam.txt")
	data := steamOfferSave(t, 700)
	if err := os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	var report bytes.Buffer
	if err := previewTimelapse(t.Context(), timelapseInputs{save: path}, "", &report, ancientcalc.BuildOptions{Reserve: "50%"}, 0); err != nil {
		t.Fatal(err)
	}
	var v timelapsePreview
	if err := json.Unmarshal(report.Bytes(), &v); err != nil {
		t.Fatal(err)
	}
	h := v.HeroRequirements
	if !v.PreviewOnly || h == nil || !h.ReferenceOnly || len(h.Levels) != 1 || !h.Levels[0].Locked || len(h.Upgrades) == 0 ||
		v.HybridPreparation != nil || v.Gilds != nil || v.GildEconomics != nil {
		t.Fatal(v.GildError, v.Forecast.Rows, h)
	}
	row := v.Forecast.Rows[0]
	check := timelapseCheck{wallet: v.State}
	ui := rubyShopObservation{Dialog: "timelapse", Rubies: 700, TimelapsePrices: map[int]int{row.Hours: row.Rubies}}
	v.planPreparation(ui, &timelapse.ClickerPool{Free: 3, Owned: 3}, nil)
	for _, msg := range []string{check.summary(&v, row), timelapseOfferReport(&v, row, ui, "")} {
		if !strings.Contains(msg, "reference only") || !strings.Contains(msg, h.Levels[0].Name+" level 0") || !strings.Contains(msg, "(locked)") ||
			!strings.Contains(msg, fmt.Sprint(h.Upgrades)) || strings.Contains(msg, "move_gilds") || strings.Contains(msg, "summon_all") {
			t.Error(msg)
		}
	}
	if b, err := os.ReadFile(path); err != nil || !bytes.Equal(b, data) {
		t.Fatal("reference check changed the export", err)
	}
}

func TestQuickOfferComparisonKeepsSteamAdvisory(t *testing.T) {
	for _, build := range []string{timelapse.QuickAscensionBuild, timelapse.SteamBuild, "unknown"} {
		t.Run(build, func(t *testing.T) {
			data := offerTestExport(t, build, 700, 40, 4, "1000")
			p, err := calculateTimelapsePreview(t.Context(), ancientcalc.DecodeSave(t.Context(), data), ancientcalc.BuildOptions{Reserve: "100%"}, 0)
			if err != nil {
				t.Fatal(err)
			}
			native := build == timelapse.QuickAscensionBuild
			if (p.QuickAscension != nil) != native || (p.QuickAscensionError == "") != native || p.QuickComparison != nil {
				t.Fatalf("unexpected reward policy on %s: %v, %q", build, p.QuickAscension, p.QuickAscensionError)
			}
			ui := rubyShopObservation{Dialog: "shop", Rubies: 700, QuickAscensionPrice: 500, QuickAscensionReward: "7"}
			p.observeShop(ui)
			if build == "unknown" {
				if p.QuickComparison != nil || p.Nogardnit != nil {
					t.Fatal("compared an unknown build")
				}
				return
			}
			if p.Nogardnit == nil || p.Nogardnit.WithAllFree != "1.3" || p.Nogardnit.WithOneFree != "1.1" {
				t.Fatalf("idle estimate did not use saved levels: %+v", p.Nogardnit)
			}
			q := p.QuickComparison
			if q == nil || q.MatchesDisplay || q.ReferenceOnly == native || q.ModelBuild != timelapse.QuickAscensionBuild ||
				!strings.Contains(p.quickOfferReport(), "differs") {
				t.Fatalf("missing mismatch on %s: %+v", build, q)
			}
			ui.Rubies++
			p.observeShop(ui)
			if p.QuickComparison != nil || !strings.Contains(p.quickOfferReport(), "balance changed") {
				t.Fatal("compared an offer from a different wallet")
			}
		})
	}
}

func TestSavedOfferComparesDisplayedPriceAndSelectedDuration(t *testing.T) {
	const build = timelapse.SteamBuild
	before := ancientcalc.DecodeSave(t.Context(), offerTestExport(t, build, 700, 40, 4, "1000"))
	after := ancientcalc.DecodeSave(t.Context(), offerTestExport(t, build, 563, 59, 4, "1000"))
	p := timelapsePreview{Strategy: timelapse.Strategy{
		State:    rubyBudgetState("1/4", 40),
		Forecast: timelapse.Forecast{FirstIdleGain: 90000, Rows: []timelapse.Row{{Hours: 24}}},
	}}
	p.State.Rubies = 700
	ui := rubyShopObservation{Dialog: "timelapse", Rubies: 700, TimelapsePrices: map[int]int{8: 137, 24: 200}}
	p.observeShop(ui)
	for _, hours := range []int{0, 12, 24, 168} {
		if err := p.compareOutcome(t.Context(), before, after, hours); err == nil || p.Outcome != nil {
			t.Fatalf("accepted unobserved, mismatched or unsupported offer %dh", hours)
		}
	}
	if err := p.compareOutcome(t.Context(), before, after, 8); err != nil {
		t.Fatal(err)
	}
	if got := p.Outcome; got == nil || got.Hours != 8 || got.RubyDebit != 137 || got.ZoneDelta != 19 ||
		got.ForecastZones == nil || *got.ForecastZones != 36000 || got.ZonesMinusForecast == nil || *got.ZonesMinusForecast != -35981 {
		t.Fatalf("wrong comparison: %+v", got)
	}
	ui.Rubies = 699
	p.observeShop(ui)
	if err := p.compareOutcome(t.Context(), before, after, 8); err == nil {
		t.Fatal("used a mismatched screenshot")
	}
}

func TestSavedOfferQuickAscensionUsesActualCredit(t *testing.T) {
	const build = timelapse.SteamBuild
	before := ancientcalc.DecodeSave(t.Context(), offerTestExport(t, build, 700, 40, 4, "1000.25"))
	after := ancientcalc.DecodeSave(t.Context(), offerTestExport(t, build, 200, 40, 5, "42500289256561.25"))
	p := timelapsePreview{steamReference: "43000000000000"}
	p.State.Rubies, p.State.Build = 700, build
	for _, reward := range []string{"4.250e13", "4.300e13"} {
		ui := rubyShopObservation{Dialog: "shop", Rubies: 700, QuickAscensionPrice: 500, QuickAscensionReward: reward}
		p.observeShop(ui)
		if err := p.compareOutcome(t.Context(), before, after, 0); err != nil {
			t.Fatal(err)
		}
		if got := p.Outcome; got == nil || got.HeroSoulsDelta != "42500289255561" || got.SoulCreditMatchesDisplay == nil ||
			*got.SoulCreditMatchesDisplay != (reward == "4.250e13") || *got.SoulCreditMatchesDisplay == p.QuickComparison.MatchesDisplay ||
			got.ForecastZones != nil {
			t.Fatalf("display comparison used a forecast instead of the saved credit: %+v", got)
		}
	}
}

func TestSteamQuickAscensionMatchesDisplayButNotExactCredit(t *testing.T) {
	const build = timelapse.SteamBuild
	before := ancientcalc.DecodeSave(t.Context(), offerTestExport(t, build, 700, 40, 4, "2"))
	raw := offerTestExport(t, build, 200, 40, 5, "4.2500289255561e13")
	after := ancientcalc.DecodeSave(t.Context(), raw)
	p := timelapsePreview{steamReference: "42500289255561"}
	p.State.Rubies, p.State.Build = 700, build
	p.observeShop(rubyShopObservation{Dialog: "shop", Rubies: 700, QuickAscensionPrice: 500, QuickAscensionReward: "4.250e13"})
	options := ancientcalc.BuildOptions{Mode: ancientcalc.HybridBuild, HybridRatio: "0.5", Reserve: "10%"}
	if err := p.comparePurchase(t.Context(), before, after, 0, nil, options); err != nil || p.Outcome.ActiveAfter != nil {
		t.Fatal("missing receipt must only produce a comparison", err)
	}
	ui := &rubyDialogObservation{Dialog: rubyResult, Kind: rubyQuick, HeroSoulsReward: "4.250e13"}
	if err := p.comparePurchase(t.Context(), before, after, 0, ui, options); err != nil {
		t.Fatal(err)
	}
	active := p.Outcome.ActiveAfter
	if active == nil || active.Mode != ancientcalc.ActiveBuild || active.HybridRatio != "" ||
		active.Plan.Ascensions != 5 || active.Plan.Souls != "42500289255561" || active.Plan.Reserve != "4250028925556.1" ||
		active.SaveHash != fmt.Sprintf("%x", sha256.Sum256(raw)) || len(active.Plan.Rows) == 0 {
		t.Fatal("expected Active allocation from the credited wallet with the requested reserve", p.Outcome.ActiveAfterError)
	}
	if q := p.QuickComparison; q == nil || !q.ReferenceOnly || !q.MatchesDisplay || p.Outcome.CreditMinusEstimate != "-2" || p.Outcome.HeroSoulsDelta != "42500289255559" {
		t.Fatalf("rounded offer hid difference between credit and forecast: %+v", p.Outcome)
	}
	if w := p.Outcome.QuickWallet; w == nil || w.Before != "2" || w.After != active.Plan.Souls ||
		w.Discarded != "startingBalance" || w.EstimatedAfter != w.After || w.AfterMinusEstimate != "0" {
		t.Fatalf("unexpected wallet comparison: %+v", w)
	}
}

func TestSteamQuickWalletAtDisplayBoundary(t *testing.T) {
	for _, tc := range []struct {
		before, after, shown, estimate string
		blocked                        bool
	}{
		{"2", "10005000000001", "1.001e13", "10005000000001", false},
		{"1e11", "1e11", "7", "7", true},
	} {
		const build = timelapse.SteamBuild
		before := ancientcalc.DecodeSave(t.Context(), offerTestExport(t, build, 700, 40, 4, tc.before))
		after := ancientcalc.DecodeSave(t.Context(), offerTestExport(t, build, 200, 40, 5, tc.after))
		p := timelapsePreview{steamReference: tc.estimate}
		p.State.Rubies, p.State.Build = 700, build
		p.observeShop(rubyShopObservation{Dialog: "shop", Rubies: 700, QuickAscensionPrice: 500, QuickAscensionReward: tc.shown})
		ui := rubyDialogObservation{Dialog: rubyResult, Kind: rubyQuick, HeroSoulsReward: tc.shown}
		if err := p.comparePurchase(t.Context(), before, after, 0, &ui, ancientcalc.BuildOptions{}); err != nil {
			t.Fatal(tc, err)
		}
		o := p.Outcome
		if o.NativeResult == nil || *o.SoulCreditMatchesDisplay || o.QuickWallet.AfterMinusEstimate != "0" ||
			(o.ActiveAfter == nil) != tc.blocked || (o.ActiveAfterError != "") != tc.blocked {
			t.Fatal(tc, o)
		}
		ui.HeroSoulsReward = "8"
		if err := p.comparePurchase(t.Context(), before, after, 0, &ui, ancientcalc.BuildOptions{}); err == nil {
			t.Fatal("mismatched receipt", tc)
		}
	}
}

func TestQuickReplanRequiresMatchingReceiptAndCompleteEvidence(t *testing.T) {
	const build = timelapse.QuickAscensionBuild
	before := ancientcalc.DecodeSave(t.Context(), offerTestExport(t, build, 700, 40, 4, "1"))
	after := ancientcalc.DecodeSave(t.Context(), offerTestExport(t, build, 200, 40, 5, "1001"))
	p := timelapsePreview{}
	p.State.Rubies, p.State.Build = 700, build
	p.observeShop(rubyShopObservation{Dialog: "shop", Rubies: 700, QuickAscensionPrice: 500, QuickAscensionReward: "1000"})
	ui := rubyDialogObservation{Dialog: rubyResult, Kind: rubyQuick, HeroSoulsReward: "1000"}
	options := ancientcalc.BuildOptions{Reserve: "10%"}
	if err := p.comparePurchase(t.Context(), before, after, 0, &ui, options); err != nil ||
		p.Outcome.ActiveAfter == nil || p.Outcome.ActiveAfter.Plan.Souls != "1001" {
		t.Fatal("matching receipt did not produce a plan", err)
	}
	ui.HeroSoulsReward = "1001"
	if err := p.comparePurchase(t.Context(), before, after, 0, &ui, options); err == nil || p.Outcome.ActiveAfter != nil {
		t.Fatal("previous plan survived a mismatched receipt")
	}
	ui.HeroSoulsReward = "1000"
	options.Reserve = "invalid"
	if err := p.comparePurchase(t.Context(), before, after, 0, &ui, options); err != nil ||
		p.Outcome.NativeResult == nil || p.Outcome.ActiveAfter != nil || p.Outcome.ActiveAfterError == "" {
		t.Fatal("planning error lost the valid receipt", err)
	}
}

func TestSavedOfferRequiresAllInputs(t *testing.T) {
	for _, in := range []timelapseInputs{
		{afterSave: "after"}, {afterSave: "after", save: "before"}, {afterSave: "after", screenshot: "shop"}, {hours: 8},
	} {
		var out bytes.Buffer
		if err := previewTimelapse(t.Context(), in, "", &out, ancientcalc.BuildOptions{}, 0); err == nil ||
			!strings.Contains(err.Error(), "-after-save") || out.Len() != 0 {
			t.Fatalf("did not reject incomplete comparison: %v", err)
		}
	}
}

func TestNativeOfferResultIsSeparateFromSavedMovement(t *testing.T) {
	price, counter := 100, int64(1)
	p := timelapsePreview{Shop: &rubyShopObservation{Dialog: "timelapse", Rubies: 700, TimelapsePrices: map[int]int{8: price}}}
	p.Outcome = &offerComparison{OfferOutcome: timelapse.OfferOutcome{Kind: rubyTimelapse, Hours: 8, ZoneDelta: 182, RubyDebit: uint64(price), TimelapsesCounterDelta: &counter}}
	wallet, zones := 600, 156
	ui := rubyDialogObservation{Dialog: rubyResult, Kind: rubyTimelapse, Rubies: &wallet, ZonesBeaten: &zones, HeroSoulsReward: "9.154e6", GoldReward: "1.387e50"}
	for _, bad := range []rubyDialogObservation{{Dialog: rubyConfirm, Kind: rubyTimelapse}, {Dialog: rubyResult, Kind: rubyQuick}, {Dialog: rubyResult, Kind: rubyTimelapse, Rubies: &wallet}, {Dialog: rubyResult, Kind: rubyTimelapse, ZonesBeaten: &zones}} {
		if err := p.observeReceipt(bad); err == nil || p.Outcome.NativeResult != nil {
			t.Fatalf("accepted unrelated result %+v", bad)
		}
	}
	wallet++
	if err := p.observeReceipt(ui); err == nil {
		t.Fatal("ignored mismatched debit")
	}
	wallet--
	counter++
	if err := p.observeReceipt(ui); err == nil {
		t.Fatal("ignored duplicate Timelapses")
	}
	counter--
	if err := p.observeReceipt(ui); err != nil {
		t.Fatal(err)
	}
	o := p.Outcome
	if o.NativeResult == nil || *o.NativeResult.ZonesBeaten != 156 || o.ZonesOutsideResult == nil || *o.ZonesOutsideResult != 26 || o.ZoneDelta != 182 || len(o.Limitations) == 0 {
		t.Fatalf("mixed native reward and saved movement: %+v", o)
	}
}

func TestTimelapseReceiptChecksClickerEvidenceWithoutLosingThePurchase(t *testing.T) {
	partial := timelapse.ClickerPool{Free: 1, Owned: 3}
	all := timelapse.ClickerPool{Free: 3, Owned: 3}
	for _, tc := range []struct {
		name    string
		initial timelapse.ClickerPool
		final   *timelapse.ClickerPool
		saved   int64
		want    string
	}{
		{"matching partial pool", partial, &partial, 156, "model match"},
		{"hidden", partial, nil, 156, "unavailable"},
		{"changed", partial, &all, 156, "changed"},
		{"other zones", partial, &partial, 182, "outside"},
		{"rollback", partial, &partial, 155, "outside"},
		{"all free", all, &all, 156, "all Auto Clickers were free"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := &timelapse.NogardnitComparison{Observed: tc.initial, Conclusion: "model match",
				Scenarios: []timelapse.NogardnitScenario{{Free: 0, Zones: 151}, {Free: tc.initial.Free, Zones: 156}}}
			p := timelapsePreview{Shop: &rubyShopObservation{Dialog: rubyTimelapse, Rubies: 700, Clickers: &tc.initial}}
			p.Outcome = &offerComparison{OfferOutcome: timelapse.OfferOutcome{Kind: rubyTimelapse, Hours: 8, RubyDebit: 100, ZoneDelta: tc.saved, Nogardnit: c}}
			wallet, zones := 600, 156
			ui := rubyDialogObservation{Dialog: rubyResult, Kind: rubyTimelapse, Rubies: &wallet, ZonesBeaten: &zones, Clickers: tc.final}
			if err := p.observeReceipt(ui); err != nil || p.Outcome.NativeResult == nil || *p.Outcome.ZonesOutsideResult != tc.saved-156 ||
				len(c.Scenarios) != 2 || !strings.Contains(c.Conclusion, tc.want) {
				t.Fatal("unexpected receipt or attribution", err, c)
			}
		})
	}
}

func TestQuickResultMatchesBothOfferAndCredit(t *testing.T) {
	match := true
	p := timelapsePreview{Shop: &rubyShopObservation{Dialog: "shop", QuickAscensionReward: "4.250e13"}}
	p.Outcome = &offerComparison{OfferOutcome: timelapse.OfferOutcome{Kind: rubyQuick, RubyDebit: 500, HeroSoulsDelta: "42500289255559"}, SoulCreditMatchesDisplay: &match}
	ui := rubyDialogObservation{Dialog: rubyResult, Kind: rubyQuick, HeroSoulsReward: "4.817e13"}
	if err := p.observeReceipt(ui); err == nil {
		t.Fatal("accepted a different Quick Ascension")
	}
	ui.HeroSoulsReward = "4.250e13"
	match = false
	if err := p.observeReceipt(ui); err == nil {
		t.Fatal("accepted a different shop offer")
	}
	match = true
	if err := p.observeReceipt(ui); err != nil || p.Outcome.NativeResult == nil || p.Outcome.ZonesOutsideResult != nil {
		t.Fatalf("Quick Ascension receipt: %v", err)
	}
}

func TestTimelapseLogRequiresPairedInputs(t *testing.T) {
	for _, in := range []timelapseInputs{
		{playerLog: "Player.log", hours: 8},
		{playerLog: "Player.log", save: "before", afterSave: "after", screenshot: "offer", purchaseResult: "result"},
	} {
		var out bytes.Buffer
		if err := previewTimelapse(t.Context(), in, "", &out, ancientcalc.BuildOptions{}, 0); err == nil ||
			!strings.Contains(err.Error(), "-timelapse-log") || out.Len() != 0 {
			t.Fatalf("unpaired log: %v", err)
		}
	}
}

func TestSteamTimelapseLogNativeScreens(t *testing.T) {
	dir := os.Getenv("RUBY_DIALOG_FIXTURES")
	if dir == "" {
		t.Skip("local purchase dialogs unavailable")
	}
	requireOCR(t)
	tmp := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(tmp, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	save := func(name string, rubies, zone, count int) string {
		t.Helper()
		return write(name, editedOfferExport(t, timelapse.SteamBuild, rubies, zone, 4, "1000", func(s map[string]any) {
			s["highestFinishedZone"], s["timelapses"] = zone-1, count
		}))
	}
	log := []byte("private log detail\nCURRENT ZONE: 213\nTIMELAPSE ZONE: 370\n")
	in := timelapseInputs{save: save("before", 5233, 188, 0), afterSave: save("after", 5133, 370, 1),
		screenshot: filepath.Join(dir, "tl-offer.png"), purchaseResult: filepath.Join(dir, "tl-result.png"),
		confirmation: filepath.Join(dir, "tl-submit.png"), playerLog: write("Player.log", log), hours: 8}
	var out bytes.Buffer
	if err := previewTimelapse(t.Context(), in, "", &out, ancientcalc.BuildOptions{}, 0); err != nil {
		t.Fatal(err)
	}
	var report timelapsePreview
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || report.Outcome == nil || report.Outcome.LoggedTimelapse == nil || report.Outcome.NativeConfirmation == nil || report.Outcome.NativeConfirmation.Price != 100 ||
		report.Outcome.LoggedTimelapse.ZonesBefore != 26 || report.Outcome.LoggedTimelapse.StartZone != 214 ||
		bytes.Contains(out.Bytes(), []byte("private log detail")) || bytes.Contains(out.Bytes(), []byte("Player.log")) {
		t.Fatal("invalid log replay", err)
	}
	if err := previewTimelapse(t.Context(), in, in.playerLog, nil, ancientcalc.BuildOptions{}, 0); err == nil ||
		!strings.Contains(err.Error(), "overwrite") {
		t.Fatal("unprotected log", err)
	}
	if got, err := os.ReadFile(in.playerLog); err != nil || !bytes.Equal(got, log) {
		t.Fatal("input log changed")
	}
}

func TestRubyDialogPreviewOnly(t *testing.T) {
	var out bytes.Buffer
	if err := previewTimelapse(t.Context(), timelapseInputs{confirmation: "missing.png"}, "", &out, ancientcalc.BuildOptions{}, 0); err == nil || !strings.Contains(err.Error(), "-purchase-result") || out.Len() != 0 {
		t.Fatal("unpaired purchase confirmation", err)
	}
	if err := previewTimelapse(t.Context(), timelapseInputs{purchaseResult: "missing.png"}, "", &out, ancientcalc.BuildOptions{}, 0); err == nil || !strings.Contains(err.Error(), "-after-save") || out.Len() != 0 {
		t.Fatalf("unpaired receipt: %v", err)
	}
	dir := os.Getenv("RUBY_DIALOG_FIXTURES")
	if dir == "" {
		t.Skip("local purchase dialogs unavailable")
	}
	requireOCR(t)
	for _, tc := range []struct{ name, kind, dialog string }{{"tl-submit", rubyTimelapse, rubyConfirm}, {"tl-result", rubyTimelapse, rubyResult}, {"qa-submit", rubyQuick, rubyConfirm}, {"qa-result", rubyQuick, rubyResult}} {
		t.Run(tc.name, func(t *testing.T) {
			in := timelapseInputs{screenshot: filepath.Join(dir, tc.name+".png")}
			out.Reset()
			if err := previewTimelapse(t.Context(), in, "", &out, ancientcalc.BuildOptions{}, 0); err != nil {
				t.Fatal(err)
			}
			var result rubyDialogObservation
			if err := json.Unmarshal(out.Bytes(), &result); err != nil || result.Kind != tc.kind || result.Dialog != tc.dialog {
				t.Fatalf("preview = %s (%v)", out.Bytes(), err)
			}
			out.Reset()
			in.save = "unused.txt"
			if err := previewTimelapse(t.Context(), in, "", &out, ancientcalc.BuildOptions{}, 0); err == nil || !strings.Contains(err.Error(), "not an offer") || out.Len() != 0 {
				t.Fatalf("dialog treated as an offer: %v", err)
			}
		})
	}
}

func TestQuickReceiptNativeActivePlan(t *testing.T) {
	dir := os.Getenv("RUBY_DIALOG_FIXTURES")
	if dir == "" {
		t.Skip("local purchase dialogs unavailable")
	}
	requireOCR(t)
	write := func(name string, rubies, resets int, souls string) string {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		data := editedOfferExport(t, timelapse.SteamBuild, rubies, 40, resets, souls, func(s map[string]any) { s["highestFinishedZone"] = 39 })
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	in := timelapseInputs{
		save: write("before", 5733, 4, "2"), afterSave: write("after", 5233, 5, "4.2500289255561e13"),
		screenshot: filepath.Join(dir, "qa1-offer.png"), confirmation: filepath.Join(dir, "qa-submit.png"), purchaseResult: filepath.Join(dir, "qa-result.png"),
	}
	var buf bytes.Buffer
	if err := previewTimelapse(t.Context(), in, "", &buf, ancientcalc.BuildOptions{Mode: ancientcalc.HybridBuild}, 0); err != nil {
		t.Fatal(err)
	}
	var report timelapsePreview
	if err := json.Unmarshal(buf.Bytes(), &report); err != nil || !report.PreviewOnly || report.Outcome == nil ||
		report.Outcome.NativeResult == nil || report.Outcome.NativeConfirmation == nil || report.Outcome.NativeConfirmation.Price != 500 || report.Outcome.ActiveAfter == nil ||
		report.Outcome.ActiveAfter.Plan.Souls != "42500289255561" || report.Outcome.ActiveAfter.Mode != ancientcalc.ActiveBuild {
		t.Fatal("native Quick Ascension preview did not use the subsequent export", err)
	}
	// Always test collisions on a disposable copy of the input.
	data, err := os.ReadFile(in.confirmation)
	if err != nil {
		t.Fatal(err)
	}
	in.confirmation = filepath.Join(t.TempDir(), "prompt.png")
	if err := os.WriteFile(in.confirmation, data, 0600); err != nil {
		t.Fatal(err)
	}
	if err := previewTimelapse(t.Context(), in, in.confirmation, nil, ancientcalc.BuildOptions{}, 0); err == nil || !strings.Contains(err.Error(), "overwrite") {
		t.Fatal("unprotected prompt", err)
	}
	if got, err := os.ReadFile(in.confirmation); err != nil || !bytes.Equal(got, data) {
		t.Fatal("changed the confirmation screenshot")
	}
	in.confirmation = filepath.Join(dir, "tl-submit.png")
	buf.Reset()
	if err := previewTimelapse(t.Context(), in, "", &buf, ancientcalc.BuildOptions{}, 0); err == nil || buf.Len() != 0 {
		t.Fatal("accepted an unrelated confirmation", err)
	}
}

func TestShopOutcomeNativeScreensAndSyntheticSaves(t *testing.T) {
	dir := os.Getenv("CH_OFFER_SCREEN_DIR")
	if dir == "" {
		t.Skip("set CH_OFFER_SCREEN_DIR to replay local shop captures")
	}
	requireOCR(t)
	const build = timelapse.SteamBuild
	tmp := t.TempDir()
	write := func(name string, data []byte) string {
		t.Helper()
		path := filepath.Join(tmp, name)
		if err := os.WriteFile(path, data, 0600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	before := write("before", offerTestExport(t, build, 5679, 40, 4, "1000"))
	t.Run("no starting capital", func(t *testing.T) {
		noCapital := func(name string, rubies, zone int) string {
			data := offerTestExport(t, build, rubies, zone, 4, "1000")
			raw, err := base64.StdEncoding.DecodeString(string(data))
			if err != nil {
				t.Fatal(err)
			}
			raw = bytes.Replace(raw, []byte(`"heroSoulsStart":"2.339e58"`), []byte(`"heroSoulsStart":"0"`), 1)
			return write(name, []byte(base64.StdEncoding.EncodeToString(raw)))
		}
		in := timelapseInputs{
			save: noCapital("zero-before", 5679, 40), afterSave: noCapital("zero-after", 5579, 50),
			screenshot: filepath.Join(dir, "offer-durations.png"), hours: 8,
		}
		var buf bytes.Buffer
		if err := previewTimelapse(t.Context(), in, "", &buf, ancientcalc.BuildOptions{}, 0); err != nil {
			t.Fatal(err)
		}
		var report timelapsePreview
		if err := json.Unmarshal(buf.Bytes(), &report); err != nil || !report.PreviewOnly || report.ForecastError == "" ||
			report.Outcome == nil || report.Outcome.RubyDebit != 100 || report.Outcome.ZoneDelta != 10 ||
			report.Outcome.ForecastZones != nil || report.Outcome.ZonesMinusForecast != nil {
			t.Fatalf("zero-capital observation lost or given a forecast: %+v, %v", report.Outcome, err)
		}
	})
	for _, tc := range []struct {
		screen string
		hours  int
		after  []byte
	}{
		{"offer-durations.png", 8, offerTestExport(t, build, 5579, 50, 4, "1000")},
		{"offer-shop.png", 0, offerTestExport(t, build, 5179, 40, 5, "42500289256561")},
	} {
		t.Run(tc.screen, func(t *testing.T) {
			in := timelapseInputs{save: before, afterSave: write("after", tc.after), screenshot: filepath.Join(dir, tc.screen), hours: tc.hours}
			var buf bytes.Buffer
			options := ancientcalc.BuildOptions{Reserve: "100%"}
			if err := previewTimelapse(t.Context(), in, "", &buf, options, 0); err != nil {
				t.Fatal(err)
			}
			var report timelapsePreview
			if err := json.Unmarshal(buf.Bytes(), &report); err != nil || !report.PreviewOnly || report.Outcome == nil || report.Outcome.Hours != tc.hours || report.QuickAscension != nil {
				t.Fatalf("incomplete diagnostic preview: %+v, %v", report.Outcome, err)
			}
			if tc.hours > 0 {
				if got := report.Outcome; got.ZoneDelta != 10 || got.ForecastZones == nil || *got.ForecastZones != int64(report.Forecast.FirstIdleGain) {
					t.Fatal("missing immediate estimate on an ordinary progression row")
				}
			} else if report.Outcome.SoulCreditMatchesDisplay == nil || !*report.Outcome.SoulCreditMatchesDisplay || report.QuickComparison == nil || !report.QuickComparison.ReferenceOnly {
				t.Fatal("missing Quick Ascension diagnostic")
			}
			if err := previewTimelapse(t.Context(), in, in.afterSave, nil, options, 0); err == nil || !strings.Contains(err.Error(), "overwrite") {
				t.Fatal("allowed overwriting the subsequent export", err)
			}
			if data, err := os.ReadFile(in.afterSave); err != nil || !bytes.Equal(data, tc.after) {
				t.Fatal("modified an input export")
			}
		})
	}
}
