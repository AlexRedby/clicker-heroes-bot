package timelapse

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestCompareOfferOutcomeTimelapse(t *testing.T) {
	before := qaExport(t, false, nil)
	for _, tc := range []struct {
		name                    string
		zone, highest           int
		zoneDelta, highestDelta int64
	}{
		{name: "zero gain", zone: 100, highest: 100},
		{name: "small gain", zone: 103, highest: 102, zoneDelta: 3, highestDelta: 2},
		{name: "gain beyond forecast capacity", zone: 60000, highest: 59999, zoneDelta: 59900, highestDelta: 59899},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const shownPrice = 137
			after := qaExport(t, false, func(s map[string]any) {
				s["rubies"] = 700 - shownPrice
				s["currentZoneHeight"] = tc.zone
				s["highestFinishedZonePersist"] = tc.highest
			})
			got, err := CompareOfferOutcome(t.Context(), before, after, 8, shownPrice)
			if err != nil || got.Kind != "timelapse" || got.Hours != 8 || got.RubyDebit != shownPrice ||
				got.ZoneDelta != tc.zoneDelta || got.HighestZoneDelta != tc.highestDelta ||
				got.HeroSoulsDelta != "" || len(got.Limitations) == 0 {
				t.Fatalf("unexpected observation: %+v, %v", got, err)
			}
		})
	}
}

func TestCompareOfferOutcomeQuickAscensionExactSavedDelta(t *testing.T) {
	before := qaExport(t, false, func(s map[string]any) {
		s["heroSouls"] = "900000000000000000000000000000000000000000000000000000.000000000000000000009"
	})
	after := qaExport(t, true, func(s map[string]any) {
		s["heroSouls"] = "900000000000000000000000000000000000000000000000000007.000000000000000000019"
	})
	got, err := CompareOfferOutcome(t.Context(), before, after, 0, 500)
	if err != nil || got.Kind != "quick-ascension" || got.Hours != 0 || got.RubyDebit != 500 ||
		got.ZoneDelta != 0 || got.HighestZoneDelta != 0 || got.HeroSoulsDelta != "7.00000000000000000001" ||
		len(got.Limitations) == 0 {
		t.Fatalf("unexpected observation: %+v, %v", got, err)
	}
}

func TestCompareOfferOutcomeSteam(t *testing.T) {
	before := qaExport(t, false, func(s map[string]any) {
		s["readPatchNumber"] = SteamBuild
		s["heroSouls"] = "1e1000"
	})
	t.Run("Timelapse with gild change", func(t *testing.T) {
		after := qaExport(t, false, func(s map[string]any) {
			s["readPatchNumber"] = SteamBuild
			s["rubies"] = 600
			s["heroCollection"].(map[string]any)["heroes"].(map[string]any)["1"].(map[string]any)["epicLevel"] = 1
		})
		got, err := CompareOfferOutcome(t.Context(), before, after, 8, 100)
		if err != nil || got.Kind != "timelapse" || got.ZoneDelta != 0 ||
			!strings.Contains(strings.Join(got.Limitations, " "), "gilds changed") {
			t.Fatalf("unexpected Steam Timelapse observation: %+v, %v", got, err)
		}
	})
	t.Run("Quick Ascension with large saved credit", func(t *testing.T) {
		after := qaExport(t, true, func(s map[string]any) {
			s["readPatchNumber"] = SteamBuild
			s["heroSouls"] = "4.5e1000"
		})
		got, err := CompareOfferOutcome(t.Context(), before, after, 0, 500)
		if err != nil || got.Build != SteamBuild || got.Kind != "quick-ascension" || got.HeroSoulsDelta != "3.5e+1000" {
			t.Fatalf("unexpected Steam Quick Ascension observation: %+v, %v", got, err)
		}
	})
}

func TestCompareOfferOutcomeRejectsIncompatiblePairs(t *testing.T) {
	before := qaExport(t, false, nil)
	tests := []struct {
		name string
		edit func(map[string]any)
		want string
	}{
		{"profile", func(s map[string]any) { s["uniqueId"] = "unrelated" }, "profile or build"},
		{"build", func(s map[string]any) { s["readPatchNumber"] = SteamBuild }, "profile or build"},
		{"clickers", func(s map[string]any) { s["autoclickers"] = 3 }, "Auto Clicker ownership"},
		{"ancients", func(s map[string]any) {
			s["ancients"].(map[string]any)["ancients"].(map[string]any)["19"] = map[string]any{"level": 2}
		}, "Ancient/Outsider levels"},
		{"outsiders", func(s map[string]any) {
			s["outsiders"].(map[string]any)["outsiders"].(map[string]any)["1"] = map[string]any{"level": 1}
		}, "Ancient/Outsider levels"},
		{"ruby debit", func(s map[string]any) { s["rubies"] = 601 }, "ruby debit"},
		{"ruby credit", func(s map[string]any) { s["rubies"] = 801 }, "ruby debit"},
		{"ascensions", func(s map[string]any) { s["numWorldResets"] = 4 }, "reset count"},
		{"transcensions", func(s map[string]any) { s["numberOfTranscensions"] = 2 }, "Transcension context"},
		{"transcension start", func(s map[string]any) { s["transcensionTimestamp"] = 11 }, "Transcension context"},
		{"zone regression", func(s map[string]any) { s["currentZoneHeight"] = 99 }, "zone progression"},
		{"highest zone regression", func(s map[string]any) { s["highestFinishedZonePersist"] = 99 }, "zone progression"},
		{"hero regression", func(s map[string]any) {
			s["heroCollection"].(map[string]any)["heroes"].(map[string]any)["1"].(map[string]any)["level"] = 1
		}, "hero progression"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			after := qaExport(t, false, func(s map[string]any) {
				s["rubies"] = 600
				tc.edit(s)
			})
			got, err := CompareOfferOutcome(t.Context(), before, after, 8, 100)
			if err == nil || !strings.Contains(err.Error(), tc.want) || got.Kind != "" {
				t.Fatalf("incompatible pair yielded %+v, %v; want %q", got, err, tc.want)
			}
		})
	}
}

