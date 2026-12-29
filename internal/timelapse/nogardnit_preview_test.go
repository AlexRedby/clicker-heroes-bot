package timelapse

import (
	"bytes"
	"testing"
)

// The saved interval included 26 zones of regular combat. A model starting
// anywhere in that gap should still reach the same boss on this short run.
// Keep only the damage and zone inputs, with a rounded synthetic wallet.
func savedSteamRoster(t *testing.T, start int, paid bool) []byte {
	t.Helper()
	return hybridExport(t, func(s map[string]any) {
		s["readPatchNumber"], s["currentZoneHeight"] = SteamBuild, start
		s["highestFinishedZone"] = start - 1
		s["stats"].(map[string]any)["currentAscension"].(map[string]any)["startTime"] = 2000
		s["timelapses"], s["numTimesAutoclickerPlaced"] = 0, 7
		if paid {
			s["rubies"], s["timelapses"] = 600, 1
		}
		s["heroSouls"], s["paidForRubyMultiplier"], s["autoclickers"] = "9.46e13", true, 3
		s["upgrades"] = map[string]bool{}
		heroes := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
		setup := map[string][2]int{"1": {5, 0}, "2": {4, 7}, "25": {22, 8}}
		for id, hero := range heroes {
			h := hero.(map[string]any)
			h["level"], h["epicLevel"] = setup[id][0], setup[id][1]
		}
		outsiders := s["outsiders"].(map[string]any)["outsiders"].(map[string]any)
		for id, level := range map[string]int{"3": 41, "6": 16, "8": 1, "9": 3} {
			outsiders[id].(map[string]any)["level"] = level
		}
		ancients := s["ancients"].(map[string]any)["ancients"].(map[string]any)
		for id, level := range map[string]int{"5": 1, "16": 308590, "17": 15, "18": 11, "21": 14, "28": 555, "32": 1} {
			ancients[id] = map[string]any{"level": level, "spentHeroSouls": 1}
		}
		s["items"] = map[string]any{"equipmentSlots": 4, "slots": map[string]int{"1": 1}, "items": map[string]any{
			"1": map[string]any{"uid": 1, "level": 1, "rarity": 1, "imageId": 1, "upgradeCount": 0,
				"bonusType1": 1, "bonus1Level": 80, "bonusType2": 0, "bonus2Level": 0,
				"bonusType3": 0, "bonus3Level": 0, "bonusType4": 0, "bonus4Level": 0},
		}}
	})
}

func TestSteamNogardnitReachesObservedBoss(t *testing.T) {
	for _, start := range []int{188, 214} {
		before := savedSteamRoster(t, start, false)
		p := PreviewNogardnit(t.Context(), before, ClickerPool{Free: 3, Owned: 3}, map[int]int{8: 100})
		if p == nil || !p.ReferenceOnly || len(p.Offers) != 1 {
			t.Fatalf("missing Steam comparison: %+v", p)
		}
		o := p.Offers[0]
		if start+o.NoBonusZones != 365 || start+o.ObservedPoolZones != 370 || o.DifferentFromAllFree || o.DistinctPartial != nil {
			t.Fatalf("start %d: %+v", start, o)
		}
	}
}

