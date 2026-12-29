package ancientcalc

import (
	"bytes"
	"compress/flate"
	"compress/zlib"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"strconv"
	"strings"
	"testing"
)

func TestTimelapseGildPreparationUsesForecastAndKeepsGuards(t *testing.T) {
	for _, name := range []string{"earlier forecast hero", "needs levels", "missing upgrade", "not hired", "no gain", "no move", "insufficient reserve", "unmodeled forecast target", "stale forecast", "invalid forecast", "canceled"} {
		t.Run(name, func(t *testing.T) {
			f := newGildFixture()
			setGildHero(f, 41, 1000, 0, false)
			setGildHero(f, 42, 1000, 0, false)
			f.Upgrades["196"] = true
			forecast := TimelapseGildForecast{HeroID: 41, Level: 1000, WithoutTransferZones: 100, WithTransferZones: 200}
			reserve, reason, wantError := "0", "", false
			switch name {
			case "needs levels":
				forecast.Level = 1001
				reason = "required preparation level"
			case "missing upgrade":
				f.Upgrades["196"] = false
				reason = "upgrades are not purchased"
			case "not hired":
				setGildHero(f, 41, 0, 0, true)
				reason = "not purchased"
			case "no gain":
				forecast.WithTransferZones = forecast.WithoutTransferZones
				reason = "no zone gain"
			case "no move":
				setGildHero(f, 41, 1000, 2, false)
				setGildHero(f, 43, 0, 0, true)
				reason = "already on the target"
			case "insufficient reserve":
				reserve = "1"
				reason = "protected reserve"
			case "unmodeled forecast target":
				forecast.HeroID = 27
				setGildHero(f, 27, 1000, 0, false)
				reason = "outside the supported"
			case "stale forecast", "invalid forecast", "canceled":
				wantError = true
			}
			save := f.save(t, false)
			forecast.SaveHash = fmt.Sprintf("%x", sha256.Sum256(save))
			if name == "stale forecast" {
				f.WorldResets = 4
				save = f.save(t, false)
			}
			if name == "invalid forecast" {
				forecast.WithoutTransferZones = -1
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			if name == "canceled" {
				cancel()
			}
			p, err := CalculateTimelapseGilds(ctx, save, reserve, forecast)
			if wantError {
				if err == nil || p.Eligible || !p.PreviewOnly {
					t.Fatalf("invalid forecast accepted: %+v %v", p, err)
				}
				if name == "canceled" && !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation error: %v", err)
				}
				return
			}
			if err != nil || !p.PreviewOnly || p.Target.ID != forecast.HeroID || p.SaveHash != forecast.SaveHash {
				t.Fatalf("forecast preview: %+v %v", p, err)
			}
			if reason == "" {
				if !p.Eligible || p.Cost != "160" || p.Remaining != "0" {
					t.Fatalf("exact-fit forecast target: %+v", p)
				}
				active, err := CalculateGilds(context.Background(), save, reserve)
				if err != nil || active.Target.ID != 42 {
					t.Fatalf("ordinary latest-hero policy changed: %+v %v", active, err)
				}
			} else if p.Eligible || !strings.Contains(strings.Join(p.Reasons, ";"), reason) {
				t.Fatalf("missing block %q: %+v", reason, p)
			}
		})
	}
}

func TestTimelapseGildPreparationBoundsInputBeforeHashing(t *testing.T) {
	for _, save := range [][]byte{nil, make([]byte, MaxSaveInput+1)} {
		p, err := CalculateTimelapseGilds(context.Background(), save, "0", TimelapseGildForecast{})
		if err == nil || !strings.Contains(err.Error(), "4 MiB") || !p.PreviewOnly || p.Eligible {
			t.Fatalf("unbounded save accepted: %+v %v", p, err)
		}
	}
}

