package bot

import (
	"errors"
	"testing"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"
	"clicker-heroes-bot/internal/timelapse"
)

func TestSteamReceiptAndSharedBudget(t *testing.T) {
	// Complete a Quick Ascension followed by a Timelapse without resetting
	// the ordinary run. Combat contributes additional progress during the visit.
	read := func(rubies, zone, resets, count int, souls string) *ancientcalc.DecodedSave {
		return ancientcalc.DecodeSave(t.Context(), editedOfferExport(t, timelapse.SteamBuild, rubies, zone, resets, souls, func(s map[string]any) {
			s["highestFinishedZone"], s["timelapses"] = zone-1, count
		}))
	}
	first := read(1300, 188, 4, 0, "2")
	middle := read(800, 188, 5, 0, "1002")
	last := read(700, 370, 5, 1, "1002")
	ctx := t.Context()
	state, err := first.ReadOfferState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	b := newTestRubyBudget(t, 800)
	b.config.ProtectedBalance, b.config.PerAscensionCap = 500, 600
	total := uint64(0)
	for _, step := range []struct {
		before, after *ancientcalc.DecodedSave
		shop          rubyShopObservation
		hours, price  int
		kind          string
	}{
		{first, middle, rubyShopObservation{Dialog: "shop", Rubies: 1300, QuickAscensionPrice: 500, QuickAscensionReward: "1000"}, 0, 500, rubyQuick},
		{middle, last, rubyShopObservation{Dialog: rubyTimelapse, Rubies: 800, TimelapsePrices: map[int]int{8: 100, 24: 200}}, 8, 100, rubyTimelapse},
	} {
		start, err := step.before.ReadOfferState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		observeRubyBudget(t, b, start, 0)
		w := timelapse.OfferWallet(start)
		prompt := rubyDialogObservation{Dialog: rubyConfirm, Kind: step.kind, Rubies: &step.shop.Rubies, Price: step.price}
		order, err := step.shop.confirmedOrder(w, step.hours, prompt)
		if err != nil {
			t.Fatal(err)
		}
		r, err := b.ledger.Reserve(order)
		if err != nil {
			t.Fatal(err)
		}
		p := timelapsePreview{}
		p.State = start
		p.observeShop(step.shop)
		if err := p.compareOutcome(ctx, step.before, step.after, step.hours); err != nil {
			t.Fatal(err)
		}
		if _, err := p.matchConfirmation(prompt); err == nil {
			t.Fatal("two exports without a receipt settled the purchase")
		}
		result := rubyDialogObservation{Dialog: rubyResult, Kind: step.kind, HeroSoulsReward: "1000"}
		if step.kind == rubyTimelapse {
			balance, zones := 700, 156
			result.Rubies, result.ZonesBeaten = &balance, &zones
		}
		if err := p.observeReceipt(result); err != nil {
			t.Fatal(err)
		}
		debit, err := p.matchConfirmation(prompt)
		if err != nil {
			t.Fatal(err)
		}
		if err := b.ledger.ConfirmSpent(r.ID, debit); err != nil {
			t.Fatal(err)
		}
		total += uint64(step.price)
		end, err := step.after.ReadOfferState(ctx)
		if err != nil {
			t.Fatal(err)
		}
		s, err := b.ledger.Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		if s.ObservedBalance != end.Rubies || s.Spent != total || s.SpentByAscension[state.AscensionID] != total ||
			s.Run.Current != end.AscensionID || s.Run.Start != state.AscensionID || s.Pending != nil {
			t.Fatal("inconsistent receipt settlement", s)
		}
		if step.kind == rubyTimelapse && (!errors.Is(s.Check(1, s.Run.Current, end.Rubies), rubybudget.ErrCap) || *p.Outcome.ZonesOutsideResult != 26) {
			t.Fatal("Quick Ascension replenished the cap or combat progress was attributed to the purchase")
		}
		if err := b.close(); err != nil {
			t.Fatal(err)
		}
	}
}

