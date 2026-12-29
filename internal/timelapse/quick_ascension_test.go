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
	policy := quickAscensionPolicy{Enabled: true, MinSoulGainRatio: .25}
	budget := rubybudget.Snapshot{Run: rubybudget.OrdinaryRun{Start: "0/0", Current: prep.AscensionID}, ProfileID: prep.ProfileID, InitialAllowance: 700, Spent: 100, ProtectedBalance: 200, PerAscensionCap: 600, SpentByAscension: map[string]uint64{"0/0": 100}}
	capital := forecast.LogHeroSouls
	if got := assessQuickAscension(now, policy, prep, forecast, budget, capital, true); !got.Candidate {
		t.Fatal(got)
	}
	cases := []struct {
		name   string
		mutate func(*quickAscensionPolicy, *purchasePreparation, *QuickAscensionForecast, *rubybudget.Snapshot, *float64, *bool)
	}{
		{"disabled", func(p *quickAscensionPolicy, _ *purchasePreparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.Enabled = false
		}},
		{"stale-save", func(_ *quickAscensionPolicy, p *purchasePreparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.ExportedAt = now.Add(-time.Minute)
		}},
		{"frame before export", func(_ *quickAscensionPolicy, p *purchasePreparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.ObservedAt = now.Add(-time.Millisecond)
		}},
		{"wallet drift", func(_ *quickAscensionPolicy, p *purchasePreparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.Observed, b.ObservedBalance = true, p.Rubies-1
		}},
		{"stale-highest", func(_ *quickAscensionPolicy, _ *purchasePreparation, f *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			f.HighestZone--
		}},
		{"changed-price", func(_ *quickAscensionPolicy, _ *purchasePreparation, f *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			f.Rubies = 50
		}},
		{"no-wall", func(_ *quickAscensionPolicy, _ *purchasePreparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, wall *bool) {
			*wall = false
		}},
		{"unbound-run", func(_ *quickAscensionPolicy, _ *purchasePreparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.Run = rubybudget.OrdinaryRun{}
		}},
		{"unbound-QA-counter", func(_ *quickAscensionPolicy, p *purchasePreparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.AscensionID = "0/2"
		}},
		{"poor-gain", func(_ *quickAscensionPolicy, _ *purchasePreparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, capital *float64, _ *bool) {
			*capital += 2
		}},
		{"zero-allowance", func(_ *quickAscensionPolicy, _ *purchasePreparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.InitialAllowance, b.Spent = 0, 0
		}},
		{"pending-Timelapse", func(_ *quickAscensionPolicy, _ *purchasePreparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.Pending = &rubybudget.Reservation{ID: "pending-tl"}
		}},
		{"protected-balance", func(_ *quickAscensionPolicy, p *purchasePreparation, _ *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.Rubies = 600
		}},
		{"combined-cap", func(_ *quickAscensionPolicy, _ *purchasePreparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.PerAscensionCap = 599
		}},
		{"wrong-profile", func(_ *quickAscensionPolicy, _ *purchasePreparation, _ *QuickAscensionForecast, b *rubybudget.Snapshot, _ *float64, _ *bool) {
			b.ProfileID = "other"
		}},
		{"beyond-cap", func(_ *quickAscensionPolicy, p *purchasePreparation, f *QuickAscensionForecast, _ *rubybudget.Snapshot, _ *float64, _ *bool) {
			p.HighestZone, f.HighestZone, f.RewardZone = 1000001, 1000001, 1000000
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, s, f, b, c, wall := policy, prep, forecast, budget, capital, true
			tc.mutate(&p, &s, &f, &b, &c, &wall)
			if got := assessQuickAscension(now, p, s, f, b, c, wall); got.Candidate {
				t.Fatal("unsafe advisory readiness", got)
			}
		})
	}
}

type quickAscensionPolicy struct {
	Enabled          bool
	MinSoulGainRatio float64
	MaxEvidenceAge   time.Duration
}

type quickAscensionReadiness struct {
	Candidate bool   `json:"candidate"`
	Reason    string `json:"reason"`
}

// assessQuickAscension models future advisory readiness against the shared
// ruby ledger. Capital includes retained and invested souls. The ledger binds
// the export counter to the ordinary run, including any QA increments.
func assessQuickAscension(now time.Time, policy quickAscensionPolicy, prep purchasePreparation, forecast QuickAscensionForecast, budget rubybudget.Snapshot, logCapital float64, wallVerified bool) quickAscensionReadiness {
	fail := func(reason string) quickAscensionReadiness { return quickAscensionReadiness{Reason: reason} }
	if !policy.Enabled {
		return fail("Quick Ascension disabled")
	}
	if !prep.fresh(now, policy.MaxEvidenceAge) {
		return fail("fresh export and shared-frame preparation required")
	}
	if prep.Build != QuickAscensionBuild || forecast.Build != prep.Build || forecast.Rubies != QuickAscensionRubyCost || prep.Zone < 1 || prep.Zone > prep.HighestZone+1 || forecast.HighestZone != prep.HighestZone || forecast.HighestZone < 0 || forecast.RewardZone != min(forecast.HighestZone, QuickAscensionRewardCeiling) || !validFloat(forecast.LogHeroSouls) || forecast.LogHeroSouls < math.Log10(7) {
		return fail("unsupported or stale Quick Ascension forecast")
	}
	if forecast.HighestZone > QuickAscensionRewardCeiling {
		return fail("Quick Ascension reward ceiling reached")
	}
	if !wallVerified {
		return fail("confirmed combat wall required")
	}
	if !validFloat(logCapital) || logCapital < 0 || !validFloat(policy.MinSoulGainRatio) || policy.MinSoulGainRatio <= 0 || forecast.LogHeroSouls-logCapital < math.Log10(policy.MinSoulGainRatio) {
		return fail("insufficient or unknown useful soul gain")
	}
	if !prep.matchesWallet(budget) {
		return fail("ruby budget profile or balance mismatch")
	}
	if err := budget.Check(forecast.Rubies, prep.AscensionID, prep.Rubies); err != nil {
		return fail(err.Error())
	}
	return quickAscensionReadiness{Candidate: true, Reason: "advisory candidate; automated Quick Ascension purchases are disabled"}
}