func TestDecodedSaveGildProjectionKeepsWalletAndIdentity(t *testing.T) {
	ctx := t.Context()
	f := newGildFixture()
	setGildHero(f, 41, 1000, 0, false)
	f.Upgrades["196"] = true
	data := receiptFixture(t, false, func(s map[string]any) {
		s["heroSouls"] = "10000000"
		s["transcensionTimestamp"] = f.Timestamp
		s["heroCollection"] = map[string]any{"heroes": f.Heroes}
		s["upgrades"] = f.Upgrades
	})
	data = append(data, '\n')
	wantHash := fmt.Sprintf("%x", sha256.Sum256(data))
	decoded := DecodeSave(ctx, data)
	clear(data)
	forecast := TimelapseGildForecast{SaveHash: wantHash, HeroID: 41, Level: 1000, WithoutTransferZones: 100, WithTransferZones: 200}
	if p, err := decoded.ReadTimelapseHeroes(ctx, forecast); err != nil || p.Target.ID != forecast.HeroID || p.RequiredLevel != forecast.Level {
		t.Fatalf("forecast hero: target %d, required level %d, error %v", p.Target.ID, p.RequiredLevel, err)
	}
	gilds, err := decoded.CalculateTimelapseGilds(ctx, "10%", forecast)
	if err != nil || gilds.SaveHash != wantHash || gilds.Remaining != "9999840" || gilds.Reserve != "1000000" {
		t.Fatalf("transfer wallet %q, reserve %q, identity %q, error %v", gilds.Remaining, gilds.Reserve, gilds.SaveHash, err)
	}
	options := BuildOptions{Reserve: "10%", SkillRate: 1}
	projected, err := decoded.CalculateBuildAfterGildTransfer(ctx, options, forecast)
	if err != nil || projected.SaveHash != wantHash || exactPlanAmount(t, projected.Plan.Souls).Cmp(exactPlanAmount(t, gilds.Remaining)) != 0 {
		t.Fatalf("projected wallet %q, identity %q, error %v", projected.Plan.Souls, projected.SaveHash, err)
	}
	actual, err := decoded.CalculateBuild(ctx, options)
	if err != nil || actual.SaveHash != wantHash || exactPlanAmount(t, actual.Plan.Souls).Cmp(exactPlanAmount(t, "10000000")) != 0 {
		t.Fatalf("saved wallet %q, identity %q, error %v", actual.Plan.Souls, actual.SaveHash, err)
	}
	if p, err := decoded.ReadOfferRoster(ctx); err != nil || p.Souls != "10000000" {
		t.Fatalf("offer wallet %q, error %v", p.Souls, err)
	}
	forecast.SaveHash = fmt.Sprintf("%x", sha256.Sum256(data))
	if p, err := decoded.CalculateTimelapseGilds(ctx, "10%", forecast); err == nil || !p.PreviewOnly || p.Eligible {
		t.Fatalf("forecast for different exported bytes accepted: %v", err)
	}
	if _, err := decoded.CalculateBuildAfterGildTransfer(ctx, options, forecast); err == nil {
		t.Fatal("build calculated with a forecast for different exported bytes")
	}
}

type gildFixture struct {
	Souls         any
	WorldResets   any
	Transcensions any
	Timestamp     any
	Heroes        map[string]any
	Upgrades      map[string]bool
	DoubleDPS     bool
}

func newGildFixture() gildFixture {
	heroes := make(map[string]any, 54)
	for id := 1; id <= 54; id++ {
		heroes[strconv.Itoa(id)] = map[string]any{
			"id": id, "uid": id, "level": 0, "epicLevel": 0, "locked": false,
		}
	}
	f := gildFixture{Souls: "160", WorldResets: 3, Transcensions: 1, Timestamp: 100, Heroes: heroes, Upgrades: map[string]bool{"200": true}}
	setGildHero(f, 43, 0, 2, true)
	return f
}

func (f gildFixture) save(t *testing.T, raw bool) []byte {
	t.Helper()
	payload, err := json.Marshal(map[string]any{
		"heroSouls": f.Souls, "numWorldResets": f.WorldResets,
		"numberOfTranscensions": f.Transcensions, "transcensionTimestamp": f.Timestamp,
		"heroCollection": map[string]any{"heroes": f.Heroes}, "upgrades": f.Upgrades,
		"paidForRubyMultiplier": f.DoubleDPS,
	})
	if err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	var writer io.WriteCloser
	if raw {
		writer, err = flate.NewWriter(&compressed, flate.DefaultCompression)
	} else {
		writer = zlib.NewWriter(&compressed)
	}
	if err != nil {
		t.Fatal(err)
	}
	if _, err := writer.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	header := "7a990d405d2c6fb93aa8fbb0ec1a3b23"
	if raw {
		header = "7e8bb5a89f2842ac4af01b3b7e228592"
	}
	return []byte(header + base64.StdEncoding.EncodeToString(compressed.Bytes()))
}