func TestCompareOfferOutcomeRejectsIncompatibleQuickAscension(t *testing.T) {
	before := qaExport(t, false, nil)
	for name, edit := range map[string]func(map[string]any){
		"missing reset count":             func(s map[string]any) { s["numWorldResets"] = 3 },
		"too many reset counts":           func(s map[string]any) { s["numWorldResets"] = 5 },
		"changed zone":                    func(s map[string]any) { s["currentZoneHeight"] = 101 },
		"changed highest zone":            func(s map[string]any) { s["highestFinishedZonePersist"] = 101 },
		"missing soul credit":             func(s map[string]any) { s["heroSouls"] = "1000.25" },
		"soul debit":                      func(s map[string]any) { s["heroSouls"] = "1000.24999999999999999999" },
		"permanent upgrade with only Cid": func(s map[string]any) { s["paidForRubyMultiplier"] = true },
		"changed skill":                   func(s map[string]any) { s["upgrades"] = map[string]bool{"7": true} },
		"changed hero": func(s map[string]any) {
			s["heroCollection"].(map[string]any)["heroes"].(map[string]any)["1"].(map[string]any)["level"] = 1001
		},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := CompareOfferOutcome(t.Context(), before, qaExport(t, true, edit), 0, 500)
			if err == nil || got.Kind != "" {
				t.Fatalf("incompatible Quick Ascension yielded %+v, %v", got, err)
			}
		})
	}
}

func TestCompareOfferOutcomeRejectsInvalidInput(t *testing.T) {
	before, after := qaExport(t, false, nil), qaExport(t, true, nil)
	for _, offer := range []struct{ hours, price int }{{-8, 100}, {12, 100}, {0, 0}, {0, 100}, {8, -100}} {
		if got, err := CompareOfferOutcome(t.Context(), before, after, offer.hours, offer.price); err == nil || got.Kind != "" {
			t.Fatalf("invalid offer %+v yielded %+v, %v", offer, got, err)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := CompareOfferOutcome(ctx, before, after, 0, 500); !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled comparison: %v", err)
	}
	if _, err := CompareOfferOutcome(t.Context(), before, nil, 0, 500); err == nil || !strings.Contains(err.Error(), "after export") {
		t.Fatalf("missing export: %v", err)
	}
}

func TestQuickAscensionKeepsTheSameRun(t *testing.T) {
	pair := func(paid bool, id, start, cycle int, partial bool) []byte {
		return completeQAExport(t, paid, func(s map[string]any) {
			s["readPatchNumber"] = SteamBuild
			s["numWorldResets"], s["numAscensionsThisTranscension"] = 103, 1
			if paid {
				s["numWorldResets"], s["numAscensionsThisTranscension"] = 104, 2
			}
			active := map[string]any{"id": id, "transcensionId": cycle, "startTime": start}
			if partial {
				delete(active, "startTime")
			}
			s["stats"] = map[string]any{"currentAscension": active, "currentTranscension": map[string]any{"id": 1}}
		})
	}
	before := pair(false, 1, 2000, 1, false)
	for _, tc := range []struct {
		name                  string
		after                 []byte
		incompatible, blocked bool
	}{
		{"same ordinary run", pair(true, 1, 2000, 1, false), false, false},
		{"different ID", pair(true, 2, 2000, 1, false), true, false},
		{"different start", pair(true, 1, 3000, 1, false), true, false},
		{"different cycle", pair(true, 1, 2000, 2, false), true, false},
		{"future ID", pair(true, 3, 2000, 1, false), true, false},
		{"unknown start", pair(true, 1, 2000, 1, true), false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := CompareOfferOutcome(t.Context(), before, tc.after, 0, QuickAscensionRubyCost)
			if tc.incompatible {
				if err == nil || got.Kind != "" {
					t.Fatal("accepted a different ordinary run")
				}
				return
			}
			if err != nil || got.HeroSoulsDelta != "7" || (got.QuickPlanBlocker != "") != tc.blocked {
				t.Fatal(got, err)
			}
		})
	}
}

