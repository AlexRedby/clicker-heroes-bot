package timelapse

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
)

func strategySave(t *testing.T, capital string, change func(map[string]any)) []byte {
	t.Helper()
	heroes := map[string]any{}
	for id := 1; id <= 54; id++ {
		level, gilds := 0, 0
		switch id {
		case 41:
			level = 1000
		case 42:
			level, gilds = 2000, 2
		}
		heroes[strconv.Itoa(id)] = map[string]any{"id": id, "uid": id, "level": level, "locked": false, "epicLevel": gilds}
	}
	owned := map[string]any{}
	for _, id := range []string{"4", "5", "8", "9", "10", "15", "19", "28", "29", "32"} {
		owned[id] = map[string]any{"level": "1", "spentHeroSouls": "1"}
	}
	save := map[string]any{
		"uniqueId": "synthetic-strategy-profile", "readPatchNumber": "1.0e12-6144",
		"currentZoneHeight": 40, "highestFinishedZonePersist": 30000, "numWorldResets": 7,
		"numberOfTranscensions": 1, "transcensionTimestamp": 1, "transcendent": false,
		"heroSouls": "1000001", "heroSoulsSacrificed": "0", "ancientSoulsTotal": "0",
		"totalHeroSoulsFromAscensions": capital, "rubies": 99, "autoclickers": 4,
		"stats":          map[string]any{"currentAscension": map[string]any{"heroSoulsStart": capital}},
		"ancients":       map[string]any{"ancients": owned},
		"outsiders":      map[string]any{"outsiders": map[string]any{"1": map[string]any{"level": "0"}, "2": map[string]any{"level": 0}}},
		"heroCollection": map[string]any{"heroes": heroes}, "upgrades": map[string]bool{"196": true},
	}
	if change != nil {
		change(save)
	}
	raw, err := json.Marshal(save)
	if err != nil {
		t.Fatal(err)
	}
	return []byte(base64.StdEncoding.EncodeToString(raw))
}

func requireStrategyBlocks(t *testing.T, p Strategy, fragments ...string) {
	t.Helper()
	for _, text := range fragments {
		if !strings.Contains(strings.Join(p.Blocked, "\n"), text) {
			t.Errorf("missing %q in %v", text, p.Blocked)
		}
	}
}