func setGildHero(f gildFixture, id, level, gilds int, locked bool) {
	f.Heroes[strconv.Itoa(id)] = map[string]any{
		"id": id, "uid": id, "level": level, "epicLevel": gilds, "locked": locked,
	}
}

func gildPlan(t *testing.T, f gildFixture, reserve string) GildPlan {
	t.Helper()
	plan, err := CalculateGilds(context.Background(), f.save(t, false), reserve)
	if err != nil {
		t.Fatal(err)
	}
	return plan
}

func hasGildReason(plan GildPlan, want string) bool {
	for _, reason := range plan.Reasons {
		if reason == want {
			return true
		}
	}
	return false
}

func TestCalculateGildsMovesLockedGildsAndAcceptsRawAndZlib(t *testing.T) {
	for _, raw := range []bool{false, true} {
		f := newGildFixture()
		setGildHero(f, 42, 1000, 0, false)
		plan, err := CalculateGilds(context.Background(), f.save(t, raw), "0")
		if err != nil {
			t.Fatal(err)
		}
		if !plan.Eligible || !plan.PreviewOnly || plan.Target.ID != 42 || plan.MoveGilds != 2 || plan.TotalGilds != 2 {
			t.Fatalf("raw=%v plan=%+v", raw, plan)
		}
		if plan.Cost != "160" || plan.Remaining != "0" || plan.Reserve != "0" || plan.Allowance != "160" {
			t.Fatalf("raw=%v amounts: %+v", raw, plan)
		}
	}
}

func TestCalculateGildsBudgetReserveAndHugeWallet(t *testing.T) {
	f := newGildFixture()
	setGildHero(f, 43, 0, 2, true)
	setGildHero(f, 42, 1000, 0, false)
	f.Souls = "159"
	short := gildPlan(t, f, "0")
	if short.Eligible || short.Remaining != "-1" || !hasGildReason(short, "transfer would exceed the wallet or protected reserve") {
		t.Fatalf("one-soul shortage: %+v", short)
	}
	f.Souls = "200"
	reserved := gildPlan(t, f, "100")
	if reserved.Eligible || reserved.Remaining != "40" || reserved.Reserve != "100" {
		t.Fatalf("reserve should block purchase: %+v", reserved)
	}
	f.Souls = "1e1000"
	huge := gildPlan(t, f, "0")
	if !huge.Eligible || huge.Cost != "160" || strings.ContainsAny(huge.Cost, "eE") {
		t.Fatalf("huge wallet formatting: %+v", huge)
	}
}

func TestCalculateGildsUpgradeThresholds(t *testing.T) {
	f := newGildFixture()
	setGildHero(f, 42, 4000, 0, false)
	f.Upgrades = map[string]bool{"200": true, "201": true}
	blocked := gildPlan(t, f, "0")
	if blocked.Eligible || len(blocked.MissingUpgrades) != 1 || blocked.MissingUpgrades[0] != 202 {
		t.Fatalf("missing threshold upgrade: %+v", blocked)
	}
	f.Upgrades["202"] = true
	allowed := gildPlan(t, f, "0")
	if !allowed.Eligible {
		t.Fatalf("threshold upgrades should allow plan: %+v", allowed)
	}
}

func TestCalculateGildsUsesCurrentDistributionAndBlocksUnsupportedMaxTarget(t *testing.T) {
	f := newGildFixture()
	setGildHero(f, 42, 1000, 0, false)
	if plan, err := CalculateGilds(context.Background(), f.save(t, false), "0"); err != nil || !plan.Eligible || plan.MoveGilds != 2 {
		t.Fatalf("fresh distribution: plan=%+v err=%v", plan, err)
	}
	setGildHero(f, 47, 2000, 0, false)
	plan := gildPlan(t, f, "0")
	if plan.Target.ID != 47 || plan.Eligible || !hasGildReason(plan, "latest hero is outside the supported Atlas-Xavira progression") {
		t.Fatalf("unsupported max target fell back: %+v", plan)
	}
}

func TestCalculateGildsAcceptsIntegerNumericForms(t *testing.T) {
	f := newGildFixture()
	setGildHero(f, 42, 1000, 0, false)
	f.WorldResets, f.Transcensions, f.Timestamp = "3.0", "1", "100.0"
	plan := gildPlan(t, f, "0")
	if !plan.Eligible {
		t.Fatalf("integer numeric forms rejected: %+v", plan)
	}
}

