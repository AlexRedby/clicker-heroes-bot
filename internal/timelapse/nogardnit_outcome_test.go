package timelapse

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
)

func clickerExport(t *testing.T, build string, advance int, edit func(map[string]any)) []byte {
	t.Helper()
	return hybridExport(t, func(s map[string]any) {
		s["readPatchNumber"] = build
		s["currentZoneHeight"] = 40 + advance
		if advance > 0 {
			s["rubies"] = 600
		}
		s["ancients"].(map[string]any)["ancients"].(map[string]any)["32"].(map[string]any)["level"] = "1e15"
		if edit != nil {
			edit(s)
		}
	})
}

func TestSteamTimelapseFarmingAndReassignedClickers(t *testing.T) {
	pool := ClickerPool{Free: 2, Owned: 4}
	save := func(progress, highest, placements, start int) []byte {
		return clickerExport(t, SteamBuild, progress, func(s map[string]any) {
			s["highestFinishedZone"] = highest
			s["numTimesAutoclickerPlaced"] = placements
			s["stats"].(map[string]any)["currentAscension"].(map[string]any)["startTime"] = start
		})
	}
	before := save(0, 100, 8, 2000)
	preview := PreviewNogardnit(t.Context(), before, pool, map[int]int{8: 100})
	if preview.StartZone != 101 || len(preview.Offers) != 1 {
		t.Fatal(preview)
	}
	strategy, err := PlanStrategy(t.Context(), before, ancientcalc.BuildOptions{}, StrategyEvidence{})
	if err != nil || strategy.State.Zone != 40 || len(strategy.Forecast.Rows) == 0 || strategy.Forecast.Rows[0].StartZone != 101 {
		t.Fatal(err, strategy.Forecast.Rows)
	}
	compare := func(placements, start int) (OfferOutcome, error) {
		return CompareOfferWithPool(t.Context(), before, save(100, 139, placements, start), 8, 100, &pool)
	}
	out, err := compare(8, 2000)
	if err != nil || len(out.Nogardnit.Scenarios) != 3 || out.Nogardnit.Scenarios[1].Zones != preview.Offers[0].ObservedPoolZones {
		t.Fatal(err, out.Nogardnit)
	}
	out, err = compare(9, 2000)
	if err != nil || out.RubyDebit != 100 || len(out.Nogardnit.Scenarios) != 0 || !strings.Contains(out.Nogardnit.Conclusion, "placement counter") {
		t.Fatal(err, out.Nogardnit)
	}
	if _, err = compare(8, 2001); err == nil || !strings.Contains(err.Error(), "current run") {
		t.Fatal("mixed runs", err)
	}
}

func TestOfferPoolUsesSavedDamageOnly(t *testing.T) {
	for _, build := range []string{QuickAscensionBuild, SteamBuild} {
		t.Run(build, func(t *testing.T) {
			before := clickerExport(t, build, 0, nil)
			original := bytes.Clone(before)
			pool := ClickerPool{Free: 2, Owned: 4}
			compare := func(delta int) *NogardnitComparison {
				t.Helper()
				out, err := CompareOfferWithPool(t.Context(), before, clickerExport(t, build, delta, nil), 8, 100, &pool)
				if err != nil || out.Nogardnit == nil || out.RubyDebit != 100 || out.ZoneDelta != int64(delta) {
					t.Fatal(err, out)
				}
				if !bytes.Equal(before, original) {
					t.Fatal("modified export")
				}
				return out.Nogardnit
			}
			n := compare(120)
			if n.ReferenceOnly != (build == SteamBuild) || n.Observed != pool || len(n.Scenarios) != 3 {
				t.Fatal(n)
			}
			no, observed, all := n.Scenarios[0], n.Scenarios[1], n.Scenarios[2]
			if no.Free != 0 || observed.Free != 2 || all.Free != 4 || no.Multiplier != "1" ||
				!(no.Zones < observed.Zones && observed.Zones <= all.Zones) || observed.Difference != 120-int64(observed.Zones) {
				t.Fatal(n)
			}
			if got := compare(observed.Zones); !strings.Contains(got.Conclusion, "observed pool model") || got.Scenarios[1].Difference != 0 {
				t.Fatal(got)
			}
			if got := compare(no.Zones); !strings.Contains(got.Conclusion, "no-bonus model") {
				t.Fatal(got)
			}
			pool.Free = pool.Owned
			if got := compare(90); len(got.Scenarios) != 2 || got.Scenarios[1].Zones != all.Zones {
				t.Fatal(got)
			}
			pool.Free = 0
			if got := compare(no.Zones); len(got.Scenarios) != 2 || !strings.Contains(got.Conclusion, "no free clicker") {
				t.Fatal(got)
			}
		})
	}
}