func TestStrategyUsesExportAndFirstPaidStep(t *testing.T) {
	save := strategySave(t, "1e400", nil)
	p, err := PlanStrategy(nil, save, ancientcalc.BuildOptions{Reserve: "100%"}, StrategyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	if !p.PreviewOnly || p.Hybrid.Mode != ancientcalc.HybridBuild || len(p.Hybrid.Plan.Rows) != 0 || len(p.BelowReference) == 0 || p.Gilds == nil || p.Hybrid.SaveHash != p.Gilds.SaveHash {
		t.Fatal(p.Hybrid, p.GildError, p.BelowReference)
	}
	first := p.Forecast.Rows[0]
	g := p.Gilds
	if first.Hero != "Tsuchi" || first.Hours != 8 || g.Target.ID != 41 || g.Target.Level != 1000 || g.RequiredLevel != int64(first.Level) || !slices.Equal(g.MissingUpgrades, []int{197}) || g.MoveGilds != 2 || g.Cost != "160" || g.Eligible {
		t.Fatal(first, g.Target, g.RequiredLevel, g.MissingUpgrades, g.Reasons)
	}
	if p.Estimate == nil || p.Estimate.AssumedGilds != 2028 || p.Estimate.Zones != first.Zone-40 || p.Estimate.ZonesPerRuby != float64(first.Zone-40)/100 || p.Estimate.SecondsSaved != 0 || p.ObservedFreeClickers != 0 {
		t.Fatal(p.Estimate)
	}
	requireStrategyBlocks(t, p, "reference heuristic", "shared-frame", "measured Active", "insufficient saved rubies", "soul debit is unknown", "protected reserve", "below the forecast", "Dogcog", "upgrades", "required preparation level")
	raw, err := json.Marshal(p)
	if err != nil || bytes.Contains(raw, []byte("synthetic-strategy-profile")) || bytes.Contains(raw, []byte("secondsSaved")) {
		t.Fatal("unexpected preview disclosure or estimate", err)
	}
}

func TestStrategyPartialEvidenceAndOrdinaryProgression(t *testing.T) {
	save := strategySave(t, "1e400", func(s map[string]any) {
		delete(s, "heroCollection")
		s["totalHeroSoulsFromAscensions"] = "unknown"
		delete(s["ancients"].(map[string]any)["ancients"].(map[string]any), "5")
		s["autoclickers"] = 0
	})
	p, err := PlanStrategy(nil, save, ancientcalc.BuildOptions{}, StrategyEvidence{})
	if err != nil || p.HybridError == "" || p.Gilds != nil || p.GildError == "" || p.Estimate == nil {
		t.Fatal(err, p.HybridError, p.GildError, p.Estimate)
	}
	requireStrategyBlocks(t, p, "missing Hybrid Ancient: Siyalatas", "totalHeroSoulsFromAscensions unavailable", "no Auto Clicker", "missing heroes")
	save = strategySave(t, "1e50", nil)
	p, err = PlanStrategy(nil, save, ancientcalc.BuildOptions{}, StrategyEvidence{})
	if err != nil || p.Forecast.Rows[0].Hours != 0 || p.Gilds != nil || p.Estimate != nil {
		t.Fatal(err, p.Estimate)
	}
	requireStrategyBlocks(t, p, "ordinary progression", "remain unapplied")
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := PlanStrategy(ctx, save, ancientcalc.BuildOptions{}, StrategyEvidence{}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if _, err := PlanStrategy(nil, save, ancientcalc.BuildOptions{Mode: ancientcalc.ActiveBuild}, StrategyEvidence{}); err == nil {
		t.Fatal("accepted Active allocation")
	}
}

func TestStrategyClickerEvidenceAndBenefit(t *testing.T) {
	save := strategySave(t, "1e400", nil)
	options := ancientcalc.BuildOptions{Reserve: "100%"}
	base, err := PlanStrategy(nil, save, options, StrategyEvidence{})
	if err != nil {
		t.Fatal(err)
	}
	s := base.State
	now := time.Unix(100, 0)
	e := StrategyEvidence{SaveHash: base.Hybrid.SaveHash, Now: now,
		Policy: Policy{ActiveZonesPerHour: 3600, MinZonesPerRuby: 500, MinSavedTime: 24 * time.Hour},
		Preparation: Preparation{ProfileID: s.ProfileID, AscensionID: s.AscensionID, Build: s.Build, Zone: int(s.Zone), Rubies: s.Rubies,
			Scene: "game", Generation: 1, ExportedAt: now.Add(-time.Second), ObservedAt: now, FreeClickers: 1, ClickerReservationActive: true}}
	p, err := PlanStrategy(nil, save, options, e)
	if err != nil || p.ObservedFreeClickers != 1 || p.Estimate == nil || math.Abs(p.Estimate.SecondsSaved-float64(p.Estimate.Zones)) > 1e-8 || p.Estimate.SecondsPerRuby != p.Estimate.SecondsSaved/100 {
		t.Fatal(err, p.Estimate, p.Blocked)
	}
	requireStrategyBlocks(t, p, "poor zones", "insufficient active time", "native Nogardnit")
	// Steam can display an earlier farming zone while its offer still
	// starts at the same first unfinished zone.
	finished := s.Zone - 1
	steam := Strategy{State: s, Hybrid: p.Hybrid}
	steam.State.Build, steam.State.RunHighestFinished, steam.State.Zone = SteamBuild, &finished, s.Zone-1
	matching := e
	matching.Preparation.Build, matching.Policy.ProtectedBuild = SteamBuild, SteamBuild
	steam.checkClickers(matching)
	if steam.ObservedFreeClickers != 1 {
		t.Fatal("HUD rollback lost matching saved clicker evidence", steam.Blocked)
	}
	for name, mutate := range map[string]func(*StrategyEvidence){
		"stale":          func(e *StrategyEvidence) { e.Now = e.Now.Add(6 * time.Second) },
		"different save": func(e *StrategyEvidence) { e.SaveHash = "other" },
		"older frame":    func(e *StrategyEvidence) { e.Preparation.ObservedAt = e.Now.Add(-2 * time.Second) },
		"ambiguous":      func(e *StrategyEvidence) { e.Preparation.ClickerPlacementUncertain = true },
		"unreserved":     func(e *StrategyEvidence) { e.Preparation.ClickerReservationActive = false },
		"impossible":     func(e *StrategyEvidence) { e.Preparation.FreeClickers = 5 },
	} {
		bad := e
		mutate(&bad)
		report := Strategy{State: s, Hybrid: p.Hybrid}
		report.checkClickers(bad)
		if report.ObservedFreeClickers != 0 || len(report.Blocked) == 0 {
			t.Error(name)
		}
	}
	for _, speed := range []float64{math.NaN(), math.Inf(1), -1, 1e-12, math.MaxFloat64} {
		var report Strategy
		report.estimate(p.Forecast.Rows[0], Policy{ActiveZonesPerHour: speed})
		if report.Estimate.SecondsSaved != 0 || report.Estimate.ActiveZonesPerHour != 0 {
			t.Error(speed)
		}
	}
}

func TestStrategyCatalog(t *testing.T) {
	for key := range tables.Costs {
		if _, err := preparationTarget(Row{Hero: displayHero(key), Level: 1}, ""); err != nil {
			t.Fatal(key, err)
		}
	}
	for key, ids := range map[string][2]int{"Astrea": {35, 0}, "Xavira3": {46, 218}, "Cadu2": {47, 226}, "Ceus3": {48, 223}, "KingMidas": {16, 179}, "Dorothy5": {54, 261}} {
		got, err := preparationTarget(Row{Hero: key, Level: 1}, "")
		if err != nil || got.HeroID != ids[0] || got.StageUpgrade != ids[1] {
			t.Fatal(key, got, err)
		}
	}
	if _, err := preparationTarget(Row{Hero: "Ceus5", Level: 1}, ""); err == nil {
		t.Fatal("unknown stage accepted")
	}
}

func TestStrategyHybridReferenceLargeLevels(t *testing.T) {
	levels := map[string]string{
		"4": "1e500", "5": "1e500", "8": "1e500", "9": "1e500", "10": "1e500",
		"11": "3743", "15": "1e500", "16": "1e1000", "19": "1e500", "28": "1e500",
		"29": "1e400", "32": "1e400",
	}
	s := ancientcalc.TimelapseState{Ancients: levels, TotalHeroSoulsFromAscensions: "1e1005"}
	p := Strategy{State: s}
	p.checkHybrid(0, nil)
	if len(p.Blocked) != 0 || len(p.BelowReference) != 0 {
		t.Fatal(p.Blocked, p.BelowReference)
	}
	levels["32"] = "9e399"
	p = Strategy{State: s}
	p.checkHybrid(0, nil)
	if len(p.BelowReference) != 1 || p.BelowReference[0].Name != "Nogardnit" {
		t.Fatal(p.BelowReference)
	}
	p = Strategy{State: s}
	p.checkHybrid(1, nil)
	if len(p.BelowReference) != 11 {
		t.Fatal("missing Chorgorloth adjustment", p.BelowReference)
	}
}
