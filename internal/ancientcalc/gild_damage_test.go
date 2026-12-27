package ancientcalc

import (
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"
	"testing"
)

func savedDamagePlan(t *testing.T, f gildFixture, target int) GildPlan {
	t.Helper()
	save := f.save(t, false)
	p, err := CalculateTimelapseGilds(t.Context(), save, "0", TimelapseGildForecast{
		SaveHash: fmt.Sprintf("%x", sha256.Sum256(save)), HeroID: target, Level: 1000,
	})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func TestSavedPermanentDamageBoost(t *testing.T) {
	f := newGildFixture()
	f.Upgrades = map[string]bool{"17": true}
	setGildHero(f, 1, 5, 0, false)
	setGildHero(f, 2, 10, 7, false)
	setGildHero(f, 3, 1, 0, false)
	for _, enabled := range []bool{false, true} {
		f.DoubleDPS = enabled
		p, err := ReadOfferRoster(t.Context(), f.save(t, false))
		if err != nil {
			t.Fatal(err)
		}
		factor := 1.
		if enabled {
			factor = 2
		}
		for _, roster := range []GildPlan{p, savedDamagePlan(t, f, 3)} {
			if len(roster.HeroLogDPS) != 2 {
				t.Fatal("expected only the passive heroes")
			}
			for id, base := range map[int]float64{2: 100, 3: 22} {
				if got := math.Pow(10, roster.HeroLogDPS[id]); math.Abs(got-base*factor) > 1e-8 {
					t.Fatalf("hero=%d double=%t got %g want %g", id, enabled, got, base*factor)
				}
			}
		}
	}
}

func TestGildDamageCatalog(t *testing.T) {
	var defs []setupHero
	if err := json.Unmarshal(gildHeroData, &defs); err != nil {
		t.Fatal(err)
	}
	var individual, global int
	for i, def := range defs {
		if def.ID != i+1 {
			t.Fatalf("hero catalog order at %d: %d", i, def.ID)
		}
		if def.ID > 1 {
			if base := def.logPassiveDPS(1); !(base > 0) || math.IsInf(base, 0) {
				t.Fatalf("invalid base damage for %s", def.Name)
			}
		}
		for _, up := range def.Upgrades {
			if up.DPSFactor != 0 && up.DPSPower != 0 || up.DPSFactor != 0 && up.DPSFactor <= 1 || up.DPSPower < 0 {
				t.Fatalf("invalid multiplier for upgrade %d", up.ID)
			}
			switch id := up.beneficiary(def.ID); {
			case id == 0:
				if up.DPSTarget != 0 {
					t.Fatalf("missing damage for upgrade %d", up.ID)
				}
			case id == -1:
				global++
			case id > 1 && id <= len(defs):
				individual++
			default:
				t.Fatalf("invalid target for upgrade %d", up.ID)
			}
		}
	}
	// The pinned upgrade list classifies 190 personal and 20 party bonuses.
	if len(defs) != 54 || individual != 190 || global != 20 {
		t.Fatal(len(defs), individual, global)
	}
	for id, expected := range map[int]float64{
		2: 5, 6: 976, 7: 3725, 16: 3017545772, 27: 1.31e32, 28: 9.655e44, 40: 2.471e199,
	} {
		if math.Abs(defs[id-1].logPassiveDPS(1)-math.Log10(expected)) > .00022 {
			t.Fatalf("base DPS mismatch for hero %d", id)
		}
	}
	for id, expected := range map[int]float64{41: 425 + math.Log10(1.821), 46: 11681 + math.Log10(3.954), 48: 26444 + math.Log10(2.147), 50: 98692 + math.Log10(1.165), 54: 199738 + math.Log10(3.434)} {
		if math.Abs(defs[id-1].logPassiveDPS(1)-expected) > .00022 {
			t.Fatalf("base DPS mismatch for hero %d", id)
		}
	}
	for _, tc := range []struct {
		id     int
		level  int64
		factor float64
	}{
		{2, 175, 1}, {2, 200, 4}, {26, 525, 4}, {27, 500, 4}, {27, 525, 5}, {45, 725, 5}, {45, 750, 4},
		{45, 1000, 10}, {2, 8000, 10}, {2, 9000, 4}, {46, 525, 4.5}, {50, 1000, 4.5}, {51, 200, 1000}, {54, 8000, 1000},
	} {
		def := defs[tc.id-1]
		mult := def.logPassiveDPS(tc.level) - def.logPassiveDPS(tc.level-1) - math.Log10(float64(tc.level)/float64(tc.level-1))
		if math.Abs(mult-math.Log10(tc.factor)) > 1e-9 {
			t.Errorf("%s level %d: got x%g, want x%g", def.Name, tc.level, math.Pow(10, mult), tc.factor)
		}
	}
}

func TestGildDamageUsesPurchasedBonusesAndRealBeneficiaries(t *testing.T) {
	f := newGildFixture()
	f.Upgrades = map[string]bool{}
	for _, id := range []int{1, 2, 6, 16, 40, 46, 47, 48, 49, 50, 54} {
		setGildHero(f, id, 4000000, 0, false)
	}
	base := savedDamagePlan(t, f, 46)
	if _, ok := base.HeroLogDPS[1]; ok || len(base.HeroLogDPS) != 10 {
		t.Fatal("Cid must be excluded, including when hired before passive heroes")
	}
	for _, tc := range []struct {
		upgrade, target int
		logGain         float64
	}{
		{17, 2, math.Log10(2)}, {25, -1, math.Log10(1.2)}, {178, 6, math.Log10(5000001)}, {179, 16, math.Log10(100000001)},
		{216, 46, 623}, {221, 48, 998}, {225, 47, 2098}, {229, 49, 1998}, {235, 50, 2798},
		{241, -1, math.Log10(1.11)}, {261, 54, 5798}, {7, 0, 0}, {102, 0, 0}, {106, 0, 0},
	} {
		f.Upgrades = map[string]bool{strconv.Itoa(tc.upgrade): true}
		p := savedDamagePlan(t, f, 46)
		for id, raw := range base.HeroLogDPS {
			want := 0.0
			if tc.target == -1 || id == tc.target {
				want = tc.logGain
			}
			if got := p.HeroLogDPS[id] - raw; math.Abs(got-want) > 1e-8 {
				t.Errorf("upgrade %d on hero %d: delta %g, want %g", tc.upgrade, id, got, want)
			}
		}
	}
}

func TestGildDamageStageBeforeAndAfterUnlock(t *testing.T) {
	f := newGildFixture()
	f.Upgrades = map[string]bool{}
	setGildHero(f, 47, 58000, 0, false)
	setGildHero(f, 48, 1000, 0, false)
	before := savedDamagePlan(t, f, 48)
	if !slices.Equal(before.IncompleteHeroes, []int{47}) {
		t.Fatal(before.IncompleteHeroes)
	}
	f.Upgrades["221"] = true
	after := savedDamagePlan(t, f, 48)
	if len(after.IncompleteHeroes) > 0 || !after.PreparationReady || after.Eligible ||
		math.Abs(after.HeroLogDPS[48]-before.HeroLogDPS[48]-998) > 1e-9 || after.HeroLogDPS[47] != before.HeroLogDPS[47] {
		t.Fatal("Cadu's upgrade should benefit only Ceus and never authorize input")
	}
	setGildHero(f, 47, 57999, 0, false)
	early := savedDamagePlan(t, f, 48)
	if !slices.Equal(early.IncompleteHeroes, []int{47}) || early.HeroLogDPS[48] != before.HeroLogDPS[48] {
		t.Fatal("unreachable upgrade credited")
	}
	setGildHero(f, 47, 58000, 0, false)
	setGildHero(f, 48, 0, 0, true)
	if _, ok := savedDamagePlan(t, f, 47).HeroLogDPS[48]; ok {
		t.Fatal("a bonus on a locked hero created damage")
	}
}

func TestGildDamageCompleteRosterDoesNotChangeActivePolicy(t *testing.T) {
	f := readySetupFixture(t, 54)
	setGildHero(f, 43, 8000, 2, false)
	p := savedDamagePlan(t, f, 54)
	if len(p.IncompleteHeroes) != 0 || len(p.HeroLogDPS) != 53 || !p.PreparationReady || !p.PreviewOnly {
		t.Fatal(p.IncompleteHeroes, len(p.HeroLogDPS), p.Reasons)
	}
	active := gildPlan(t, f, "0")
	if active.Eligible || active.Target.ID != 54 || active.HeroLogDPS != nil {
		t.Fatal("offline coverage changed the live gild target policy")
	}
}

func TestTimelapseGildStageRequiresActualOwnerProgress(t *testing.T) {
	f := newGildFixture()
	setGildHero(f, 47, 57999, 0, false)
	setGildHero(f, 48, 1000, 0, false)
	f.Upgrades = map[string]bool{"221": true}
	compare := func(stage int) GildPlan {
		save := f.save(t, false)
		p, err := CalculateTimelapseGilds(t.Context(), save, "0", TimelapseGildForecast{
			SaveHash: fmt.Sprintf("%x", sha256.Sum256(save)), HeroID: 48, Level: 1000, StageUpgrade: stage,
			ComparisonKnown: true, WithoutTransferZones: 10, WithTransferZones: 20,
		})
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	p := compare(221)
	if p.PreparationReady || p.Eligible || len(p.UpgradeNeeds) != 1 || p.UpgradeNeeds[0].ID != 47 || p.UpgradeNeeds[0].RequiredLevel != 58000 {
		t.Fatal(p.Reasons, p.UpgradeNeeds)
	}
	setGildHero(f, 47, 58000, 0, false)
	if p := compare(221); !p.PreparationReady || !p.Eligible || !p.PreviewOnly {
		t.Fatal(p.Reasons)
	}
	setGildHero(f, 47, 180000, 0, false)
	f.Upgrades["222"] = true
	if p := compare(222); p.PreparationReady || p.Eligible || !slices.Equal(p.MissingUpgrades, []int{216}) {
		t.Fatal("missing Xavira prerequisite", p.MissingUpgrades, p.Reasons)
	}
}
