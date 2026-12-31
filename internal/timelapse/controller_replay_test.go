package timelapse

import (
	"strings"
	"testing"
	"time"

	"clicker-heroes-bot/internal/ancientcalc"
	"clicker-heroes-bot/internal/rubybudget"
)

func TestTimelapseWalletDriftCancelsBeforeDebit(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	for _, change := range []int{-1, 1} {
		c := fixtureController(t, now)
		cmd := advanceToConfirmation(t, c, now, prep, row)
		changed := prep
		changed.saveHash = strings.Repeat("b", 64)
		if c.Allowed(now, cmd, changed) {
			t.Fatal("a different export with the same balance authorized the queued payment")
		}
		changed = prep
		changed.Rubies = uint64(int(prep.Rubies) + change)
		if c.Allowed(now, cmd, changed) {
			t.Fatal("a different export still authorized the queued payment")
		}
		changed = prep
		changed.FreeClickers++
		if c.Allowed(now, cmd, changed) {
			t.Fatal("the clicker count changed before dispatch")
		}
		changed = prep
		changed.timelapses++
		if c.Allowed(now, cmd, changed) {
			t.Fatal("the Timelapse counter changed before dispatch")
		}
		o := observation(now, 5, ConfirmationScreen, prep, row)
		o.Balance = uint64(int(o.Balance) + change)
		c.Observe(now, o)
		cancel := c.Command(now)
		if cancel.Action != CancelOffer || c.Allowed(now, cmd, prep) || c.BeforeInput(now, cancel, prep) != nil {
			t.Fatal("changed confirmation must cancel even while affordable", cancel)
		}
		if s, err := c.budget.Snapshot(); err != nil || s.Pending != nil || s.Spent != 0 {
			t.Fatal("cancellation affected the budget")
		}
	}
}

func TestTimelapseReturnedShopCannotOwnAnotherPrompt(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	for _, returned := range []Screen{GameScreen, ShopScreen, DurationScreen} {
		c := fixtureController(t, now)
		advanceToConfirmation(t, c, now, prep, row)
		c.Observe(now, observation(now, 5, returned, prep, row))
		c.Observe(now, observation(now, 6, ConfirmationScreen, prep, row))
		if c.Command(now).Action != NoAction {
			t.Fatal("later, independently opened confirmation got input", returned)
		}
	}
}

