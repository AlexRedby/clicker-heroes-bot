package bot

import (
	"fmt"
	"slices"
	"strings"
	"time"

	"clicker-heroes-bot/internal/timelapse"
)

func (v *timelapsePreview) writeHeroRequirements(b *strings.Builder) {
	r := v.HeroRequirements
	if r == nil {
		return
	}
	b.WriteString(". Steam hero requirements (reference only)")
	for _, goal := range r.Levels {
		fmt.Fprintf(b, ", %s level %d of %d", goal.Name, goal.Current, goal.Required)
		if goal.Locked {
			b.WriteString(" (locked)")
		}
	}
	if len(r.Upgrades) != 0 {
		fmt.Fprintf(b, ", unmet upgrade IDs %v", r.Upgrades)
	}
}

func timelapseOfferReport(v *timelapsePreview, row timelapse.Row, ui rubyShopObservation, budgetStatus string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Timelapse %dh offer preview", row.Hours)
	price := ui.TimelapsePrices[row.Hours]
	shopWalletKnown := ui.Dialog != "" && ui.Rubies >= 0
	if price > 0 {
		fmt.Fprintf(&b, ", displayed price %d rubies", price)
		if budgetStatus != "" {
			fmt.Fprintf(&b, " (%s)", budgetStatus)
		}
		if price != row.Rubies {
			fmt.Fprintf(&b, ", forecast used %d rubies", row.Rubies)
		}
	} else {
		b.WriteString(", displayed price unavailable")
	}
	if price > 0 && !shopWalletKnown {
		b.WriteString(", current ruby balance unavailable")
	}
	if shopWalletKnown && uint64(ui.Rubies) != v.State.Rubies {
		fmt.Fprintf(&b, ", ruby balance mismatch (shop %d, save %d)", ui.Rubies, v.State.Rubies)
	}
	if price > 0 {
		saveShort := v.State.Rubies < uint64(price)
		shopShort := shopWalletKnown && ui.Rubies < price
		switch {
		case saveShort && shopShort:
			b.WriteString(", insufficient rubies in save and shop")
		case saveShort:
			b.WriteString(", insufficient saved rubies")
		case shopShort:
			b.WriteString(", insufficient shop rubies")
		case shopWalletKnown:
			b.WriteString(", both balances cover the displayed price")
		}
	}

	fmt.Fprintf(&b, ". Ideal forecast up to %d zones", row.Zone-row.StartZone)
	if e := v.Estimate; e != nil && e.SecondsSaved > 0 {
		activeTime := time.Duration(e.SecondsSaved * float64(time.Second)).Round(time.Second)
		fmt.Fprintf(&b, ", equivalent to about %s at the measured Active speed", activeTime)
	}
	free := -1
	if ui.Clickers != nil {
		free = ui.Clickers.Free
		fmt.Fprintf(&b, ". Auto Clickers %d free / %d owned", free, v.State.AutoClickers)
		if n := v.Nogardnit; n != nil {
			if multiplier := n.WithFree(free); multiplier != "" {
				fmt.Fprintf(&b, ", estimated Nogardnit idle DPS x%s", multiplier)
				if free < n.Owned {
					fmt.Fprintf(&b, " (x%s with all free)", n.WithAllFree)
				}
			}
		}
		if int64(free) < v.State.AutoClickers {
			b.WriteString(", forecast assumes the entire pool is free")
		}
		v.writeNogardnitComparison(&b, row.Hours)
	} else {
		fmt.Fprintf(&b, ". Auto Clickers %d owned, free count unavailable", v.State.AutoClickers)
	}

	const nativeNogardnit = "native Nogardnit behavior unverified"
	var reasons []string
	for _, reason := range v.Blocked {
		switch reason {
		case "paid confirmation, cancellation and outcome are not verified",
			"paid automation requires an explicit finite persisted ruby allowance":
			continue
		case "fresh same-export shared-frame Auto Clicker evidence required":
			if free >= 0 {
				continue
			}
		case "insufficient saved rubies for the first offer":
			if price > 0 {
				continue
			}
		}
		reasons = append(reasons, reason)
	}
	if free == 0 && v.State.AutoClickers > 0 {
		reasons = append(reasons, "no free Auto Clicker for Nogardnit")
	}
	if free > 0 && v.State.Ancients["32"] == "" && len(v.Hybrid.SummoningRequired) == 0 {
		reasons = append(reasons, "Nogardnit level unavailable")
	}
	if free > 0 && !slices.Contains(reasons, nativeNogardnit) {
		reasons = append(reasons, nativeNogardnit)
	}
	if len(reasons) > 0 {
		fmt.Fprintf(&b, ". Preparation and forecast gaps include %s", strings.Join(reasons, ", "))
	}
	v.writeHeroRequirements(&b)
	v.writeGildEstimate(&b, reasons)
	if next := v.HybridPreparation; next != nil {
		fmt.Fprintf(&b, ". Next Hybrid step (preview only): %s", next.Next)
		if next.Reason != "" {
			fmt.Fprintf(&b, " (%s)", next.Reason)
		}
		for _, h := range next.Levels {
			fmt.Fprintf(&b, ", %s level %d to %d", h.Name, h.Current, h.Required)
			if h.Locked {
				b.WriteString(" (locked)")
			}
		}
		if len(next.Upgrades) > 0 {
			fmt.Fprintf(&b, ", upgrade IDs %v", next.Upgrades)
		}
		if len(next.DamageHeroes) > 0 {
			fmt.Fprintf(&b, ", check damage upgrades on hero IDs %v", next.DamageHeroes)
		}
		if next.SummonCount > 0 {
			fmt.Fprintf(&b, ", all %d missing Ancients", next.SummonCount)
		}
		if next.Target != "" {
			fmt.Fprintf(&b, " to %s", next.Target)
		}
		if next.Cost != "" {
			fmt.Fprintf(&b, " for %s Hero Souls", next.Cost)
		}
		if next.RefreshAfter {
			b.WriteString(", replan from a fresh save afterwards")
		}
	}
	if price <= 0 || !shopWalletKnown || uint64(ui.Rubies) != v.State.Rubies || ui.Rubies < price || len(reasons) > 0 {
		b.WriteString(". Continuing ordinary play")
	}
	b.WriteByte('.')
	return b.String()
}