func TestSteamQuickDebitAndHeroSoulCreditAreIndependent(t *testing.T) {
	for _, tc := range []struct {
		before, after, shown string
		match, plan          bool
	}{
		{"1000", "1005", "5", false, false},
		{"1e11", "1e11", "7", true, false},
		{"2", "10005000000001", "1.001e13", true, true},
	} {
		t.Run(tc.shown, func(t *testing.T) {
			ctx := t.Context()
			save := func(rubies, resets int, souls string) *ancientcalc.DecodedSave {
				return ancientcalc.DecodeSave(ctx, editedOfferExport(t, timelapse.SteamBuild, rubies, 40, resets, souls, func(s map[string]any) { s["highestFinishedZone"] = 39 }))
			}
			p := timelapsePreview{}
			p.State.Rubies = 700
			p.observeShop(rubyShopObservation{Dialog: "shop", Rubies: 700, QuickAscensionPrice: 500, QuickAscensionReward: tc.shown})
			result := rubyDialogObservation{Dialog: rubyResult, Kind: rubyQuick, HeroSoulsReward: tc.shown}
			if err := p.comparePurchase(ctx, save(700, 4, tc.before), save(200, 5, tc.after), 0, &result, ancientcalc.BuildOptions{}); err != nil {
				t.Fatal(err)
			}
			prompt := rubyDialogObservation{Dialog: rubyConfirm, Kind: rubyQuick, Price: 500, Rubies: new(700)}
			if _, err := p.matchConfirmation(prompt); (err == nil) != tc.match || (p.Outcome.ActiveAfter != nil) != tc.plan {
				t.Fatal("incorrect debit or allocation decision", err, p.Outcome.ActiveAfterError)
			}
		})
	}
}

func TestSteamReceiptRejectsUnrelatedPrompt(t *testing.T) {
	pre := rubybudget.Wallet{Balance: 700}
	prompt := rubyDialogObservation{Dialog: rubyConfirm, Kind: rubyTimelapse, Rubies: new(700), Price: 100}
	shop := rubyShopObservation{Dialog: rubyTimelapse, Rubies: 700, TimelapsePrices: map[int]int{8: 100, 24: 200}}
	for _, change := range []func(*rubyDialogObservation){
		func(p *rubyDialogObservation) { p.Dialog = rubyResult },
		func(p *rubyDialogObservation) { p.Kind = rubyQuick },
		func(p *rubyDialogObservation) { p.Rubies = nil },
		func(p *rubyDialogObservation) { p.Rubies = new(701) },
		func(p *rubyDialogObservation) { p.Price = 200 },
	} {
		bad := prompt
		change(&bad)
		if _, err := shop.confirmedOrder(pre, 8, bad); err == nil {
			t.Fatal("accepted a different confirmation", bad)
		}
	}
	shop.TimelapsePrices[24] = 100
	for _, hours := range []int{8, 24} {
		if _, err := shop.confirmedOrder(pre, hours, prompt); err == nil {
			t.Fatal("price alone identified duration", hours)
		}
	}
	delete(shop.TimelapsePrices, 8)
	if _, err := shop.confirmedOrder(pre, 24, prompt); err == nil {
		t.Fatal("unobserved duration was accepted")
	}
}

func TestSteamReceiptNeedsProgressAndCompleteCounters(t *testing.T) {
	ctx := t.Context()
	for _, tc := range []struct {
		name  string
		zones int
		drop  string
		want  bool
	}{
		{"zero paid zones", 0, "", true},
		{"combat progress", 156, "", true},
		{"all progress paid", 182, "", true},
		{"receipt exceeds progress", 183, "", false},
		{"unknown counter", 156, "timelapses", false},
		{"unknown run", 156, "startTime", false},
		{"missing cycle", 156, "numAscensionsThisTranscension", false},
		{"only HUD progress", 156, "highestFinishedZone", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			read := func(balance, zone, count int) *ancientcalc.DecodedSave {
				return ancientcalc.DecodeSave(ctx, editedOfferExport(t, timelapse.SteamBuild, balance, zone, 4, "1000", func(s map[string]any) {
					s["highestFinishedZone"], s["timelapses"] = zone-1, count
					delete(s, tc.drop)
					if tc.drop == "startTime" {
						delete(s["stats"].(map[string]any)["currentAscension"].(map[string]any), tc.drop)
					}
				}))
			}
			p := timelapsePreview{}
			p.State.Rubies = 700
			p.observeShop(rubyShopObservation{Dialog: rubyTimelapse, Rubies: 700, TimelapsePrices: map[int]int{8: 100}})
			result := rubyDialogObservation{Dialog: rubyResult, Kind: rubyTimelapse, Rubies: new(600), ZonesBeaten: &tc.zones}
			if err := p.comparePurchase(ctx, read(700, 188, 0), read(600, 370, 1), 8, &result, ancientcalc.BuildOptions{}); err != nil {
				t.Fatal("lost diagnostic comparison", err)
			}
			prompt := rubyDialogObservation{Dialog: rubyConfirm, Kind: rubyTimelapse, Rubies: new(700), Price: 100}
			if _, err := p.matchConfirmation(prompt); (err == nil) != tc.want {
				t.Fatal("unexpected purchase match", err)
			}
		})
	}
}
