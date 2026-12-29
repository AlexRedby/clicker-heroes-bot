package timelapse

import (
	"bytes"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
)

func hybridExport(t *testing.T, edit func(map[string]any)) []byte {
	t.Helper()
	return strategySave(t, "1e400", func(s map[string]any) {
		s["rubies"], s["version"], s["numAscensionsThisTranscension"] = 700, 7, 7
		s["ancientSouls"], s["transcendent"] = 0, true
		run := s["stats"].(map[string]any)["currentAscension"].(map[string]any)
		run["id"], run["transcensionId"] = 7, 1
		s["stats"].(map[string]any)["currentTranscension"] = map[string]any{"id": 1}
		o := s["outsiders"].(map[string]any)["outsiders"].(map[string]any)
		for _, id := range []string{"1", "2", "3", "5", "6", "7", "8", "9", "10"} {
			o[id] = map[string]any{"level": 0, "spentAncientSouls": 0}
		}
		h := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
		h["41"].(map[string]any)["level"] = 4500
		h["42"].(map[string]any)["level"] = 0
		s["upgrades"] = map[string]bool{"196": true, "197": true, "198": true}
		s["items"] = map[string]any{"equipmentSlots": 4, "items": map[string]any{}, "slots": map[string]any{}}
		a := s["ancients"].(map[string]any)["ancients"].(map[string]any)
		a["5"].(map[string]any)["level"] = 100
		a["28"].(map[string]any)["level"] = "1e8"
		a["21"] = map[string]any{"level": 1000, "spentHeroSouls": "1"}
		if edit != nil {
			edit(s)
		}
	})
}

func hybridStep(t *testing.T, save []byte, reserve string) (Strategy, *HybridPreparation) {
	t.Helper()
	copySave := bytes.Clone(save)
	s, err := PlanStrategy(t.Context(), save, ancientcalc.BuildOptions{Reserve: reserve}, StrategyEvidence{})
	if err != nil || !s.PreviewOnly || !bytes.Equal(copySave, save) {
		t.Fatal(err, s.Blocked)
	}
	p := s.PreparationForOffer(8, 100, 700, nil)
	if p == nil {
		t.Fatal("expected an immediate Timelapse", s.Forecast.Rows)
	}
	return s, p
}

func TestHybridPreparationDependsOnActualOffer(t *testing.T) {
	s, step := hybridStep(t, hybridExport(t, strongHybridHeroes), "50%")
	if step.Next == "continue_play" {
		t.Fatal(step, s.Blocked)
	}
	for _, tc := range []struct {
		name                 string
		hours, price, wallet int
		limit                error
	}{
		{"wrong duration", 24, 100, 700, nil},
		{"missing price", 8, 0, 700, nil},
		{"price changed", 8, 101, 700, nil},
		{"both rich but different", 8, 100, 701, nil},
		{"ledger blocked", 8, 100, 700, errors.New("pending ruby debit")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := s.PreparationForOffer(tc.hours, tc.price, tc.wallet, tc.limit)
			if p.Next != "continue_play" || p.Reason == "" || p.RefreshAfter || p.Cost != "" {
				t.Fatal(p)
			}
		})
	}
	s.State.Rubies = 99
	if p := s.PreparationForOffer(8, 100, 99, nil); p.Next != "continue_play" || !strings.Contains(p.Reason, "insufficient") {
		t.Fatal(p)
	}
	s.State.Rubies = 700
	s.Gilds.SaveHash = "other"
	if p := s.PreparationForOffer(8, 100, 700, nil); p.Next != "continue_play" || p.Cost != "" {
		t.Fatal("stale roster", p)
	}
	s.Forecast.Rows[0].Hours = 0
	if p := s.PreparationForOffer(8, 100, 700, nil); p != nil {
		t.Fatal(p)
	}
}