func (v *timelapsePreview) writeNogardnitComparison(b *strings.Builder, hours int) {
	p := v.NogardnitPreview
	if p == nil || p.Unavailable != "" || len(p.Offers) != 1 || p.Offers[0].Hours != hours {
		return
	}
	offer := p.Offers[0]
	fmt.Fprintf(b, ". Saved setup from zone %d projects +%d zones without Nogardnit and +%d with all clickers free", p.StartZone, offer.NoBonusZones, offer.AllFreeZones)
	if p.Observed.Free > 0 && p.Observed.Free < p.Observed.Owned {
		fmt.Fprintf(b, ", +%d with %d currently free", offer.ObservedPoolZones, p.Observed.Free)
	}
	if partial := offer.DistinctPartial; partial != nil {
		if partial.Free != p.Observed.Free {
			fmt.Fprintf(b, ", +%d with %d free", partial.Zones, partial.Free)
		}
	} else if p.Observed.Owned > 1 {
		b.WriteString(", no distinct gain with a partial assignment")
	}
}

func (v *timelapsePreview) writeGildEstimate(b *strings.Builder, reported []string) {
	g, e := v.Gilds, v.GildEconomics
	if g == nil || e == nil {
		return
	}
	if e.BenefitKnown {
		fmt.Fprintf(b, ". Saved hero levels with projected Hybrid upgrades yield an estimated %d zones", e.WithoutTransfer.Zones)
		if g.MoveGilds > 0 && e.WithTransfer != nil {
			fmt.Fprintf(b, " without moving gilds and %d after transfer (%+d zones for %s Hero Souls)", e.WithTransfer.Zones, e.AdditionalZones, g.Cost)
		}
		return
	}
	if e.BaselineKnown {
		fmt.Fprintf(b, ". Saved hero levels with projected Hybrid upgrades yield an estimated %d zones without moving gilds", e.WithoutTransfer.Zones)
	}
	if g.MoveGilds == 0 {
		return
	}
	b.WriteString(". Gild transfer benefit unknown")
	var limitations []string
	for _, reason := range e.Reasons {
		if !slices.Contains(reported, reason) {
			limitations = append(limitations, reason)
		}
	}
	if len(limitations) > 0 {
		fmt.Fprintf(b, " (%s)", strings.Join(limitations, ", "))
	}
	if p := e.ConditionalEstimate; p != nil {
		fmt.Fprintf(b, ", conditional comparison %+d zones (%s)", p.AdditionalZones, p.Scope)
	}
}

func (p *timelapsePreview) quickOfferReport() string {
	ui := p.Shop
	offer := fmt.Sprintf("Quick Ascension offer on %s at HZE %d: %s Hero Souls for %d rubies", p.State.Build, p.State.HighestZone, ui.QuickAscensionReward, ui.QuickAscensionPrice)
	if p.BalanceMatches != nil && !*p.BalanceMatches {
		return offer + ". Ruby balance changed, skipping comparison."
	}
	q := p.QuickComparison
	if q == nil {
		return offer + ". No comparable estimate."
	}
	comparison := "differs from"
	if q.MatchesDisplay {
		comparison = "agrees with"
	}
	return fmt.Sprintf("%s. Display %s the %s estimate of %s at the shown precision (preview only).", offer, comparison, q.ModelBuild, q.HeroSoulsEstimate)
}
