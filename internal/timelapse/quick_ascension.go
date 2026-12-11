package timelapse

import (
	"context"
	"fmt"
	"math"
	"time"

	"clicker-heroes-bot/internal/rubybudget"
)

const QuickAscensionBuild = "1.0e12-6144"
const QuickAscensionRubyCost = 500
const QuickAscensionRewardCeiling = 1000000

// QuickAscensionInput requires effects from the calculator owner, not guessed
// allocation ratios. HighestZone is highestFinishedZonePersist, NOT currentZoneHeight.
type QuickAscensionInput struct {
	Build                    string
	HighestZone              int
	AncientSoulsTotal        int
	LogSolomonMultiplier     float64 // log10(1 + native Solomon percent * .01), including Outsider effects.
	PrimalChanceBonusPercent float64 // native GetPrimalBossSpawnPercent, including Rhageist.
}

type QuickAscensionForecast struct {
	Build             string  `json:"build"`
	HighestZone       int     `json:"highestZone"`
	RewardZone        int     `json:"rewardZone"`
	Rubies            uint64  `json:"rubies"`
	LogHeroSouls      float64 `json:"logHeroSouls"`
	HeroSoulsEstimate string  `json:"heroSoulsEstimate"`
	Capped            bool    `json:"capped"`
	RushWindow        bool    `json:"rushWindow"` // Advisory 250k-1M interval, not a game unlock.
	Approximate       bool    `json:"approximate"`
}

// CalculateQuickAscension follows official 6144 WASM funcs 24824/24825,
// 28541/28544/28546 and 28303. The source SHA256 is
// b0a8aa726c336abc9b98a11549cc45da9bec76803a0888752abd7f0fe21456db.
// Logarithmic estimates can differ at integer boundaries. Verify the actual
// offer before relying on its reward.
func CalculateQuickAscension(ctx context.Context, in QuickAscensionInput) (QuickAscensionForecast, error) {
	var out QuickAscensionForecast
	if ctx == nil {
		ctx = context.Background()
	}
	if in.Build != QuickAscensionBuild || in.HighestZone < 0 || in.HighestZone > 2147000000 || in.AncientSoulsTotal < 0 || in.AncientSoulsTotal > 2000000000 || !validFloat(in.LogSolomonMultiplier) || in.LogSolomonMultiplier < 0 || in.LogSolomonMultiplier > 200000 || !validFloat(in.PrimalChanceBonusPercent) || in.PrimalChanceBonusPercent < 0 || in.PrimalChanceBonusPercent > 1e12 {
		return out, fmt.Errorf("unsupported Quick Ascension build or effects")
	}
	if err := ctx.Err(); err != nil {
		return out, err
	}
	zone := min(in.HighestZone, QuickAscensionRewardCeiling)
	tp := .02 + .23*(1-math.Exp(-.0003*float64(in.AncientSoulsTotal)))
	// The client caches cumulative base rewards for every boss up to the cap.
	prefix := make([]float64, max(0, (zone-100)/5)+1)
	for boss := 1; boss < len(prefix); boss++ {
		if boss%1024 == 0 {
			if err := ctx.Err(); err != nil {
				return out, err
			}
		}
		prefix[boss] = prefix[boss-1] + math.Pow(float64(boss+4)/5, 1.3)
	}
	at := func(z int, chance float64) float64 {
		n := int(math.Floor(float64(z-100) / 5))
		if n < 0 {
			return math.Inf(-1)
		}
		exponent := float64(n+1) * math.Log1p(tp)
		logTP := math.Log10(20/tp) + exponent/math.Ln10
		if exponent < 50 {
			logTP = math.Log10(20/tp) + math.Log10(math.Expm1(exponent))
		}
		logReward := logSum(logTP, math.Log10(prefix[n])) + in.LogSolomonMultiplier + math.Log10(chance)
		return floorSoulLog(logReward)
	}
	start := 0
	if zone > 200000 {
		start = zone - 1000
	}
	total := math.Inf(-1)
	for start < zone {
		if err := ctx.Err(); err != nil {
			return out, err
		}
		end := min(start+500, zone)
		chance := math.Min(100, math.Max(5, in.PrimalChanceBonusPercent+25-2*float64(end/500))) * .01
		high, low := at(end, chance), at(start, chance)
		if high > low {
			gain := high
			if !math.IsInf(low, -1) {
				gain += math.Log10(-math.Expm1((low - high) * math.Ln10))
			}
			total = logSum(total, gain)
		}
		start = end
	}
	// AtLevel differences are already integers. Round their small total rather
	// than flooring a log/exp round trip (log10(1246) can round back below 1246).
	if total < 14 {
		total = math.Log10(max(7, math.Round(math.Pow(10, total))))
	}
	total = max(math.Log10(7), total)
	amount := fmt.Sprintf("%.12fe%d", math.Pow(10, total-math.Floor(total)), int(math.Floor(total)))
	if total < 14 {
		amount = fmt.Sprintf("%.0f", math.Round(math.Pow(10, total)))
	}
	return QuickAscensionForecast{Build: in.Build, HighestZone: in.HighestZone, RewardZone: zone, Rubies: QuickAscensionRubyCost, LogHeroSouls: total, HeroSoulsEstimate: amount, Capped: in.HighestZone > zone, RushWindow: in.HighestZone >= 250000 && in.HighestZone <= QuickAscensionRewardCeiling, Approximate: true}, nil
}

