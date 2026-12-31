package timelapse

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"math/big"
	"reflect"
	"slices"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"
)

// SteamBuild supports observations independently of the desktop forecast.
const SteamBuild = ancientcalc.SteamBuild

// OfferOutcome reports observations at the precision stored in two exports.
type OfferOutcome struct {
	Nogardnit              *NogardnitComparison   `json:"nogardnit,omitempty"`
	Build                  string                 `json:"build"`
	Kind                   string                 `json:"kind"`
	Hours                  int                    `json:"hours"`
	RubyDebit              uint64                 `json:"rubyDebit"`
	ZoneDelta              int64                  `json:"zoneDelta"`
	RunZoneDelta           *int64                 `json:"runZoneDelta,omitempty"`
	LoggedTimelapse        *TimelapseWindow       `json:"loggedTimelapse,omitempty"`
	HighestZoneDelta       int64                  `json:"highestZoneDelta"`
	TimelapsesCounterDelta *int64                 `json:"timelapsesCounterDelta,omitempty"`
	HeroSoulsDelta         string                 `json:"heroSoulsDelta,omitempty"`
	CreditMinusEstimate    string                 `json:"creditMinusEstimate,omitempty"`
	QuickWallet            *QuickWalletComparison `json:"quickWallet,omitempty"`
	Limitations            []string               `json:"limitations"`
	// Partial exports can still describe a debit without supporting a new plan.
	QuickPlanBlocker string `json:"-"`

	runStart                  int64
	beforeSouls, afterSouls   *big.Rat
	beforeWallet, afterWallet rubybudget.Wallet
	hasCycleCount             bool
}

// SavedDebit requires the full Steam run record in both exports. A positive
// result proves the saved changes only. The caller must still match the native
// offer, prompt and result before accounting for its own submitted command.
func (o OfferOutcome) SavedDebit() (rubybudget.Receipt, error) {
	if o.Build != SteamBuild || o.runStart == 0 || o.RunZoneDelta == nil ||
		o.TimelapsesCounterDelta == nil || !o.hasCycleCount {
		return rubybudget.Receipt{}, errors.New("Steam run identity, progress and purchase counters required")
	}
	r := rubybudget.Receipt{Order: rubybudget.Order{
		Before: o.beforeWallet, Amount: o.RubyDebit, Kind: o.Kind, Hours: o.Hours,
	}, After: o.afterWallet}
	if err := r.Check(); err != nil {
		return rubybudget.Receipt{}, err
	}
	return r, nil
}

// OfferWallet binds the balance, counters and original export for accounting.
func OfferWallet(state ancientcalc.TimelapseState) rubybudget.Wallet {
	count := int64(-1)
	if state.Timelapses != nil {
		count = *state.Timelapses
	}
	return rubybudget.Wallet{ProfileID: state.ProfileID, Current: state.AscensionID, Balance: state.Rubies, SaveHash: state.SaveHash, Timelapses: count}
}

// Progress uses the run's first unfinished zone when both exports record
// it. The HUD can lag behind after a boss failure or during farming.
func (o OfferOutcome) Progress() int64 {
	if o.RunZoneDelta != nil {
		return *o.RunZoneDelta
	}
	return o.ZoneDelta
}

// CompareOfferOutcome compares two supplied exports for diagnostics. Hours is
// zero for Quick Ascension. The caller must obtain price from the matching shop
// screenshot. Attribution requires timely captures and native result evidence.
// This comparison cannot authorize input or settle a ruby reservation.
func CompareOfferOutcome(ctx context.Context, before, after []byte, hours int, price int) (OfferOutcome, error) {
	return CompareOfferWithPool(ctx, before, after, hours, price, nil)
}

// CompareOfferWithPool additionally compares saved DPS scenarios when the
// duration chooser exposes a clicker count. An unreadable HUD never changes
// the receipt or the Quick Ascension checks.
func CompareOfferWithPool(ctx context.Context, before, after []byte, hours, price int, pool *ClickerPool) (OfferOutcome, error) {
	return CompareDecodedOffer(ctx, ancientcalc.DecodeSave(ctx, before), ancientcalc.DecodeSave(ctx, after), hours, price, pool)
}