func TestOfferPoolDoesNotAttributeTiedModels(t *testing.T) {
	c := NogardnitComparison{Observed: ClickerPool{Free: 2, Owned: 4}, Scenarios: []NogardnitScenario{
		{Free: 0, Zones: 390, Difference: 10}, {Free: 2, Zones: 400}, {Free: 4, Zones: 400},
	}}
	if got := c.conclusion(); !strings.Contains(got, "both match") {
		t.Fatal(got)
	}
	c.Scenarios[1].Zones, c.Scenarios[1].Difference = 395, 5
	if got := c.conclusion(); !strings.Contains(got, "only the all-free") {
		t.Fatal(got)
	}
}

func TestOfferPoolInconclusiveDamage(t *testing.T) {
	capped := func(s map[string]any) {
		h := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
		h["41"].(map[string]any)["level"] = 10000000
	}
	pool := &ClickerPool{Free: 2, Owned: 4}
	before, after := clickerExport(t, QuickAscensionBuild, 0, capped), clickerExport(t, QuickAscensionBuild, 80, capped)
	out, err := CompareOfferWithPool(nil, before, after, 8, 100, pool)
	if err != nil || out.Nogardnit == nil || len(out.Nogardnit.Scenarios) != 3 || !strings.Contains(out.Nogardnit.Conclusion, "same gain") {
		t.Fatal(err, out.Nogardnit)
	}
}

func TestOfferPoolBadEvidenceKeepsIndependentReceipt(t *testing.T) {
	const build = QuickAscensionBuild
	before := clickerExport(t, build, 0, nil)
	for _, tc := range []struct {
		name string
		pool ClickerPool
		edit func(map[string]any)
	}{
		{"ownership mismatch", ClickerPool{1, 3}, nil},
		{"invalid free count", ClickerPool{5, 4}, nil},
		{"unknown relics", ClickerPool{1, 4}, func(s map[string]any) { delete(s, "items") }},
		{"hero changed", ClickerPool{1, 4}, func(s map[string]any) {
			s["heroCollection"].(map[string]any)["heroes"].(map[string]any)["41"].(map[string]any)["level"] = 4501
		}},
		{"hero souls changed", ClickerPool{1, 4}, func(s map[string]any) { s["heroSouls"] = "1000001.00000000001" }},
		{"upgrade changed", ClickerPool{1, 4}, func(s map[string]any) { delete(s["upgrades"].(map[string]bool), "196") }},
		{"permanent damage changed", ClickerPool{1, 4}, func(s map[string]any) { s["paidForRubyMultiplier"] = true }},
		{"invalid level key", ClickerPool{1, 4}, func(s map[string]any) {
			s["ancients"].(map[string]any)["ancients"].(map[string]any)["032"] = map[string]any{"level": "42"}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			old := before
			if tc.name == "invalid level key" {
				old = clickerExport(t, build, 0, tc.edit)
			}
			out, err := CompareOfferWithPool(t.Context(), old, clickerExport(t, build, 500, tc.edit), 8, 100, &tc.pool)
			if err != nil || out.ZoneDelta != 500 || out.RubyDebit != 100 || out.Nogardnit == nil || len(out.Nogardnit.Scenarios) != 0 || out.Nogardnit.Conclusion == "" {
				t.Fatal(err, out, out.Nogardnit)
			}
		})
	}
	after := clickerExport(t, build, 500, nil)
	if out, err := CompareOfferWithPool(t.Context(), before, after, 8, 100, nil); err != nil || out.Nogardnit != nil {
		t.Fatal(err, out)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CompareOfferWithPool(ctx, before, after, 8, 100, &ClickerPool{2, 4}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}