func TestSteamHeroRequirementsUseCurrentRunWithoutSpending(t *testing.T) {
	for _, tc := range []struct {
		name      string
		configure func(map[string]any)
		locked    bool
		minLevel  int64
		upgrades  []int
	}{
		{"locked", func(s map[string]any) {
			h := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)["41"].(map[string]any)
			h["level"], h["locked"] = 0, true
			s["upgrades"] = map[string]bool{}
		}, true, 0, []int{196, 197}},
		{"missing upgrade", func(s map[string]any) {
			s["upgrades"] = map[string]bool{"196": true}
		}, false, 4000, []int{197, 198}},
		{"level met and summon missing", func(s map[string]any) {
			strongHybridHeroes(s)
			delete(s["ancients"].(map[string]any)["ancients"].(map[string]any), "5")
		}, false, 0, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			save := hybridExport(t, func(s map[string]any) {
				s["readPatchNumber"], s["highestFinishedZone"] = SteamBuild, 40
				tc.configure(s)
			})
			s, step := hybridStep(t, save, "50%")
			h := s.HeroRequirements
			if s.State.Zone != 40 || s.Forecast.Rows[0].StartZone != 41 || h == nil || !h.ReferenceOnly || h.TargetID != 41 ||
				len(h.Levels) != 1 || h.Levels[0].ID != 41 || h.Levels[0].Locked != tc.locked || h.Levels[0].Required != max(tc.minLevel, int64(s.Forecast.Rows[0].Level)) ||
				!slices.Equal(h.Upgrades, tc.upgrades) {
				t.Fatal(s.GildError, s.Forecast.Rows[0], h)
			}
			if step.Next != "continue_play" || step.RefreshAfter || step.Cost != "" || step.Reserve != "" || step.SummonCount != 0 ||
				s.Gilds != nil || s.GildEconomics != nil || s.summon.Eligible || s.summonErr != nil {
				t.Fatal("Steam hero checks quoted a transaction", step)
			}
		})
	}
}

func TestSteamStageRequirementsFollowUpgradeOwners(t *testing.T) {
	save := hybridExport(t, func(s map[string]any) {
		s["readPatchNumber"] = SteamBuild
		heroes := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
		heroes["47"].(map[string]any)["level"] = 57999
		heroes["48"].(map[string]any)["level"] = 1000
	})
	s, _ := hybridStep(t, save, "0")
	s.HeroRequirements = nil
	check := func(data []byte, start int) error {
		return s.checkHero(t.Context(), ancientcalc.DecodeSave(t.Context(), data), ancientcalc.BuildOptions{}, Input{}, Row{Hero: "Ceus2", Level: 1000, StartZone: start, Hours: 8}, preparationRelics{})
	}
	if check(append(bytes.Clone(save), ' '), 40) == nil || check(save, 41) == nil || s.HeroRequirements != nil {
		t.Fatal("accepted a different export or start zone")
	}
	if err := check(save, 40); err != nil {
		t.Fatal(err)
	}
	h := s.HeroRequirements
	if h == nil || h.TargetID != 48 || len(h.Levels) != 3 || h.Levels[0].ID != 46 || h.Levels[0].Required != 150000 ||
		h.Levels[1].ID != 47 || h.Levels[1].Required != 180000 || h.Levels[1].Current != 57999 ||
		h.Levels[2].ID != 48 || !slices.Equal(h.Upgrades, []int{221, 216, 222}) {
		t.Fatal(h)
	}
}

func TestSteamHeroRequirementsNeedImmediateOfferAndValidCatalog(t *testing.T) {
	for _, tc := range []struct {
		name, build, capital string
		invalid              bool
	}{
		{"ordinary progression", SteamBuild, "1e50", false},
		{"unknown build", "other", "1e400", false},
		{"incomplete roster", SteamBuild, "1e400", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			save := strategySave(t, tc.capital, func(s map[string]any) {
				s["readPatchNumber"] = tc.build
				if tc.invalid {
					delete(s, "heroCollection")
				}
			})
			s, err := PlanStrategy(t.Context(), save, ancientcalc.BuildOptions{}, StrategyEvidence{})
			if err != nil || s.HeroRequirements != nil || s.Gilds != nil || (s.Forecast.Rows[0].Hours > 0 && s.GildError == "") {
				t.Fatal(err, s.GildError, s.HeroRequirements)
			}
		})
	}
}

func TestHybridPrerequisiteLevelsBeforeUpgrades(t *testing.T) {
	s, step := hybridStep(t, hybridExport(t, func(s map[string]any) {
		s["heroCollection"].(map[string]any)["heroes"].(map[string]any)["41"].(map[string]any)["level"] = 0
		s["upgrades"] = map[string]bool{}
	}), "50%")
	if step.Next != "level_heroes" || !step.RefreshAfter || len(step.Levels) != 1 || step.Levels[0].ID != 41 ||
		step.Levels[0].Required != s.Gilds.RequiredLevel || step.Cost != "" || step.Reserve != "500000.5" {
		t.Fatal(step, s.Gilds.RequiredLevel)
	}
	g := s.Gilds
	g.UpgradeNeeds = append(g.UpgradeNeeds, ancientcalc.HeroSetupHero{ID: 40, RequiredLevel: 2000})
	if p := s.PreparationForOffer(8, 100, 700, nil); len(p.Levels) != 2 || p.Levels[0].ID != 40 || p.Levels[1].ID != 41 {
		t.Fatal("missing prerequisite or duplicated target", p)
	}
	_, next := hybridStep(t, hybridExport(t, func(s map[string]any) { s["upgrades"] = map[string]bool{} }), step.Reserve)
	if next.Next != "buy_upgrades" || len(next.Levels) != 0 || !slices.Equal(next.Upgrades, []int{196, 197, 198}) || next.Cost != "" {
		t.Fatal(next)
	}
}

