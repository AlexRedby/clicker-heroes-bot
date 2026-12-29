package timelapse

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"

	"clicker-heroes-bot/internal/rubybudget"
)

func TestQuickAscensionPinnedClientFormula(t *testing.T) {
	// Static official 6144 formula reconstructed independently with Python
	// Decimal (80 digits), including per-section floors and complete primal sums.
	// These are mathematical vectors, not exact native BigNumber/UI observations.
	raw, err := os.ReadFile("testdata/quick-ascension-reference.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases []struct {
		Input          QuickAscensionInput
		LogHeroSouls   float64
		SmallHeroSouls string
	}
	if err := json.Unmarshal(raw, &cases); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		got, err := CalculateQuickAscension(nil, tc.Input)
		if err != nil || math.Abs(got.LogHeroSouls-tc.LogHeroSouls) > 1e-8 || (tc.SmallHeroSouls != "" && got.HeroSoulsEstimate != tc.SmallHeroSouls) || got.Rubies != 500 || !got.Approximate {
			t.Fatalf("input %+v got %+v/%v want log %.12f small %s", tc.Input, got, err, tc.LogHeroSouls, tc.SmallHeroSouls)
		}
	}
	base := QuickAscensionInput{Build: QuickAscensionBuild, HighestZone: 1000000, AncientSoulsTotal: 10000, LogSolomonMultiplier: 1000, PrimalChanceBonusPercent: 5000}
	atCap, err := CalculateQuickAscension(nil, base)
	if err != nil {
		t.Fatal(err)
	}
	base.HighestZone++
	beyond, err := CalculateQuickAscension(nil, base)
	if err != nil || beyond.LogHeroSouls != atCap.LogHeroSouls || !beyond.Capped || beyond.RushWindow || !atCap.RushWindow {
		t.Fatal("reward grew beyond the native cap", atCap, beyond, err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	base.HighestZone = 0
	if _, err := CalculateQuickAscension(ctx, base); err != context.Canceled {
		t.Fatal("canceled minimum-reward calculation", err)
	}
	for _, bad := range []QuickAscensionInput{{Build: "unknown"}, {Build: QuickAscensionBuild, HighestZone: -1}, {Build: QuickAscensionBuild, LogSolomonMultiplier: math.Inf(1)}, {Build: QuickAscensionBuild, PrimalChanceBonusPercent: math.NaN()}, {Build: QuickAscensionBuild, AncientSoulsTotal: -1}} {
		if _, err := CalculateQuickAscension(nil, bad); err == nil {
			t.Fatal("unsupported input accepted", bad)
		}
	}
}

func TestQuickAscensionUsesSharedBudgetAndFreshRunEvidence(t *testing.T) {
	now := time.Now()
	_, prep, _ := prepared(now)
	prep.HighestZone = 250000
	prep.Zone = 250001 // A failed next boss can be one zone beyond highest finished.
	prep.Rubies = 1000
	forecast, err := CalculateQuickAscension(nil, QuickAscensionInput{Build: prep.Build, HighestZone: prep.HighestZone, AncientSoulsTotal: 10000, LogSolomonMultiplier: 400, PrimalChanceBonusPercent: 1000})
	if err != nil {
		t.Fatal(err)
	}
	policy := QuickAscensionPolicy{Enabled: true, MinSoulGainRatio: .25}
	budget := rubybudget.Snapshot{Run: rubybudget.OrdinaryRun{Start: "0/0", Current: prep.AscensionID}, ProfileID: prep.ProfileID, InitialAllowance: 700, Spent: 100, ProtectedBalance: 200, PerAscensionCap: 600, SpentByAscension: map[string]uint64{"0/0": 100}}
	capital := forecast.LogHeroSouls
	if got := AssessQuickAscension(now, policy, prep, forecast, budget, capital, true); !got.Candidate {
		t.Fatal(got)
	}
	cases := []struct {
		name   string
		mutate func(*QuickAscensionPolicy, *Preparation, *QuickAscensionForecast, *rubybudget.Snapshot, *float64, *bool)
	}{
		{"disabled", func(p *QuickAscensionPolicy, _ *Preparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.Enabled = false
		}},
		{"stale-save", func(_ *QuickAscensionPolicy, p *Preparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.ExportedAt = now.Add(-time.Minute)
		}},
		{"frame before export", func(_ *QuickAscensionPolicy, p *Preparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.ObservedAt = now.Add(-time.Millisecond)
		}},
		{"wallet drift", func(_ *QuickAscensionPolicy, p *Preparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.Observed, b.ObservedBalance = true, p.Rubies-1
		}},
		{"stale-highest", func(_ *QuickAscensionPolicy, _ *Preparation, f *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			f.HighestZone--
		}},
		{"changed-price", func(_ *QuickAscensionPolicy, _ *Preparation, f *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			f.Rubies = 50
		}},
		{"no-wall", func(_ *QuickAscensionPolicy, _ *Preparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, wall *bool) {
			*wall = false
		}},
		{"unbound-run", func(_ *QuickAscensionPolicy, _ *Preparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.Run = rubybudget.OrdinaryRun{}
		}},
		{"unbound-QA-counter", func(_ *QuickAscensionPolicy, p *Preparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.AscensionID = "0/2"
		}},
		{"poor-gain", func(_ *QuickAscensionPolicy, _ *Preparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, capital *float64, _ *bool) {
			*capital += 2
		}},
		{"zero-allowance", func(_ *QuickAscensionPolicy, _ *Preparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.InitialAllowance, b.Spent = 0, 0
		}},
		{"pending-Timelapse", func(_ *QuickAscensionPolicy, _ *Preparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.Pending = &rubybudget.Reservation{ID: "pending-tl"}
		}},
		{"protected-balance", func(_ *QuickAscensionPolicy, p *Preparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.Rubies = 600
		}},
		{"combined-cap", func(_ *QuickAscensionPolicy, _ *Preparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.PerAscensionCap = 599
		}},
		{"wrong-profile", func(_ *QuickAscensionPolicy, _ *Preparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.ProfileID = "other"
		}},
		{"beyond-cap", func(_ *QuickAscensionPolicy, p *Preparation, f *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.HighestZone, f.HighestZone, f.RewardZone = 1000001, 1000001, 1000000
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, s, f, b, c, wall := policy, prep, forecast, budget, capital, true
			tc.mutate(&p, &s, &f, &b, &c, &wall)
			if got := AssessQuickAscension(now, p, s, f, b, c, wall); got.Candidate {
				t.Fatal("unsafe advisory readiness", got)
			}
		})
	}
}