func TestCalculateGildsFreshDistributionAcrossResets(t *testing.T) {
	f := newGildFixture()
	setGildHero(f, 42, 1000, 0, false)
	for _, reset := range []string{"ascension", "transcension", "same target with new gilds", "earlier target"} {
		t.Run(reset, func(t *testing.T) {
			switch reset {
			case "ascension":
				f.WorldResets = 4
			case "transcension":
				f.Transcensions, f.Timestamp = 2, 101
			case "same target with new gilds":
				setGildHero(f, 42, 1000, 5, false)
			case "earlier target":
				setGildHero(f, 42, 0, 0, false)
				setGildHero(f, 41, 1000, 0, false)
				f.Upgrades["196"] = true
			}
			plan := gildPlan(t, f, "0")
			if !plan.Eligible || plan.MoveGilds != 2 {
				t.Fatalf("fresh distribution blocked after %s: %+v", reset, plan)
			}
		})
	}
}

func TestCalculateGildsRejectsMalformedRosterAndNumbers(t *testing.T) {
	cases := []struct {
		name   string
		mutate func(*gildFixture)
	}{
		{"unknown hero key", func(f *gildFixture) { f.Heroes["55"] = f.Heroes["1"] }},
		{"missing hero key", func(f *gildFixture) { delete(f.Heroes, "54") }},
		{"mismatched hero id", func(f *gildFixture) { f.Heroes["1"].(map[string]any)["id"] = 2 }},
		{"negative level", func(f *gildFixture) { f.Heroes["1"].(map[string]any)["level"] = -1 }},
		{"fractional world reset", func(f *gildFixture) { f.WorldResets = 3.5 }},
		{"missing required field", func(f *gildFixture) { f.Souls = nil }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newGildFixture()
			tc.mutate(&f)
			if _, err := CalculateGilds(context.Background(), f.save(t, false), "0"); err == nil {
				t.Fatal("malformed save accepted")
			}
		})
	}
}

func TestCalculateGildsHonorsCancellation(t *testing.T) {
	f := newGildFixture()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := CalculateGilds(ctx, f.save(t, false), "0")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("cancellation error = %v", err)
	}
}

func TestCalculateGildsZeroAndAlreadyOnTarget(t *testing.T) {
	f := newGildFixture()
	f.Heroes["43"].(map[string]any)["epicLevel"] = 0
	setGildHero(f, 42, 1000, 2, false)
	plan := gildPlan(t, f, "0")
	if plan.Eligible || plan.TotalGilds != 2 || plan.MoveGilds != 0 || !hasGildReason(plan, "all gilds are already on the target") {
		t.Fatalf("all gilds on target: %+v", plan)
	}
	f.Heroes["43"].(map[string]any)["epicLevel"] = 0
	f.Heroes["42"].(map[string]any)["epicLevel"] = 0
	plan = gildPlan(t, f, "0")
	if plan.Eligible || !hasGildReason(plan, "no gilds") {
		t.Fatalf("zero gilds: %+v", plan)
	}
}

func TestCalculateGildsTargetLevelAndReservePercentage(t *testing.T) {
	f := newGildFixture()
	setGildHero(f, 42, 999, 0, false)
	plan := gildPlan(t, f, "0")
	if plan.Eligible || !hasGildReason(plan, "latest hero has not reached level 1000") {
		t.Fatalf("level 999: %+v", plan)
	}
	f.Heroes["42"].(map[string]any)["level"] = 1000
	f.Souls = "200"
	plan = gildPlan(t, f, "20%")
	if !plan.Eligible || plan.Reserve != "40" || plan.Remaining != "40" {
		t.Fatalf("percentage exact fit: %+v", plan)
	}
	plan = gildPlan(t, f, "20.5%")
	if plan.Eligible || plan.Remaining != "40" || !hasGildReason(plan, "transfer would exceed the wallet or protected reserve") {
		t.Fatalf("percentage shortage: %+v", plan)
	}
}

func TestCalculateGildsRejectsInvalidGildFieldsAndReserve(t *testing.T) {
	cases := []struct {
		name    string
		mutate  func(*gildFixture)
		reserve string
	}{
		{"negative epic level", func(f *gildFixture) { f.Heroes["43"].(map[string]any)["epicLevel"] = -1 }, "0"},
		{"fractional epic level", func(f *gildFixture) { f.Heroes["43"].(map[string]any)["epicLevel"] = 1.5 }, "0"},
		{"missing locked", func(f *gildFixture) { delete(f.Heroes["43"].(map[string]any), "locked") }, "0"},
		{"invalid reserve", func(*gildFixture) {}, "-1"},
		{"reserve percentage over 100", func(*gildFixture) {}, "100.1%"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newGildFixture()
			tc.mutate(&f)
			if _, err := CalculateGilds(context.Background(), f.save(t, false), tc.reserve); err == nil {
				t.Fatal("invalid gild input accepted")
			}
		})
	}
}

