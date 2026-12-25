package timelapse

import (
	"context"
	"math"
	"math/big"
	"strconv"
	"strings"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
)

func TestGildTransferDebitedBeforeHybridAndKeepsOriginalPercentageReserve(t *testing.T) {
	save := strategySave(t, "1e400", nil)
	p, err := PlanStrategy(nil, save, ancientcalc.BuildOptions{Reserve: "50%"}, StrategyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	e := p.GildEconomics
	if e == nil || e.WithTransfer == nil || !p.PreviewOnly || !e.Approximate || e.BenefitKnown || e.TargetActionable || e.WorthMoving {
		t.Fatal(e)
	}
	before := e.WithoutTransfer.Hybrid.Plan
	after := e.WithTransfer.Hybrid.Plan
	if before.Souls != "1000001" || before.Reserve != "500000.5" || after.Souls != "999841" || after.Reserve != before.Reserve {
		t.Fatal(before.Souls, before.Reserve, after.Souls, after.Reserve)
	}
	if p.Hybrid.Plan.Souls != before.Souls || p.Hybrid.SaveHash != p.Gilds.SaveHash {
		t.Fatal(p.Hybrid)
	}
	remaining, _ := new(big.Rat).SetString(after.Remaining)
	reserve, _ := new(big.Rat).SetString(before.Reserve)
	if remaining.Cmp(reserve) < 0 {
		t.Fatal(after)
	}
	if err := after.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestGildEconomicsKnownSameOfferAndNoOp(t *testing.T) {
	save := strategySave(t, "1e400", func(s map[string]any) {
		heroes := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
		heroes["41"].(map[string]any)["level"] = 100000
		heroes["41"].(map[string]any)["epicLevel"] = 2
		heroes["42"].(map[string]any)["epicLevel"] = 0
		upgrades := map[string]bool{}
		for id := 1; id <= 300; id++ {
			upgrades[strconv.Itoa(id)] = true
		}
		s["upgrades"] = upgrades
		s["items"] = map[string]any{"equipmentSlots": 4, "items": map[string]any{}, "slots": map[string]any{}}
		ancients := s["ancients"].(map[string]any)["ancients"].(map[string]any)
		ancients["5"].(map[string]any)["level"] = 100
	})
	p, err := PlanStrategy(context.Background(), save, ancientcalc.BuildOptions{Reserve: "100%"}, StrategyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	e := p.GildEconomics
	if e == nil || !e.TargetActionable || !e.BenefitKnown || e.WorthMoving || e.AdditionalZones != 0 || e.WithTransfer == nil {
		t.Fatal(e)
	}
	if e.WithoutTransfer.Zones != e.WithTransfer.Zones || e.WithTransfer.Zones > e.Hours*4500 || e.WithTransfer.EndZone != int(p.State.Zone)+e.WithTransfer.Zones {
		t.Fatal(e)
	}
}

func TestSavedGildZonesUsesWholeSavedDistribution(t *testing.T) {
	build := ancientcalc.BuildPlan{Plan: ancientcalc.Plan{Remaining: "1e12", Owned: []ancientcalc.Level{
		{ID: 5, Level: "1000"}, {ID: 28, Level: "1000"}, {ID: 32, Level: "1000"},
	}}}
	row := Row{Hours: 8, StartZone: 40}
	for _, tc := range []struct {
		name        string
		sourceID    int
		sourceLevel int64
		wantGain    bool
	}{
		{"weaker source", 40, 1000, true},
		{"stronger source", 42, 2000, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := ancientcalc.GildPlan{Target: ancientcalc.GildHero{ID: 41}, TotalGilds: 1000000, Heroes: []ancientcalc.GildHero{
				{ID: 41, Level: 1000}, {ID: tc.sourceID, Level: tc.sourceLevel, Gilds: 1000000},
			}}
			before, err := savedGildZones(Input{AutoClickers: 4}, row, g, build, nil, false)
			if err != nil {
				t.Fatal(err)
			}
			after, err := savedGildZones(Input{AutoClickers: 4}, row, g, build, nil, true)
			if err != nil {
				t.Fatal(err)
			}
			if (after > before) != tc.wantGain {
				t.Fatal(before, after)
			}
		})
	}
}

func TestGildEconomicsBroadRosterRemainsConditional(t *testing.T) {
	save := strategySave(t, "1e400", func(s map[string]any) {
		heroes := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
		heroes["1"].(map[string]any)["level"] = 1
		heroes["46"].(map[string]any)["level"] = 1000
		s["items"] = map[string]any{"equipmentSlots": 4, "slots": map[string]int{"1": 1}, "items": map[string]any{
			"1": map[string]any{"uid": 1, "level": 1, "rarity": 1, "imageId": 1, "upgradeCount": 0,
				"bonusType1": 1, "bonus1Level": 10, "bonusType2": 0, "bonus2Level": 0,
				"bonusType3": 0, "bonus3Level": 0, "bonusType4": 0, "bonus4Level": 0},
		}}
	})
	p, err := PlanStrategy(nil, save, ancientcalc.BuildOptions{Reserve: "50%"}, StrategyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	e := p.GildEconomics
	if e == nil || e.ConditionalEstimate == nil || e.BenefitKnown || e.WorthMoving || len(e.Reasons) == 0 || p.Hybrid.Plan.Souls != e.WithoutTransfer.Hybrid.Plan.Souls {
		t.Fatal(e)
	}
}

func TestGildEconomicsUsesEquippedRelicLevels(t *testing.T) {
	plan := func(argaiv string, equipped bool, extraType int) Strategy {
		t.Helper()
		save := strategySave(t, "1e400", func(s map[string]any) {
			heroes := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
			heroes["41"].(map[string]any)["level"] = 50000
			heroes["41"].(map[string]any)["epicLevel"] = 2
			heroes["42"].(map[string]any)["epicLevel"] = 0
			upgrades := map[string]bool{}
			for id := 1; id <= 300; id++ {
				upgrades[strconv.Itoa(id)] = true
			}
			s["upgrades"] = upgrades
			ancients := s["ancients"].(map[string]any)["ancients"].(map[string]any)
			ancients["5"].(map[string]any)["level"] = 100
			ancients["11"] = map[string]any{"level": 3742, "spentHeroSouls": "1"}
			slots := map[string]int{"5": 1}
			if equipped {
				slots = map[string]int{"1": 1}
			}
			s["items"] = map[string]any{"equipmentSlots": 4, "slots": slots, "items": map[string]any{
				"1": map[string]any{"uid": 1, "level": 1, "rarity": 1, "imageId": 1, "upgradeCount": 0,
					"bonusType1": 7, "bonus1Level": argaiv, "bonusType2": 19, "bonus2Level": "1.25",
					"bonusType3": extraType, "bonus3Level": strconv.Itoa(min(extraType, 1)), "bonusType4": 0, "bonus4Level": 0},
			}}
		})
		p, err := PlanStrategy(nil, save, ancientcalc.BuildOptions{Reserve: "100%"}, StrategyEvidence{})
		if err != nil || p.GildEconomics == nil || p.GildEconomics.WithTransfer == nil {
			t.Fatal("comparison unavailable", err)
		}
		return p
	}
	junk := plan("1.25e200", false, 23)
	low := plan("0.5", true, 0)
	boosted := plan("1.25e200", true, 0)
	unknown := plan("1.25e200", true, 23)

	for _, p := range []Strategy{junk, low, boosted} {
		if !p.GildEconomics.BenefitKnown || p.GildEconomics.WorthMoving {
			t.Fatal("expected a complete no-transfer comparison", p.GildEconomics.Reasons)
		}
	}
	for i, zones := range []int{boosted.GildEconomics.WithoutTransfer.Zones, boosted.GildEconomics.WithTransfer.Zones} {
		if zones <= low.GildEconomics.WithoutTransfer.Zones || zones <= junk.GildEconomics.WithoutTransfer.Zones {
			t.Fatalf("scenario %d did not add the equipped Argaiv effect: %d (low %d, junk %d)", i, zones, low.GildEconomics.WithoutTransfer.Zones, junk.GildEconomics.WithoutTransfer.Zones)
		}
	}
	if strings.Contains(strings.Join(boosted.Blocked, "\n"), "saved Dogcog level") || boosted.State.Ancients["11"] != "3742" {
		t.Fatal("Dogcog equipment threshold did not preserve the saved base level", boosted.Blocked)
	}
	requireStrategyBlocks(t, junk, "saved Dogcog level")
	if e := unknown.GildEconomics; e.BenefitKnown || e.WorthMoving || e.ConditionalEstimate == nil ||
		!strings.Contains(strings.Join(e.Reasons, "\n"), "equipped relic effects are outside") {
		t.Fatal("unknown equipped effect did not keep the estimate conditional", e)
	}
}

func TestGildDPSHeroKeysAndUnsupportedLevel(t *testing.T) {
	for id := 28; id <= 45; id++ {
		key, ok := gildDPSHeroKey(id)
		if !ok || !validFloat(heroDPS(key, 1000, "old", 1)) {
			t.Fatal(id, key)
		}
	}
	for _, id := range []int{0, 1, 27, 46, 54, 55} {
		if _, ok := gildDPSHeroKey(id); ok {
			t.Fatal(id)
		}
	}
	build := ancientcalc.BuildPlan{Plan: ancientcalc.Plan{Remaining: "1", Owned: []ancientcalc.Level{{ID: 5, Level: "100"}, {ID: 28, Level: "1"}, {ID: 32, Level: "1"}}}}
	_, err := savedGildZones(Input{}, Row{Hours: 8}, ancientcalc.GildPlan{Heroes: []ancientcalc.GildHero{{ID: 41, Level: 2147000001}}}, build, nil, false)
	if err == nil {
		t.Fatal("accepted unsupported hero level")
	}
}

func TestGildEconomicsNoGainKeepsNoTransferHybrid(t *testing.T) {
	save := strategySave(t, "1e400", func(s map[string]any) {
		heroes := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
		heroes["41"].(map[string]any)["level"] = 10000000
		upgrades := map[string]bool{}
		for id := 1; id <= 300; id++ {
			upgrades[strconv.Itoa(id)] = true
		}
		s["upgrades"] = upgrades
		s["items"] = map[string]any{"equipmentSlots": 4, "items": map[string]any{}, "slots": map[string]any{}}
	})
	p, err := PlanStrategy(nil, save, ancientcalc.BuildOptions{Reserve: "50%"}, StrategyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	e := p.GildEconomics
	if e == nil || !e.BenefitKnown || e.WorthMoving || e.AdditionalZones != 0 || p.Hybrid.Plan.Souls != e.WithoutTransfer.Hybrid.Plan.Souls || p.Hybrid.Plan.Souls == e.WithTransfer.Hybrid.Plan.Souls {
		t.Fatal(e)
	}
}

func TestGildEconomicsAccountsForUpgradesOnOtherHeroes(t *testing.T) {
	save := strategySave(t, "1e400", func(s map[string]any) {
		heroes := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
		heroes["41"].(map[string]any)["level"] = 5000
		s["items"] = map[string]any{"equipmentSlots": 4, "items": map[string]any{}, "slots": map[string]any{}}
		s["upgrades"] = map[string]bool{"196": true, "197": true}
	})
	p, err := PlanStrategy(nil, save, ancientcalc.BuildOptions{Reserve: "50%"}, StrategyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	if p.Gilds == nil || len(p.Gilds.IncompleteHeroes) == 0 || p.GildEconomics == nil || p.GildEconomics.BenefitKnown || p.GildEconomics.WorthMoving {
		t.Fatal("incomplete source hero upgrades were ignored")
	}
}

func TestLogGildMultiplier(t *testing.T) {
	// At level 25 the base and Argaiv each add 50% per gild.
	for _, tc := range []struct {
		level float64
		gilds int64
		want  float64
	}{
		{25, 0, 1}, {0, 2, 2}, {25, 3, 4}, {100, 2, 6},
	} {
		if got := math.Pow(10, logGildMultiplier(math.Log10(tc.level), tc.gilds)); math.Abs(got-tc.want) > 1e-10 {
			t.Fatalf("level %g and %d gilds: got %g, want %g", tc.level, tc.gilds, got, tc.want)
		}
	}
}