func logSum(a, b float64) float64 {
	if a < b {
		a, b = b, a
	}
	if math.IsInf(a, -1) {
		return a
	}
	return a + math.Log1p(math.Exp((b-a)*math.Ln10))/math.Ln10
}

func floorSoulLog(log float64) float64 {
	if log < 14 {
		return math.Log10(math.Floor(math.Pow(10, log)))
	}
	return log
}

type QuickAscensionPolicy struct {
	Enabled          bool
	MinSoulGainRatio float64
	MaxEvidenceAge   time.Duration
}

type QuickAscensionReadiness struct {
	Candidate bool   `json:"candidate"`
	Reason    string `json:"reason"`
}

// AssessQuickAscension evaluates an advisory candidate using the SAME ledger
// as Timelapse. Capital includes retained AND invested souls. A confirmed wall
// and a verified stable ordinary-run accounting key are separate facts.
// QA increments numWorldResets despite preserving zones/heroes: that raw counter
// MUST NOT renew the spending cap. Native QA execution remains unimplemented.
func AssessQuickAscension(now time.Time, policy QuickAscensionPolicy, prep Preparation, forecast QuickAscensionForecast, budget rubybudget.Snapshot, logCapital float64, wallVerified, accountingRunVerified bool) QuickAscensionReadiness {
	fail := func(reason string) QuickAscensionReadiness { return QuickAscensionReadiness{Reason: reason} }
	if !policy.Enabled {
		return fail("Quick Ascension disabled")
	}
	age := policy.MaxEvidenceAge
	if age <= 0 {
		age = 30 * time.Second
	}
	if prep.ProfileID == "" || prep.AscensionID == "" || prep.Generation == 0 || prep.Scene == "" || prep.ExportedAt.IsZero() || prep.ObservedAt.IsZero() || prep.ExportedAt.After(now) || prep.ObservedAt.After(now) || now.Sub(prep.ExportedAt) > age || now.Sub(prep.ObservedAt) > 5*time.Second {
		return fail("fresh export and shared-frame preparation required")
	}
	if prep.Build != QuickAscensionBuild || forecast.Build != prep.Build || forecast.Rubies != QuickAscensionRubyCost || prep.Zone < 1 || prep.Zone > prep.HighestZone+1 || forecast.HighestZone != prep.HighestZone || forecast.HighestZone < 0 || forecast.RewardZone != min(forecast.HighestZone, QuickAscensionRewardCeiling) || !validFloat(forecast.LogHeroSouls) || forecast.LogHeroSouls < math.Log10(7) {
		return fail("unsupported or stale Quick Ascension forecast")
	}
	if forecast.HighestZone > QuickAscensionRewardCeiling {
		return fail("Quick Ascension reward ceiling reached")
	}
	if !wallVerified || !accountingRunVerified {
		return fail("confirmed combat wall and stable ordinary-run budget key required")
	}
	if !validFloat(logCapital) || logCapital < 0 || !validFloat(policy.MinSoulGainRatio) || policy.MinSoulGainRatio <= 0 || forecast.LogHeroSouls-logCapital < math.Log10(policy.MinSoulGainRatio) {
		return fail("insufficient or unknown useful soul gain")
	}
	if budget.ProfileID != prep.ProfileID {
		return fail("ruby budget profile mismatch")
	}
	if err := budget.Check(forecast.Rubies, prep.AscensionID, prep.Rubies); err != nil {
		return fail(err.Error())
	}
	return QuickAscensionReadiness{Candidate: true, Reason: "advisory candidate; native QA offer/confirmation/result recognition unavailable"}
}