func TestCalculateGildsRejectsDuplicateHeroKey(t *testing.T) {
	f := newGildFixture()
	payload, err := json.Marshal(map[string]any{
		"heroSouls": f.Souls, "numWorldResets": f.WorldResets,
		"numberOfTranscensions": f.Transcensions, "transcensionTimestamp": f.Timestamp,
		"heroCollection": map[string]any{"heroes": json.RawMessage(`{"1":{"id":1,"uid":1,"level":0,"epicLevel":0,"locked":false},"1":{"id":1,"uid":1,"level":0,"epicLevel":0,"locked":false}}`)},
		"upgrades":       f.Upgrades,
	})
	if err != nil {
		t.Fatal(err)
	}
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	exported := []byte("7a990d405d2c6fb93aa8fbb0ec1a3b23" + base64.StdEncoding.EncodeToString(compressed.Bytes()))
	if _, err := CalculateGilds(context.Background(), exported, "0"); err == nil || !strings.Contains(err.Error(), "duplicate") {
		t.Fatalf("duplicate hero key: %v", err)
	}
}

func TestCalculateGildsExactHugeWalletRemaining(t *testing.T) {
	f := newGildFixture()
	setGildHero(f, 42, 1000, 0, false)
	f.Souls = "1e1000"
	plan := gildPlan(t, f, "0")
	wallet, ok := new(big.Int).SetString("1"+strings.Repeat("0", 1000), 10)
	if !ok {
		t.Fatal("cannot build expected wallet")
	}
	want := new(big.Int).Sub(wallet, big.NewInt(160)).String()
	if !plan.Eligible || plan.Remaining != want {
		t.Fatalf("huge wallet remaining = %q, want %q", plan.Remaining, want)
	}
}

func TestTimelapseGildStageRequirements(t *testing.T) {
	f := newGildFixture()
	setGildHero(f, 46, 254999, 2, false)
	setGildHero(f, 43, 0, 0, true)
	f.Upgrades = map[string]bool{"216": true, "217": true}
	plan := func(hero int, level int64, upgrade int) (GildPlan, error) {
		save := f.save(t, false)
		return CalculateTimelapseGilds(nil, save, "0", TimelapseGildForecast{
			SaveHash: fmt.Sprintf("%x", sha256.Sum256(save)), HeroID: hero, Level: level, StageUpgrade: upgrade,
		})
	}
	p, err := plan(46, 254999, 218)
	if err != nil || p.RequiredLevel != 255000 || len(p.MissingUpgrades) != 1 || p.MissingUpgrades[0] != 218 || len(p.UpgradeNeeds) != 1 || !p.UpgradeNeeds[0].NeedsLevels {
		t.Fatal(err, p.RequiredLevel, p.MissingUpgrades, p.UpgradeNeeds)
	}
	setGildHero(f, 46, 255000, 2, false)
	f.Upgrades["218"] = true
	p, err = plan(46, 254999, 218)
	if err != nil || p.Eligible || len(p.PreparationBlockers()) != 0 || p.MoveGilds != 0 {
		t.Fatal(err, p.Reasons)
	}
	// Ceus 2 depends on Cadu's second upgrade (222), in turn gated by Xavira (216).
	delete(f.Upgrades, "216")
	setGildHero(f, 48, 180000, 0, false)
	f.Upgrades["225"] = true
	p, err = plan(48, 180000, 222)
	if err != nil || p.Eligible || fmt.Sprint(p.MissingUpgrades) != "[221 216 222]" || len(p.UpgradeNeeds) != 2 || p.UpgradeNeeds[1].ID != 47 || p.UpgradeNeeds[1].RequiredLevel != 180000 {
		t.Fatal(err, p.MissingUpgrades, p.UpgradeNeeds)
	}
	for _, id := range []int{132, 221, 241, 9999} {
		if p, err := plan(46, 255000, id); err == nil || p.Eligible {
			t.Fatal("invalid stage", id)
		}
	}
}
