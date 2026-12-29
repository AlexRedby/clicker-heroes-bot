package timelapse

import (
	"math/big"
	"strings"

	"clicker-heroes-bot/internal/ancientcalc"
)

// QuickWalletComparison separates the gross reward from the net change in
// the saved balance. The client discards the smaller addend only when the
// normalized decimal exponents differ by more than ten. Other differences
// (including final game rounding and saved precision) stay in the residual.
type QuickWalletComparison struct {
	Before             string `json:"before"`
	After              string `json:"after"`
	EstimatedAfter     string `json:"estimatedAfter"`
	AfterMinusEstimate string `json:"afterMinusEstimate"`
	Discarded          string `json:"discarded,omitempty"`
}

// CompareQuickReward is advisory. Neither a forecast nor a matching wallet
// can stand in for the actual saved credit when authorizing another action.
func (o *OfferOutcome) CompareQuickReward(estimate string) {
	o.QuickWallet, o.CreditMinusEstimate = nil, ""
	if o.beforeSouls == nil || o.afterSouls == nil {
		return
	}
	if _, err := ancientcalc.Value(estimate); err != nil {
		return
	}
	reward, ok := new(big.Rat).SetString(estimate)
	if !ok || reward.Sign() <= 0 {
		return
	}
	before, after := o.beforeSouls, o.afterSouls
	expected := new(big.Rat).Add(before, reward)
	o.CreditMinusEstimate = ancientcalc.ExactDecimal(new(big.Rat).Sub(after, expected))
	wallet := &QuickWalletComparison{Before: ancientcalc.ExactDecimal(before), After: ancientcalc.ExactDecimal(after)}
	if before.Sign() != 0 {
		gap := decimalOrder(reward) - decimalOrder(before)
		switch {
		case gap > 10:
			expected, wallet.Discarded = reward, "startingBalance"
		case gap < -10:
			expected, wallet.Discarded = before, "reward"
		}
	}
	wallet.EstimatedAfter = ancientcalc.ExactDecimal(expected)
	wallet.AfterMinusEstimate = ancientcalc.ExactDecimal(new(big.Rat).Sub(after, expected))
	o.QuickWallet = wallet
}

// SteamRewardCandidate returns a gross amount for display comparison when
// wallet arithmetic hides an addend. A zero-net observation never unlocks a plan.
func (o OfferOutcome) SteamRewardCandidate(display string) string {
	if o.Build != SteamBuild || o.beforeSouls == nil || o.afterSouls == nil || o.beforeSouls.Sign() == 0 {
		return ""
	}
	order := decimalOrder(o.beforeSouls)
	if decimalOrder(o.afterSouls)-order > 10 {
		// The initial balance is too small to affect the stored reward.
		return ancientcalc.ExactDecimal(o.afterSouls)
	}
	if o.beforeSouls.Cmp(o.afterSouls) == 0 {
		if _, err := ancientcalc.Value(display); err != nil {
			return ""
		}
		shown, ok := new(big.Rat).SetString(display)
		if ok && shown.Cmp(big.NewRat(7, 1)) >= 0 && order-decimalOrder(shown) > 10 {
			return display
		}
	}
	return ""
}

// decimalOrder is floor(log10(n)) for a positive finite decimal. Avoid a
// float conversion at powers of ten and for late-game balances.
func decimalOrder(n *big.Rat) int {
	places, _ := n.FloatPrec()
	digits := strings.TrimLeft(strings.Replace(n.FloatString(places), ".", "", 1), "0")
	return len(digits) - places - 1
}

func validQuickCredit(credit *big.Rat) bool {
	return credit.IsInt() && credit.Cmp(big.NewRat(7, 1)) >= 0
}
