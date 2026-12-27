package timelapse

import (
	"bytes"
	"testing"
)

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
