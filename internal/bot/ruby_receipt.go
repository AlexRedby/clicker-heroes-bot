package bot

import (
	"errors"
	"math/big"

	"clicker-heroes-bot/internal/rubybudget"
	"clicker-heroes-bot/internal/timelapse"
)

// The Steam Timelapse prompt has no duration. Only the recorded 8h price
// with one matching row in the chooser can identify the selected offer.
func (shop rubyShopObservation) confirmedOrder(before rubybudget.Wallet, hours int, prompt rubyDialogObservation) (rubybudget.Order, error) {
	if prompt.Dialog != rubyConfirm || prompt.Rubies == nil || *prompt.Rubies != shop.Rubies ||
		shop.Rubies < prompt.Price || prompt.Price <= 0 || uint64(shop.Rubies) != before.Balance {
		return rubybudget.Order{}, errors.New("purchase confirmation balance differs from the saved offer")
	}
	switch prompt.Kind {
	case rubyQuick:
		if shop.Dialog != "shop" || hours != 0 || prompt.Price != timelapse.QuickAscensionRubyCost ||
			shop.QuickAscensionPrice != prompt.Price || shop.QuickAscensionReward == "" {
			return rubybudget.Order{}, errors.New("expected the matching Quick Ascension offer")
		}
	case rubyTimelapse:
		if shop.Dialog != rubyTimelapse || hours != 8 || prompt.Price != rubyTimelapseCost || shop.TimelapsePrices[hours] != prompt.Price {
			return rubybudget.Order{}, errors.New("expected the recorded Steam 8h Timelapse offer")
		}
		for duration, price := range shop.TimelapsePrices {
			if duration != hours && price == prompt.Price {
				return rubybudget.Order{}, errors.New("ambiguous Timelapse price in the duration chooser")
			}
		}
	default:
		return rubybudget.Order{}, errors.New("unrecognized purchase confirmation")
	}
	return rubybudget.Order{Kind: prompt.Kind, Amount: uint64(prompt.Price), Hours: hours, Before: before}, nil
}

// An offline replay compares evidence only. It has no reservation ID and
// cannot establish input ownership, capture ordering or export freshness.
func (p *timelapsePreview) matchConfirmation(prompt rubyDialogObservation) (rubybudget.Receipt, error) {
	o := p.Outcome
	if p.Shop == nil || o == nil || o.NativeResult == nil {
		return rubybudget.Receipt{}, errors.New("purchase confirmation requires a matching offer and result")
	}
	debit, err := o.SavedDebit()
	if err != nil {
		return rubybudget.Receipt{}, err
	}
	order, err := p.Shop.confirmedOrder(debit.Before, o.Hours, prompt)
	if err != nil {
		return rubybudget.Receipt{}, err
	}
	if order != debit.Order {
		return rubybudget.Receipt{}, rubybudget.ErrReceipt
	}
	if order.Kind == rubyQuick {
		for _, shown := range []string{p.Shop.QuickAscensionReward, o.NativeResult.HeroSoulsReward} {
			value, err := ancientBudgetValue(shown)
			if err != nil || value.Cmp(big.NewRat(7, 1)) < 0 {
				return rubybudget.Receipt{}, errors.New("Quick Ascension reward is below the minimum of seven Hero Souls")
			}
		}
	}
	if order.Kind == rubyTimelapse {
		zones := o.NativeResult.ZonesBeaten
		if zones == nil || *zones < 0 || *zones > order.Hours*timelapse.MaxZonesPerHour || int64(*zones) > *o.RunZoneDelta {
			return rubybudget.Receipt{}, errors.New("Timelapse result exceeds the selected duration or saved progress")
		}
	}
	return debit, nil
}
