package bot

import (
	"strings"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/timelapse"
)

func TestTimelapseOfferReport(t *testing.T) {
	row := timelapse.Row{Hours: 24, Rubies: 200, StartZone: 10000, Zone: 90000}
	preview := &timelapsePreview{Strategy: timelapse.Strategy{
		State:    ancientcalc.TimelapseState{Rubies: 210, AutoClickers: 3},
		Estimate: &timelapse.BenefitEstimate{ActiveZonesPerHour: 40000, SecondsSaved: 7200},
		Gilds:    &ancientcalc.GildPlan{MoveGilds: 1},
		GildEconomics: &timelapse.GildEconomics{
			Reasons: []string{"saved hero damage upgrades are incomplete or inconsistent"},
			ConditionalEstimate: &timelapse.ConditionalGildEstimate{
				AdditionalZones: 80,
				Scope:           "saved hero levels and purchased upgrades",
			},
		},
		Blocked: []string{
			"paid confirmation, cancellation and outcome are not verified",
			"paid automation requires an explicit finite persisted ruby allowance",
			"fresh same-export shared-frame Auto Clicker evidence required",
			"Hybrid Ancient purchases remain unapplied",
		},
	}}
	preview.State.Build = timelapse.SteamBuild
	preview.State.Ancients = map[string]string{"32": "1"}
	preview.State.Outsiders = map[string]string{"1": "0"}
	preview.Nogardnit = timelapse.EstimateNogardnit(preview.State)
	ui := rubyShopObservation{Dialog: "timelapse", Rubies: 205, Clickers: &timelapse.ClickerPool{Free: 1, Owned: 3}, TimelapsePrices: map[int]int{8: 100, 24: 220}}
	summary := new(timelapseCheck).summary(preview, row)
	if !strings.Contains(summary, "conditional comparison +80 zones (saved hero levels and purchased upgrades)") {
		t.Error(summary)
	}
	got := timelapseOfferReport(preview, row, ui, "no allowance")
	for _, want := range []string{
		"Timelapse 24h offer preview", "displayed price 220 rubies (no allowance)", "forecast used 200 rubies",
		"ruby balance mismatch (shop 205, save 210)", "insufficient rubies in save and shop",
		"80000 zones", "2h0m0s at the measured Active speed", "1 free / 3 owned", "estimated Nogardnit idle DPS x1.1 (x1.3 with all free)",
		"Hybrid Ancient purchases remain unapplied", "native Nogardnit behavior unverified",
		"saved hero damage upgrades are incomplete or inconsistent", "conditional comparison +80 zones (saved hero levels and purchased upgrades)",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	for _, unwanted := range []string{"\n", "paid confirmation", "paid automation", "same-export"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in %q", unwanted, got)
		}
	}
}

func TestTimelapseReportsSeparateIdealAndSavedLevelEstimates(t *testing.T) {
	row := timelapse.Row{StartZone: 40, Zone: 20040, Hours: 8, Rubies: 100}
	preview := &timelapsePreview{Strategy: timelapse.Strategy{
		Gilds: &ancientcalc.GildPlan{MoveGilds: 2, Cost: "160"},
		GildEconomics: &timelapse.GildEconomics{
			BenefitKnown: true, WithoutTransfer: timelapse.GildScenario{Zones: 8470},
			WithTransfer: &timelapse.GildScenario{Zones: 8570}, AdditionalZones: 100,
		},
	}}
	reports := func() []string {
		return []string{
			new(timelapseCheck).summary(preview, row),
			timelapseOfferReport(preview, row, rubyShopObservation{}, ""),
		}
	}
	for _, got := range reports() {
		for _, want := range []string{"up to 20000 zones", "8470 zones without moving gilds", "8570 after transfer", "+100 zones for 160 Hero Souls"} {
			if !strings.Contains(got, want) {
				t.Errorf("missing %q in %q", want, got)
			}
		}
	}
	preview.Gilds.MoveGilds = 0
	preview.GildEconomics.WithTransfer = nil
	for _, got := range reports() {
		if !strings.Contains(got, "estimated 8470 zones") || strings.Contains(got, "transfer") || strings.Contains(got, "160 Hero Souls") {
			t.Error(got)
		}
	}
}

func TestTimelapseOfferReportMissingPriceAndActiveSpeed(t *testing.T) {
	row := timelapse.Row{Hours: 8, Rubies: 100, StartZone: 1000, Zone: 24000}
	preview := &timelapsePreview{Strategy: timelapse.Strategy{
		State:    ancientcalc.TimelapseState{Rubies: 60, AutoClickers: 2},
		Estimate: &timelapse.BenefitEstimate{Zones: 23000},
		Blocked: []string{
			"fresh same-export shared-frame Auto Clicker evidence required",
			"measured Active return speed required",
			"hero and gild preparation unavailable: unsupported hero catalog for this build",
		},
	}}
	ui := rubyShopObservation{Dialog: "timelapse", Rubies: 60, TimelapsePrices: map[int]int{24: 200}}
	got := timelapseOfferReport(preview, row, ui, "within limits")
	for _, want := range []string{
		"displayed price unavailable", "23000 zones", "2 owned, free count unavailable", "same-export shared-frame Auto Clicker evidence required",
		"measured Active return speed required", "unsupported hero catalog for this build",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("missing %q in %q", want, got)
		}
	}
	for _, unwanted := range []string{"rubies (", "within limits", "equivalent to", "ruby balance mismatch"} {
		if strings.Contains(got, unwanted) {
			t.Errorf("unexpected %q in %q", unwanted, got)
		}
	}
}