func TestHybridSummonQuoteHonorsReserve(t *testing.T) {
	missing := func(s map[string]any) {
		strongHybridHeroes(s)
		delete(s["ancients"].(map[string]any)["ancients"].(map[string]any), "5")
	}
	save := hybridExport(t, missing)
	_, p := hybridStep(t, save, "50%")
	if p.Next != "summon_all" || len(p.Missing) != 1 || p.Missing[0].Name != "Siyalatas" ||
		p.SummonCount != 16 || !p.RefreshAfter || p.Cost != "183150" || p.Reserve != "500000.5" {
		t.Fatal(p)
	}
	for _, tc := range []struct{ reserve, want string }{
		{"816851", "summon_all"}, {"816851.0001", "continue_play"}, {"100%", "continue_play"},
	} {
		_, got := hybridStep(t, save, tc.reserve)
		if got.Next != tc.want || (got.Next == "continue_play" && (got.Cost != "" || got.RefreshAfter)) {
			t.Fatal(tc, got)
		}
	}
	_, unknown := hybridStep(t, hybridExport(t, func(s map[string]any) { missing(s); delete(s, "version") }), "0")
	if unknown.Next != "continue_play" || unknown.Reason == "" || len(unknown.Missing) != 1 || unknown.Cost != "" {
		t.Fatal(unknown)
	}
}

func TestHybridQuoteReplansAfterSummon(t *testing.T) {
	missing := func(s map[string]any) {
		strongHybridHeroes(s)
		delete(s["ancients"].(map[string]any)["ancients"].(map[string]any), "5")
	}
	before := hybridExport(t, missing)
	original, quote := hybridStep(t, before, "50%")
	if quote.Next != "summon_all" || original.HybridError == "" || len(original.Hybrid.Plan.Rows) != 0 || original.State.Ancients["5"] != "" || quote.SavedLevelZones == nil {
		t.Fatal("hypothetical roster leaked into the save", quote)
	}
	after := hybridExport(t, func(s map[string]any) {
		missing(s)
		a := s["ancients"].(map[string]any)["ancients"].(map[string]any)
		for _, m := range original.summon.Missing {
			a[strconv.Itoa(m.ID)] = map[string]any{"level": m.Level, "spentHeroSouls": "0"}
		}
		s["heroSouls"] = "816851"
	})
	prior, err := ancientcalc.ReadTranscensionState(t.Context(), before)
	if err != nil {
		t.Fatal(err)
	}
	current, err := ancientcalc.ReadTranscensionState(t.Context(), after)
	if err != nil {
		t.Fatal(err)
	}
	if err := ancientcalc.VerifySummonAllReceipt(t.Context(), prior, current, original.summon); err != nil {
		t.Fatal(err)
	}
	refreshed, next := hybridStep(t, after, quote.Reserve)
	if next.Next == "summon_all" || next.Next == "continue_play" || refreshed.HybridError != "" || next.Reserve != quote.Reserve ||
		refreshed.Hybrid.SaveHash == original.Hybrid.SaveHash || refreshed.Gilds.Souls != "816851" ||
		refreshed.GildEconomics.WithoutTransfer.Zones != *quote.SavedLevelZones {
		t.Fatal("fresh roster or wallet differs from the quote", next, refreshed.GildError)
	}
}