func TestSteamTimelapseReplay(t *testing.T) {
	now := time.Now()
	// The receipt covers 156 zones. Ordinary combat adds 26, and the
	// displayed farming zone can be below the first unfinished one.
	original := ancientcalc.DecodeSave(t.Context(), savedSteamRoster(t, 188, false))
	before, err := original.ReadOfferState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	updated := ancientcalc.DecodeSave(t.Context(), savedSteamRoster(t, 370, true))
	after, err := updated.ReadOfferState(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	after.Zone--
	const zones = 156
	p, prep, row := prepared(now)
	// Exercise the screens with a deliberately conservative synthetic
	// forecast. The short recorded purchase fails the normal minimum.
	p.ProtectedBuild, p.MinZones, p.MinZonesPerRuby, p.MinSavedTime = SteamBuild, 1, 0, 0
	start := purchasePreparationFromSave(before, now)
	start.Generation, start.Scene, start.ObservedAt = prep.Generation, prep.Scene, now
	start.HybridVerified, start.HeroVerified, start.GildsVerified, start.UpgradesVerified = true, true, true, true
	start.IdleMechanicsVerified, start.ClickerReservationActive, start.FreeClickers = true, true, 3
	start.Hero, start.HeroLevel = row.Hero, row.Level
	row.StartZone, row.Zone = start.Zone, start.Zone+151
	budget := offerLedger(t, start.wallet(), 100, 100)
	c := NewController(p, nativeFor(start), budget)
	if c.Begin(now, start, row).Ready {
		t.Fatal("live payment recognition must stay disabled")
	}
	c.recognition = true
	if r := c.Begin(now, start, row); !r.Ready {
		t.Fatal(r)
	}
	advanceToDurations(t, c, now, start, row)
	frame := uint64(2)
	observe := func(screen Screen) Observation {
		frame++
		now = now.Add(100 * time.Millisecond)
		return Observation{Screen: screen, Frame: frame, Generation: start.Generation, Scene: start.Scene, Build: start.Build, ObservedAt: now}
	}
	submit := func(o Observation, want Action) {
		t.Helper()
		c.Observe(now, o)
		cmd := c.Command(now)
		if cmd.Action != want || c.BeforeInput(now, cmd, start) != nil || c.Allowed(now, cmd, start) {
			t.Fatalf("unexpected or repeated command %v, want %v (%s)", cmd.Action, want, c.Reason())
		}
	}
	chooser := observe(DurationScreen)
	chooser.OfferKnown, chooser.CloseKnown, chooser.Hours, chooser.Price, chooser.Balance = true, true, 8, 100, start.Rubies
	submit(chooser, SelectOffer)
	prompt := observe(ConfirmationScreen)
	prompt.ConfirmKnown, prompt.CancelKnown, prompt.Price, prompt.Balance = true, true, chooser.Price, chooser.Balance
	submit(prompt, ConfirmPurchase)
	for _, step := range []struct {
		screen Screen
		action Action
	}{{ResultScreen, DismissResult}, {DurationScreen, CloseDurations}, {ShopScreen, CloseShop}} {
		o := observe(step.screen)
		o.Balance = after.Rubies
		if o.Screen == ResultScreen {
			o.ResultKnown, o.ZonesBeaten = true, zones
		}
		c.Observe(now, o)
		if c.Command(now).Action != NoAction {
			t.Fatal("missing close control")
		}
		o.Frame, o.CloseKnown = frame+1, true
		frame++
		submit(o, step.action)
		frame++
		o.Frame = frame
		c.Observe(now, o)
		if c.Command(now).Action != NoAction {
			t.Fatal("delayed modal caused a second click")
		}
		if s, err := budget.Snapshot(); err != nil || s.Pending == nil || s.Spent != 0 || !c.HoldsInputs() {
			t.Fatal("premature settlement during cleanup", err)
		}
	}
	game := observe(GameScreen)
	c.Observe(now, game)
	fresh := purchasePreparationFromSave(after, now)
	fresh.Generation, fresh.Scene = start.Generation, start.Scene
	if c.CompletePreparation(now, fresh) == nil {
		t.Fatal("export taken before returning to the game")
	}
	now = now.Add(time.Second)
	fresh.ExportedAt = now
	if err := c.CompletePreparation(now, fresh); err != nil {
		t.Fatal(err)
	}
	if s, err := budget.Snapshot(); err != nil || s.Pending != nil || s.Spent != chooser.Price || s.ObservedBalance != after.Rubies || c.HoldsInputs() {
		t.Fatal("verified purchase not released", err)
	}
}

func TestSteamTimelapseRequiresRunEvidence(t *testing.T) {
	now := time.Now()
	state, err := ancientcalc.ReadOfferState(t.Context(), savedSteamRoster(t, 188, false))
	if err != nil || purchasePreparationFromSave(state, now).runID == "" {
		t.Fatal("missing run evidence", err)
	}
	for _, lose := range []func(*ancientcalc.TimelapseState){
		func(s *ancientcalc.TimelapseState) { s.CurrentRunID = "" },
		func(s *ancientcalc.TimelapseState) { s.RunHighestFinished = nil },
		func(s *ancientcalc.TimelapseState) { s.Timelapses = nil },
	} {
		incomplete := state
		lose(&incomplete)
		if purchasePreparationFromSave(incomplete, now).runID != "" {
			t.Fatal("export missing transaction evidence became eligible")
		}
	}
}

func TestShopOwnershipEndsOnUnexpectedScreen(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	for _, scenario := range []string{"selector reopened", "new receipt", "new prompt", "canceled then paid", "reopened after return"} {
		t.Run(scenario, func(t *testing.T) {
			c := fixtureController(t, now)
			var frame uint64
			show := func(screen Screen) Command {
				frame++
				o := observation(now, frame, screen, prep, row)
				if screen == ResultScreen {
					o.ResultKnown, o.ZonesBeaten, o.Balance = true, 156, prep.Rubies-uint64(row.Rubies)
				}
				if scenario == "canceled then paid" && screen == ConfirmationScreen {
					o.Balance--
				}
				c.Observe(now, o)
				return c.Command(now)
			}
			send := func(screen Screen, action Action) {
				t.Helper()
				cmd := show(screen)
				if cmd.Action != action || c.BeforeInput(now, cmd, prep) != nil {
					t.Fatal("expected action", action, "got", cmd)
				}
			}
			send(GameScreen, OpenShop)
			send(ShopScreen, OpenDurations)
			if scenario == "selector reopened" {
				show(DurationScreen)
				show(UnknownScreen)
				show(ShopScreen)
				if show(DurationScreen).Action != NoAction {
					t.Fatal("selected a user-opened offer")
				}
				return
			}
			send(DurationScreen, SelectOffer)
			if scenario == "canceled then paid" {
				send(ConfirmationScreen, CancelOffer)
				show(ResultScreen)
				if show(DurationScreen).Action != NoAction || c.Stage() != Ordinary {
					t.Fatal("closed a foreign selector after cancellation")
				}
				return
			}
			send(ConfirmationScreen, ConfirmPurchase)
			switch scenario {
			case "new receipt":
				show(GameScreen)
				if show(ResultScreen).Action != NoAction {
					t.Fatal("dismissed a foreign receipt")
				}
			case "new prompt":
				send(ResultScreen, DismissResult)
				show(ConfirmationScreen)
			case "reopened after return":
				send(ResultScreen, DismissResult)
				show(GameScreen)
			}
			if show(DurationScreen).Action != NoAction || c.Stage() != Uncertain {
				t.Fatal("confirmed transaction resumed after losing the dialog")
			}
			show(GameScreen)
			fresh := prep
			fresh.timelapses++
			fresh.Rubies -= uint64(row.Rubies)
			fresh.Zone += 156
			fresh.ExportedAt = now.Add(time.Second)
			if c.CompletePreparation(fresh.ExportedAt, fresh) == nil {
				t.Fatal("accepted a different purchase")
			}
			if s, err := c.budget.Snapshot(); err != nil || s.Pending == nil || s.Spent != 0 {
				t.Fatal("lost the original reservation", err)
			}
		})
	}
}

func TestTimelapseSharedBalanceChangedBeforeDispatch(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	cmd := advanceToConfirmation(t, c, now, prep, row)
	l := c.budget.(*rubybudget.Ledger)
	changed := prep.wallet()
	changed.Balance--
	changed.SaveHash = strings.Repeat("c", 64)
	if err := l.Observe(changed); err != nil {
		t.Fatal(err)
	}
	if c.Allowed(now, cmd, prep) || c.BeforeInput(now, cmd, prep) == nil {
		t.Fatal("newer wallet observation ignored")
	}
	if s, err := l.Snapshot(); err != nil || s.Pending != nil || s.Spent != 0 {
		t.Fatal("queued stale payment touched the budget", err)
	}
}

func TestTimelapseForeignReservationBlocksCleanup(t *testing.T) {
	now := time.Now()
	_, prep, row := prepared(now)
	c := fixtureController(t, now)
	cmd := advanceToConfirmation(t, c, now, prep, row)
	if err := c.BeforeInput(now, cmd, prep); err != nil {
		t.Fatal(err)
	}
	o := observation(now, 5, ResultScreen, prep, row)
	o.ResultKnown, o.ZonesBeaten, o.Balance = true, 0, prep.Rubies-uint64(row.Rubies)
	c.Observe(now, o)
	cmd = c.Command(now)
	if cmd.Action != DismissResult || !c.Allowed(now, cmd, prep) {
		t.Fatal("a zero-gain purchase still has a receipt")
	}
	// A different ledger can hold an otherwise identical order.
	c.budget = ledger(t, 200, 100)
	if _, err := c.budget.Reserve(prep.order(cmd.Hours, cmd.Price)); err != nil {
		t.Fatal(err)
	}
	if c.Allowed(now, cmd, prep) || c.BeforeInput(now, cmd, prep) == nil {
		t.Fatal("cleanup continued for someone else's debit")
	}
}