func TestQuickOfferPlanningEvidence(t *testing.T) {
	pair := func(paid bool, slot int, counters string, credit string) []byte {
		return completeQAExport(t, paid, func(s map[string]any) {
			switch counters {
			case "no Timelapse":
				delete(s, "timelapses")
			case "no Ascension":
				delete(s, "numAscensionsThisTranscension")
			}
			if paid {
				s["heroSouls"] = credit
			}
			if slot == 0 {
				delete(s, "items")
			} else {
				item := map[string]any{"uid": 7, "level": 16, "rarity": 4, "imageId": 5, "upgradeCount": 1,
					"bonusType1": 25, "bonusType2": 0, "bonusType3": 0, "bonusType4": 0,
					"bonus1Level": 6, "bonus2Level": 0, "bonus3Level": 0, "bonus4Level": 0}
				s["items"] = map[string]any{"equipmentSlots": 4, "items": map[string]any{"7": item}, "slots": map[int]int{slot: 7}}
			}
		})
	}
	for _, tc := range []struct {
		name                      string
		slot                      int
		counters, wallet, blocker string
	}{
		{"same legacy relic without a reward forecast", 1, "", "1007.25", ""},
		{"missing inventory", 0, "", "1007.25", "relics"},
		{"missing Timelapse counters", 1, "no Timelapse", "1007.25", "Timelapse counter"},
		{"missing Ascension counters", 1, "no Ascension", "1007.25", "Ascension counter"},
		{"fractional credit", 1, "", "1007.26", "whole"},
		{"small credit", 1, "", "1001.25", "seven"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			before := pair(false, tc.slot, tc.counters, "")
			after := pair(true, tc.slot, tc.counters, tc.wallet)
			got, err := CompareOfferOutcome(t.Context(), before, after, 0, QuickAscensionRubyCost)
			if err != nil || got.HeroSoulsDelta == "" || (got.QuickPlanBlocker == "") != (tc.blocker == "") ||
				!strings.Contains(got.QuickPlanBlocker, tc.blocker) {
				t.Fatal(err, got)
			}
		})
	}
	if _, err := CompareOfferOutcome(t.Context(), pair(false, 1, "", ""), pair(true, 5, "", "1007.25"), 0, QuickAscensionRubyCost); err == nil || !strings.Contains(err.Error(), "equipment") {
		t.Fatal("accepted an unequipped legacy relic", err)
	}
}

func TestCompareOfferOutcomeWithZeroCapitalAndRunCounters(t *testing.T) {
	credit := func(paid bool, mutate func(map[string]any)) []byte {
		return qaExport(t, paid, func(s map[string]any) {
			s["stats"] = map[string]any{"currentAscension": map[string]any{"heroSoulsStart": "0"}}
			s["transcendent"], s["numAscensionsThisTranscension"], s["timelapses"] = true, 0, 3
			if paid {
				s["numAscensionsThisTranscension"] = 1
			}
			if mutate != nil {
				mutate(s)
			}
		})
	}
	before := credit(false, nil)
	got, err := CompareOfferOutcome(t.Context(), before, credit(true, nil), 0, 500)
	if err != nil || got.HeroSoulsDelta != "7" || got.TimelapsesCounterDelta == nil || *got.TimelapsesCounterDelta != 0 {
		t.Fatalf("zero-capital observation failed: %+v, %v", got, err)
	}
	after := credit(false, func(s map[string]any) { s["rubies"], s["timelapses"] = 600, 11 })
	if got, err := CompareOfferOutcome(t.Context(), before, after, 8, 100); err != nil || got.TimelapsesCounterDelta == nil || *got.TimelapsesCounterDelta != 8 {
		t.Fatalf("observed Timelapse counter difference lost: %+v, %v", got, err)
	}
	for name, edit := range map[string]func(map[string]any){
		"inconsistent count": func(s map[string]any) { s["numAscensionsThisTranscension"] = 0 },
		"missing count":      func(s map[string]any) { delete(s, "numAscensionsThisTranscension") },
		"invalid count":      func(s map[string]any) { s["numAscensionsThisTranscension"] = -1 },
		"transcendent":       func(s map[string]any) { s["transcendent"] = false },
		"missing status":     func(s map[string]any) { delete(s, "transcendent") },
		"changed Timelapses": func(s map[string]any) { s["timelapses"] = 4 },
		"missing Timelapses": func(s map[string]any) { delete(s, "timelapses") },
	} {
		t.Run(name, func(t *testing.T) {
			if got, err := CompareOfferOutcome(t.Context(), before, credit(true, edit), 0, 500); err == nil || got.Kind != "" {
				t.Fatalf("accepted inconsistent pair: %+v, %v", got, err)
			}
		})
	}
}