func TestHybridIncompleteRosterAndProtectedGildBudget(t *testing.T) {
	_, locked := hybridStep(t, hybridExport(t, func(s map[string]any) {
		h := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)["41"].(map[string]any)
		h["locked"], h["level"] = true, 0
		s["upgrades"] = map[string]bool{}
	}), "0")
	if locked.Next != "unlock_heroes" || len(locked.Levels) != 1 || !locked.Levels[0].Locked || locked.Cost != "" {
		t.Fatal(locked)
	}
	_, incomplete := hybridStep(t, hybridExport(t, func(s map[string]any) {
		s["heroCollection"].(map[string]any)["heroes"].(map[string]any)["42"].(map[string]any)["level"] = 2000
	}), "0")
	if incomplete.Next != "continue_play" || len(incomplete.DamageHeroes) == 0 || len(incomplete.Upgrades) > 0 || incomplete.RefreshAfter {
		t.Fatal("empty upgrade request", incomplete)
	}
	s, protected := hybridStep(t, hybridExport(t, strongHybridHeroes), "999901")
	if s.GildEconomics.BenefitKnown || !s.GildEconomics.BaselineKnown || protected.Next == "move_gilds" || protected.SavedLevelZones == nil ||
		*protected.SavedLevelZones != s.GildEconomics.WithoutTransfer.Zones || s.Hybrid.Plan.Reserve != "999901" {
		t.Fatal("transfer cost invalidated the affordable baseline", protected, s.GildEconomics.Reasons)
	}
	_, weak := hybridStep(t, hybridExport(t, func(s map[string]any) {
		delete(s["ancients"].(map[string]any)["ancients"].(map[string]any), "5")
	}), "50%")
	if weak.Next != "continue_play" || weak.Cost != "" || weak.SavedLevelZones == nil || *weak.SavedLevelZones > 20000 {
		t.Fatal("unprofitable summon", weak)
	}
}

func strongHybridHeroes(s map[string]any) {
	h := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
	h["41"].(map[string]any)["level"] = 43000
	s["upgrades"] = map[string]bool{"196": true, "197": true, "198": true, "199": true}
	s["outsiders"].(map[string]any)["outsiders"].(map[string]any)["6"] = map[string]any{"level": 1000, "spentAncientSouls": 500500}
	s["ancientSoulsTotal"] = 500500
}

func TestHybridPreparationUsesSavedDamageAndActualPrice(t *testing.T) {
	s, p := hybridStep(t, hybridExport(t, nil), "50%")
	if !s.GildEconomics.WorthMoving || p.Next != "continue_play" || p.Cost != "" || p.SavedLevelZones == nil ||
		*p.SavedLevelZones >= 20000 || !strings.Contains(p.Reason, "zones") {
		t.Fatal(p, s.GildEconomics.AdditionalZones)
	}
	s.benefitPolicy = Policy{MinZones: 1, MinZonesPerRuby: 1000}
	if next := s.PreparationForOffer(8, 100, 700, nil); next.Next != "continue_play" || next.Reason != "poor zones per ruby" {
		t.Fatal(next)
	}
	s.benefitPolicy = Policy{MinZones: 1}
	if next := s.PreparationForOffer(8, 100, 700, nil); next.Next != "move_gilds" || next.Cost != "160" {
		t.Fatal(next)
	}
}

func TestHybridTransferReplacesProjectedWalletAfterRefresh(t *testing.T) {
	plan, move := hybridStep(t, hybridExport(t, strongHybridHeroes), "50%")
	if move.Next != "move_gilds" || move.Cost != "160" || move.Reserve != "500000.5" || !move.RefreshAfter {
		t.Fatal(move, plan.Gilds.PreparationReasons, plan.GildEconomics.Reasons, plan.GildEconomics.AdditionalZones)
	}
	after := hybridExport(t, func(s map[string]any) {
		strongHybridHeroes(s)
		h := s["heroCollection"].(map[string]any)["heroes"].(map[string]any)
		h["42"].(map[string]any)["epicLevel"] = 0
		h["41"].(map[string]any)["epicLevel"] = 2
		s["heroSouls"] = strconv.Itoa(1000001 - 160)
	})
	fresh, batch := hybridStep(t, after, move.Reserve)
	if batch.Next != "upgrade_ancients" || batch.Cost != fresh.Hybrid.Plan.Spent || fresh.Hybrid.Plan.Souls != "999841" ||
		batch.Reserve != move.Reserve || fresh.Hybrid.Plan.Reserve != move.Reserve || !batch.RefreshAfter ||
		plan.Hybrid.SaveHash == fresh.Hybrid.SaveHash || fresh.Hybrid.Plan.Validate() != nil {
		t.Fatal(batch, fresh.Hybrid.Plan.Souls, fresh.Hybrid.Plan.Reserve)
	}
	_, done := hybridStep(t, after, "100%")
	if done.Next != "verify_idle_setup" || done.Cost != "" || done.RefreshAfter {
		t.Fatal(done)
	}
}