func TestNogardnitPreviewMatchesReceipt(t *testing.T) {
	for _, build := range []string{QuickAscensionBuild, SteamBuild} {
		t.Run(build, func(t *testing.T) {
			before := clickerExport(t, build, 0, nil)
			original := bytes.Clone(before)
			pool := ClickerPool{Free: 2, Owned: 4}
			// Only recognized and priced rows from this chooser, in display order.
			prices := map[int]int{168: 499, 24: 0, 8: 100, 9: 20}
			got := PreviewNogardnit(t.Context(), before, pool, prices)
			if got == nil || got.ModelBuild != QuickAscensionBuild || got.ReferenceOnly != (build == SteamBuild) ||
				got.Assumption == "" || got.Observed != pool || len(got.Offers) != 2 || got.Offers[0].Hours != 8 || got.Offers[1].Hours != 168 || got.Unavailable != "" {
				t.Fatal(got)
			}
			if got := PreviewNogardnit(t.Context(), before, pool, map[int]int{8: 0, 7: 100}); got != nil {
				t.Fatal("inferred missing prices", got)
			}
			for _, row := range got.Offers {
				after := clickerExport(t, build, 500, func(save map[string]any) { save["rubies"] = 700 - prices[row.Hours] })
				out, err := CompareOfferWithPool(t.Context(), before, after, row.Hours, prices[row.Hours], &pool)
				if err != nil || out.Nogardnit == nil || len(out.Nogardnit.Scenarios) != 3 {
					t.Fatal(err, out.Nogardnit)
				}
				scenarios := out.Nogardnit.Scenarios
				if row.Rubies != prices[row.Hours] || row.NoBonusZones != scenarios[0].Zones || row.ObservedPoolZones != scenarios[1].Zones ||
					row.AllFreeZones != scenarios[2].Zones || !row.DifferentFromNoBonus || row.DifferentFromAllFree != (scenarios[1].Zones != scenarios[2].Zones) {
					t.Fatal(row, scenarios)
				}
			}
			if !bytes.Equal(before, original) {
				t.Fatal("modified export")
			}
		})
	}
}

func TestPartialClickersOnlyWhenZoneCountsDiffer(t *testing.T) {
	save := clickerExport(t, SteamBuild, 0, nil)
	prices := map[int]int{8: 100}
	for _, free := range []int{0, 1, 2, 3, 4} {
		p := PreviewNogardnit(t.Context(), save, ClickerPool{free, 4}, prices)
		row := p.Offers[0]
		candidate := row.DistinctPartial
		if candidate == nil || candidate.Free < 1 || candidate.Free >= 4 ||
			candidate.Zones <= row.NoBonusZones || candidate.Zones >= row.AllFreeZones {
			t.Fatalf("no distinguishing assignment: %+v", row)
		}
		if row.DifferentFromAllFree && row.DifferentFromNoBonus && candidate.Free != free {
			t.Fatal("unnecessary reassignment", free, candidate)
		}
		check := PreviewNogardnit(t.Context(), save, ClickerPool{candidate.Free, 4}, prices)
		if check.Offers[0].ObservedPoolZones != candidate.Zones {
			t.Fatal(candidate)
		}
	}
}

func TestNogardnitPreviewPoolLimits(t *testing.T) {
	prices := map[int]int{8: 100}
	for _, tc := range []struct {
		name   string
		free   int
		capped bool
	}{
		{"assigned", 0, false},
		{"all free", 4, false},
		{"same gain despite different damage", 2, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := clickerExport(t, SteamBuild, 0, func(save map[string]any) {
				if tc.capped {
					save["heroCollection"].(map[string]any)["heroes"].(map[string]any)["41"].(map[string]any)["level"] = 10000000
				}
			})
			got := PreviewNogardnit(t.Context(), before, ClickerPool{Free: tc.free, Owned: 4}, prices)
			if got == nil || len(got.Offers) != 1 {
				t.Fatal(got)
			}
			row := got.Offers[0]
			if row.DifferentFromNoBonus != (tc.free > 0 && !tc.capped) || row.DifferentFromAllFree != (tc.free < 4 && !tc.capped) ||
				row.DifferentFromNoBonus != (row.NoBonusZones != row.ObservedPoolZones) || row.DifferentFromAllFree != (row.AllFreeZones != row.ObservedPoolZones) {
				t.Fatal(row)
			}
		})
	}
}

func TestNogardnitPreviewIncompleteEvidence(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(map[string]any)
		pool ClickerPool
	}{
		{"wrong ownership", nil, ClickerPool{2, 3}},
		{"no equipment data", func(save map[string]any) { delete(save, "items") }, ClickerPool{2, 4}},
		{"no roster", func(save map[string]any) { delete(save, "heroCollection") }, ClickerPool{2, 4}},
		{"unknown build", func(save map[string]any) { save["readPatchNumber"] = "unknown" }, ClickerPool{2, 4}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := clickerExport(t, SteamBuild, 0, tc.edit)
			got := PreviewNogardnit(t.Context(), before, tc.pool, map[int]int{8: 100})
			if got == nil || got.Unavailable == "" || len(got.Offers) != 0 {
				t.Fatal(got)
			}
		})
	}
}