// CompareDecodedOffer reconciles two distinct snapshots. Each balance, roster
// and projection is bound to the same data as its respective offer or receipt.
func CompareDecodedOffer(ctx context.Context, before, after *ancientcalc.DecodedSave, hours, price int, pool *ClickerPool) (OfferOutcome, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var empty OfferOutcome
	if hours != 0 && offerForHours(hours).Hours == 0 {
		return empty, errors.New("unsupported Timelapse duration")
	}
	if price <= 0 {
		return empty, errors.New("positive observed offer price required")
	}
	if hours == 0 && price != QuickAscensionRubyCost {
		return empty, errors.New("unexpected Quick Ascension price")
	}

	prior, err := before.ReadOfferState(ctx)
	if err != nil {
		return empty, fmt.Errorf("before export: %w", err)
	}
	current, err := after.ReadOfferState(ctx)
	if err != nil {
		return empty, fmt.Errorf("after export: %w", err)
	}
	if current.ProfileID != prior.ProfileID || current.Build != prior.Build {
		return empty, errors.New("offer profile or build changed")
	}
	// These builds share the exported hero roster shape. Only saved fields
	// from the reader are used here, independently of any forecast effects.
	if prior.Build != QuickAscensionBuild && prior.Build != SteamBuild {
		return empty, errors.New("unsupported offer outcome build")
	}
	if current.AutoClickers != prior.AutoClickers ||
		!maps.Equal(prior.Ancients, current.Ancients) || !maps.Equal(prior.Outsiders, current.Outsiders) {
		return empty, errors.New("offer Auto Clicker ownership or Ancient/Outsider levels changed")
	}
	if current.Rubies > prior.Rubies || prior.Rubies-current.Rubies != uint64(price) {
		return empty, errors.New("saved ruby debit does not match the observed offer price")
	}

	priorRun, err := before.ReadOfferRoster(ctx)
	if err != nil {
		return empty, fmt.Errorf("before export: %w", err)
	}
	currentRun, err := after.ReadOfferRoster(ctx)
	if err != nil {
		return empty, fmt.Errorf("after export: %w", err)
	}
	if currentRun.Transcensions != priorRun.Transcensions || currentRun.TranscensionTimestamp != priorRun.TranscensionTimestamp {
		return empty, errors.New("offer Transcension context changed")
	}

	if a, b := prior.Transcendent, current.Transcendent; (a == nil) != (b == nil) || a != nil && *a != *b {
		return empty, errors.New("offer Transcension status changed")
	}
	if a, b := prior.AscensionsThisTranscension, current.AscensionsThisTranscension; (a == nil) != (b == nil) ||
		a != nil && *b-*a != currentRun.Ascensions-priorRun.Ascensions {
		return empty, errors.New("inconsistent Ascension counters within this Transcension")
	}

	out := OfferOutcome{
		Build: prior.Build, Kind: rubybudget.Timelapse, Hours: hours, RubyDebit: prior.Rubies - current.Rubies,
		beforeWallet: OfferWallet(prior), afterWallet: OfferWallet(current),
		hasCycleCount: prior.AscensionsThisTranscension != nil,
		ZoneDelta:     current.Zone - prior.Zone, HighestZoneDelta: current.HighestZone - prior.HighestZone,
		Limitations: []string{"Attributing saved changes to the offer requires adjacent captures and a matching native result."},
	}
	if prior.Timelapses != nil && current.Timelapses != nil {
		delta := *current.Timelapses - *prior.Timelapses
		out.TimelapsesCounterDelta = &delta
	}
	heroesUnchanged := slices.Equal(priorRun.Heroes, currentRun.Heroes)
	runIDsKnown := prior.CurrentRunID != "" && current.CurrentRunID != ""
	if runIDsKnown && prior.CurrentRunID != current.CurrentRunID {
		if hours > 0 {
			return empty, errors.New("Timelapse changed the current run")
		}
		return empty, errors.New("Quick Ascension changed the current run")
	}
	if prior.RunHighestFinished != nil && current.RunHighestFinished != nil {
		delta := *current.RunHighestFinished - *prior.RunHighestFinished
		out.RunZoneDelta = &delta
		if runIDsKnown {
			out.runStart = prior.TimelapseStart()
		}
	}
	if hours != 0 {
		if currentRun.Ascensions != priorRun.Ascensions || out.Progress() < 0 || out.HighestZoneDelta < 0 {
			return empty, errors.New("Timelapse reset count changed or zone progression regressed")
		}
		if out.Build == SteamBuild && out.RunZoneDelta == nil {
			out.Limitations = append(out.Limitations, "Missing run progress. The zone delta reflects visible positions only.")
		}
		if prior.ClickerPlacements == nil && current.ClickerPlacements == nil {
			out.Limitations = append(out.Limitations, "No placement counters to check for Auto Clicker changes between screenshots.")
		}
		for i, old := range priorRun.Heroes {
			next := currentRun.Heroes[i]
			if next.Level < old.Level || next.Locked && !old.Locked {
				return empty, errors.New("Timelapse hero progression regressed")
			}
		}
		if out.Progress() > int64(hours*MaxZonesPerHour) {
			out.Limitations = append(out.Limitations, "Zone gain exceeds the duration limit of the reference forecast.")
		}
		if !heroesUnchanged {
			out.Limitations = append(out.Limitations, "Heroes or gilds changed between exports, which limits attribution to the offer.")
		}
		if pool != nil {
			out.Nogardnit = out.compareNogardnit(ctx, prior, current, priorRun, currentRun, *pool)
		}
		return out, ctx.Err()
	}

	if currentRun.Ascensions != priorRun.Ascensions+1 {
		return empty, errors.New("Quick Ascension requires one additional world reset count")
	}
	if out.ZoneDelta != 0 || out.Progress() != 0 || out.HighestZoneDelta != 0 || priorRun.Target.ID == 0 || !heroesUnchanged {
		return empty, errors.New("Quick Ascension zone, highest zone or heroes changed")
	}
	if !maps.Equal(priorRun.PurchasedUpgrades, currentRun.PurchasedUpgrades) || priorRun.PaidForRubyMultiplier != currentRun.PaidForRubyMultiplier {
		return empty, errors.New("Quick Ascension hero upgrades changed")
	}
	if (prior.Timelapses == nil) != (current.Timelapses == nil) || out.TimelapsesCounterDelta != nil && *out.TimelapsesCounterDelta != 0 {
		return empty, errors.New("Quick Ascension Timelapse counter changed")
	}
	if prior.EquippedRelics != nil && current.EquippedRelics != nil &&
		(!reflect.DeepEqual(prior.EquippedRelics, current.EquippedRelics) || prior.QuickEffects.AncientSoulsTotal != current.QuickEffects.AncientSoulsTotal) {
		return empty, errors.New("Quick Ascension equipment or total Ancient Souls changed")
	}
	oldWallet, okBefore := new(big.Rat).SetString(priorRun.Souls)
	newWallet, okAfter := new(big.Rat).SetString(currentRun.Souls)
	credit := new(big.Rat)
	if !okBefore || !okAfter || credit.Sub(newWallet, oldWallet).Sign() < 0 {
		return empty, errors.New("Quick Ascension requires a nondecreasing Hero Soul balance")
	}
	switch {
	case credit.Sign() == 0:
		// Seven is the minimum award. Keep a possible zero-net Steam receipt
		// for diagnostics only if even that award could disappear.
		if out.Build != SteamBuild || !runIDsKnown || oldWallet.Sign() == 0 || decimalOrder(oldWallet) <= 10 {
			return empty, errors.New("Quick Ascension requires a positive saved Hero Soul credit")
		}
		out.QuickPlanBlocker = "no Hero Soul increase in the saved wallet"
		out.Limitations = append(out.Limitations, "The ruby debit was observed but no Hero Soul credit can be verified.")
	case !validQuickCredit(credit):
		out.QuickPlanBlocker = "expected a whole Quick Ascension credit of at least seven Hero Souls"
	case out.TimelapsesCounterDelta == nil:
		out.QuickPlanBlocker = "Timelapse counter unavailable"
	case prior.AscensionsThisTranscension == nil:
		out.QuickPlanBlocker = "Ascension counter within the current Transcension unavailable"
	case prior.CurrentRunID == "" || current.CurrentRunID == "":
		out.QuickPlanBlocker = "current Ascension identity unavailable"
	case prior.EquippedRelics == nil || current.EquippedRelics == nil:
		out.QuickPlanBlocker = "cannot verify equipped relics"
	}
	out.Kind = rubybudget.QuickAscension
	out.HeroSoulsDelta = ancientcalc.ExactDecimal(credit)
	out.beforeSouls, out.afterSouls = oldWallet, newWallet
	out.Limitations = append(out.Limitations, "The Hero Soul delta reflects the decimal precision in the exports.")
	return out, nil
}
